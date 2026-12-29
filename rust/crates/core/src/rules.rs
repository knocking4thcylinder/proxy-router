//! `routing.yaml`: routing rules, pools and the optional DNS block.

use std::collections::BTreeMap;
use std::path::Path;

use anyhow::{Result, bail};
use serde::{Deserialize, Serialize};

use crate::config::check_geo_ref;
use crate::model::{Duration, StringList};
use crate::paths;

const MAX_CONFIG: u64 = 4 << 20;

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Rules {
    pub default: String,
    pub domain_strategy: String,
    pub rules: Vec<Rule>,
    pub pools: BTreeMap<String, PoolSpec>,
    pub pool_probe: PoolProbe,
    pub dns: Option<serde_json::Value>,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct PoolSpec {
    pub servers: StringList,
    pub strategy: String,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct PoolProbe {
    pub url: String,
    pub interval: Duration,
}

#[derive(Debug, Clone, Default, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Rule {
    pub name: String,
    pub outbound: String,
    pub domain: StringList,
    pub ip: StringList,
    pub port: StringList,
    pub network: StringList,
    pub protocol: StringList,
    pub source: StringList,
    pub process: StringList,
    pub inbound: StringList,
}

impl Default for Rules {
    fn default() -> Self {
        Self {
            default: "proxy".into(),
            domain_strategy: "IPIfNonMatch".into(),
            rules: Vec::new(),
            pools: BTreeMap::new(),
            pool_probe: PoolProbe::default(),
            dns: None,
        }
    }
}

impl Default for PoolSpec {
    fn default() -> Self {
        Self {
            servers: StringList::default(),
            strategy: String::new(),
        }
    }
}

impl Default for PoolProbe {
    fn default() -> Self {
        Self {
            url: String::new(),
            interval: Duration::ZERO,
        }
    }
}

impl Rule {
    pub fn label(&self, i: usize) -> String {
        if self.name.is_empty() {
            format!("rule {}", i + 1)
        } else {
            format!("rule {} ({})", i + 1, self.name)
        }
    }

    fn has_conditions(&self) -> bool {
        !self.domain.is_empty()
            || !self.ip.is_empty()
            || !self.port.is_empty()
            || !self.network.is_empty()
            || !self.protocol.is_empty()
            || !self.source.is_empty()
            || !self.process.is_empty()
            || !self.inbound.is_empty()
    }
}

impl Rules {
    pub fn load(path: &Path) -> Result<Self> {
        let parent = path.parent().unwrap_or(Path::new("."));
        let name = path
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("routing.yaml");
        let data = match paths::read_optional(parent, name, MAX_CONFIG) {
            Ok(Some(d)) if d.iter().all(|b| b.is_ascii_whitespace()) => {
                return Ok(Rules::default());
            }
            Ok(Some(d)) => d,
            Ok(None) => bail!(
                "rules file: {} does not exist (create one with `proxy-router init`)",
                path.display()
            ),
            Err(e) => return Err(anyhow::anyhow!("rules file: {e}")),
        };
        let r: Rules = serde_yaml::from_slice(&data)
            .map_err(|e| anyhow::anyhow!("{}: {e}", path.display()))?;
        r.validate()
            .map_err(|e| anyhow::anyhow!("{}: {e}", path.display()))?;
        Ok(r)
    }

    fn validate(&self) -> Result<(), String> {
        for (name, p) in &self.pools {
            if name.is_empty() || name.contains(['~', ':', ' ']) {
                return Err(format!("pools: bad pool name {name:?}"));
            }
            if p.servers.is_empty() {
                return Err(format!("pools.{name}: servers is empty"));
            }
            match p.strategy.as_str() {
                "" | "leastPing" | "leastLoad" | "random" | "roundRobin" => {}
                _ => {
                    return Err(format!(
                        "pools.{name}: strategy must be leastPing, leastLoad, random or roundRobin"
                    ));
                }
            }
        }
        let u = &self.pool_probe.url;
        if !u.is_empty() && !u.starts_with("http://") && !u.starts_with("https://") {
            return Err("pool_probe.url must be an http(s) URL".into());
        }
        let iv = self.pool_probe.interval.as_std();
        if !iv.is_zero() && iv < std::time::Duration::from_secs(10) {
            return Err("pool_probe.interval must be at least 10s".into());
        }

        let check_outbound = |o: &str| -> Result<(), String> {
            if let Some(name) = o.strip_prefix("pool:") {
                if !self.pools.contains_key(name) {
                    return Err(format!("unknown pool {name:?} (define it under pools:)"));
                }
                return Ok(());
            }
            check_outbound(o)
        };

        check_outbound(&self.default).map_err(|e| format!("default: {e}"))?;
        match self.domain_strategy.as_str() {
            "AsIs" | "IPIfNonMatch" | "IPOnDemand" => {}
            _ => {
                return Err(format!(
                    "domain_strategy must be AsIs, IPIfNonMatch or IPOnDemand, got {:?}",
                    self.domain_strategy
                ));
            }
        }
        for (i, rule) in self.rules.iter().enumerate() {
            let label = rule.label(i);
            check_outbound(&rule.outbound).map_err(|e| format!("{label}: {e}"))?;
            if !rule.has_conditions() {
                return Err(format!("{label}: rule has no conditions"));
            }
            for n in rule.network.iter() {
                if n != "tcp" && n != "udp" {
                    return Err(format!("{label}: network must be tcp or udp, got {n:?}"));
                }
            }
            for inb in rule.inbound.iter() {
                if !matches!(inb.as_str(), "socks" | "http" | "tun") {
                    return Err(format!(
                        "{label}: inbound must be socks, http or tun, got {inb:?}"
                    ));
                }
            }
            for list in [&rule.domain, &rule.ip, &rule.source] {
                for v in list.iter() {
                    check_geo_ref(v).map_err(|e| format!("{label}: {e}"))?;
                }
            }
        }
        if let Some(dns) = &self.dns {
            check_dns_refs(dns, "dns")?;
        }
        Ok(())
    }

    pub fn needs_geo(&self) -> (bool, bool) {
        let mut geoip = false;
        let mut geosite = false;
        for rule in &self.rules {
            for d in rule.domain.iter() {
                if d.starts_with("geosite:") {
                    geosite = true;
                }
            }
            for ip in rule.ip.iter().chain(rule.source.iter()) {
                if ip.starts_with("geoip:") || ip.starts_with("!geoip:") {
                    geoip = true;
                }
            }
        }
        (geoip, geosite)
    }
}

pub fn check_outbound(o: &str) -> Result<(), String> {
    match o {
        "proxy" | "direct" | "block" => Ok(()),
        _ if o.starts_with("server:") && !o["server:".len()..].trim().is_empty() => Ok(()),
        _ if o.is_empty() => {
            Err("outbound is required (proxy, direct, block, server:<name> or pool:<name>)".into())
        }
        _ => Err(format!(
            "unknown outbound {o:?} (use proxy, direct, block, server:<name> or pool:<name>)"
        )),
    }
}

fn check_dns_refs(v: &serde_json::Value, at: &str) -> Result<(), String> {
    match v {
        serde_json::Value::String(s) => check_geo_ref(s).map_err(|e| format!("{at}: {e}")),
        serde_json::Value::Array(items) => {
            for (i, item) in items.iter().enumerate() {
                check_dns_refs(item, &format!("{at}[{i}]"))?;
            }
            Ok(())
        }
        serde_json::Value::Object(map) => {
            for (k, val) in map {
                check_geo_ref(k).map_err(|e| format!("{at}: {e}"))?;
                check_dns_refs(val, &format!("{at}.{k}"))?;
            }
            Ok(())
        }
        _ => Ok(()),
    }
}

/// The domain list shipped in older `local network` rules. Matching it sent
/// any connection whose sniffed name looked local straight out.
pub const OLD_LOCAL_DOMAINS: &[&str] = &["full:localhost", "domain:local", "domain:lan"];

pub fn is_old_local_rule(r: &Rule) -> bool {
    r.outbound == "direct"
        && r.domain.0.len() == OLD_LOCAL_DOMAINS.len()
        && r.domain
            .0
            .iter()
            .zip(OLD_LOCAL_DOMAINS)
            .all(|(a, b)| a == b)
        && !r.ip.is_empty()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn write(body: &str) -> tempfile::TempDir {
        let d = tempfile::tempdir().unwrap();
        std::fs::write(d.path().join("routing.yaml"), body).unwrap();
        d
    }

    #[test]
    fn accepts_scalar_and_list_conditions() {
        let d = write(
            "rules:\n  - outbound: block\n    domain: geosite:category-ads-all\n  - outbound: direct\n    domain: [domain:ru, full:example.com]\n",
        );
        let r = Rules::load(&d.path().join("routing.yaml")).unwrap();
        assert_eq!(r.rules[0].domain.0, vec!["geosite:category-ads-all"]);
        assert_eq!(r.rules[1].domain.0.len(), 2);
        assert!(r.needs_geo().1);
    }

    #[test]
    fn rejects_typos_and_empty_rules() {
        let d = write("rules:\n  - outbound: direct\n    domian: [x]\n");
        assert!(Rules::load(&d.path().join("routing.yaml")).is_err());
        let d = write("rules:\n  - outbound: direct\n");
        assert!(Rules::load(&d.path().join("routing.yaml")).is_err());
    }

    #[test]
    fn rejects_unknown_pool() {
        let d = write("rules:\n  - outbound: pool:nope\n    domain: x\n");
        assert!(Rules::load(&d.path().join("routing.yaml")).is_err());
    }

    #[test]
    fn validates_rule_fields() {
        let d = write("rules:\n  - outbound: direct\n    network: icmp\n");
        assert!(Rules::load(&d.path().join("routing.yaml")).is_err());
        let d = write("rules:\n  - outbound: direct\n    inbound: tun2\n");
        assert!(Rules::load(&d.path().join("routing.yaml")).is_err());
    }
}

#[cfg(test)]
mod empty_rules_tests {
    use super::*;

    #[test]
    fn an_empty_rules_file_is_the_default_rule_set() {
        let d = tempfile::tempdir().unwrap();
        std::fs::write(d.path().join("routing.yaml"), "").unwrap();
        let r = Rules::load(&d.path().join("routing.yaml")).unwrap();
        assert_eq!(r.default, "proxy");
        assert!(r.rules.is_empty());
    }
}
