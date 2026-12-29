//! `config.yaml`: user-editable settings, defaults and validation.

use std::path::{Path, PathBuf};
use std::time::Duration as StdDuration;

use anyhow::Result;
use serde::{Deserialize, Serialize};

use crate::model::{Duration, Range};
use crate::paths;

const MAX_CONFIG: u64 = 4 << 20;

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Config {
    pub listen: Listen,
    pub rules: String,
    pub log_level: String,
    pub access_log: bool,
    pub update_interval: Duration,
    pub bind_interface: String,
    pub user_agent: String,
    pub geo: Geo,
    pub ping: Ping,
    pub auto_switch: AutoSwitch,
    pub system_route: Vec<String>,
    pub resolve_locally: bool,
    pub system_dns_fallback: bool,
    pub fragment: Fragment,
    pub noises: Noises,
    pub mux: Mux,
    pub preferred_ip: String,
    pub tun: Tun,

    #[serde(skip)]
    pub warnings: Vec<String>,
    #[serde(skip)]
    pub dir: PathBuf,
    #[serde(skip)]
    pub asset_dir: Option<PathBuf>,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Listen {
    pub socks: String,
    pub http: String,
    pub user: String,
    pub password: String,
    pub allow_open: bool,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Geo {
    pub geoip: String,
    pub geosite: String,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Ping {
    pub url: String,
    pub timeout: Duration,
    pub per_endpoint: usize,
    pub download_url: String,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct AutoSwitch {
    pub enabled: bool,
    pub stall: Duration,
    pub failures: u32,
    pub timeout: Duration,
    pub interval: Duration,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Fragment {
    pub enabled: bool,
    pub packets: String,
    pub length: Range,
    pub delay: Range,
    pub max_split: Range,
}

#[derive(Debug, Clone, Default, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Noises {
    pub enabled: bool,
    pub items: Vec<Noise>,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Noise {
    #[serde(rename = "type")]
    pub kind: String,
    pub packet: String,
    pub delay: Range,
    pub rand: Range,
    pub rand_range: Range,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Mux {
    pub enabled: bool,
    pub concurrency: i64,
    pub xudp_concurrency: i64,
    pub xudp_proxy_udp443: String,
}

#[derive(Debug, Clone, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Tun {
    pub enabled: bool,
    pub name: String,
    pub mtu: i64,
    pub ipv6: bool,
    pub kill_switch: bool,
}

impl Default for Config {
    fn default() -> Self {
        Self {
            listen: Listen::default(),
            rules: "routing.yaml".into(),
            log_level: "warning".into(),
            access_log: false,
            update_interval: Duration::secs(12 * 3600),
            bind_interface: "auto".into(),
            user_agent: "Happ/3.24.1".into(),
            geo: Geo::default(),
            ping: Ping::default(),
            auto_switch: AutoSwitch::default(),
            system_route: vec![
                "100.64.0.0/10".into(),
                "fd7a:115c:a1e0::/48".into(),
                "domain:ts.net".into(),
            ],
            resolve_locally: true,
            system_dns_fallback: true,
            fragment: Fragment::default(),
            noises: Noises::default(),
            mux: Mux::default(),
            preferred_ip: "ipv4".into(),
            tun: Tun::default(),
            warnings: Vec::new(),
            dir: PathBuf::new(),
            asset_dir: None,
        }
    }
}

impl Default for Listen {
    fn default() -> Self {
        Self {
            socks: "127.0.0.1:10808".into(),
            http: "127.0.0.1:10809".into(),
            user: String::new(),
            password: String::new(),
            allow_open: false,
        }
    }
}

impl Default for Geo {
    fn default() -> Self {
        Self {
            geoip: "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat".into(),
            geosite: "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat".into(),
        }
    }
}

impl Default for Ping {
    fn default() -> Self {
        Self {
            url: "https://www.gstatic.com/generate_204".into(),
            timeout: Duration::secs(5),
            per_endpoint: 2,
            download_url: "https://speed.cloudflare.com/__down?bytes=262144".into(),
        }
    }
}

impl Default for AutoSwitch {
    fn default() -> Self {
        Self {
            enabled: true,
            stall: Duration::secs(10),
            failures: 2,
            timeout: Duration::secs(15),
            interval: Duration::secs(60),
        }
    }
}

impl Default for Fragment {
    fn default() -> Self {
        Self {
            enabled: false,
            packets: "tlshello".into(),
            length: Range::new(50, 100),
            delay: Range::new(10, 20),
            max_split: Range::new(3, 6),
        }
    }
}

impl Default for Noise {
    fn default() -> Self {
        Self {
            kind: String::new(),
            packet: String::new(),
            delay: Range::default(),
            rand: Range::default(),
            rand_range: Range::default(),
        }
    }
}

impl Default for Mux {
    fn default() -> Self {
        Self {
            enabled: false,
            concurrency: 8,
            xudp_concurrency: 16,
            xudp_proxy_udp443: "reject".into(),
        }
    }
}

impl Default for Tun {
    fn default() -> Self {
        Self {
            enabled: false,
            name: String::new(),
            mtu: 1500,
            ipv6: false,
            kill_switch: true,
        }
    }
}

impl Config {
    /// Reads `config.yaml` from `dir`; a missing file yields the defaults.
    pub fn load(dir: &Path) -> Result<Self> {
        let mut cfg = Config {
            dir: dir.to_path_buf(),
            ..Config::default()
        };
        let Some(data) = paths::read_optional(dir, "config.yaml", MAX_CONFIG)? else {
            return Ok(cfg);
        };
        // An empty file means "all defaults", as it did in the Go loader.
        if data.iter().all(|b| b.is_ascii_whitespace()) {
            return Ok(cfg);
        }
        cfg = serde_yaml::from_slice::<Config>(&data)
            .map_err(|e| anyhow::anyhow!("config.yaml: {e}"))?;
        cfg.dir = dir.to_path_buf();
        cfg.validate_tweaks()
            .map_err(|e| anyhow::anyhow!("config.yaml: {e}"))?;
        cfg.validate_auto_switch()
            .map_err(|e| anyhow::anyhow!("config.yaml: {e}"))?;
        for e in &cfg.system_route {
            check_geo_ref(e).map_err(|e| anyhow::anyhow!("config.yaml: system_route: {e}"))?;
        }
        Ok(cfg)
    }

    pub fn dir(&self) -> &Path {
        &self.dir
    }

    pub fn asset_dir(&self) -> PathBuf {
        self.asset_dir
            .clone()
            .unwrap_or_else(|| paths::assets_dir(&self.dir))
    }

    pub fn rules_path(&self) -> PathBuf {
        resolve_path(&self.dir, &self.rules)
    }

    pub fn socks_addr(&self) -> &str {
        &self.listen.socks
    }

    pub fn http_addr(&self) -> &str {
        &self.listen.http
    }

    /// Maps `preferred_ip` to Xray's domain strategy.
    pub fn preferred_ip_strategy(&self) -> &'static str {
        match self.preferred_ip.as_str() {
            "ipv4" => "UseIPv4",
            "ipv6" => "UseIPv6",
            "ipv4v6" => "UseIPv4v6",
            "ipv6v4" => "UseIPv6v4",
            _ => "",
        }
    }

    pub fn target_strategy(&self) -> &'static str {
        if !self.resolve_locally {
            return "";
        }
        match self.preferred_ip_strategy() {
            "" => "UseIP",
            s => s,
        }
    }

    /// The Xray `dns` object used for local resolution. `direct` names are
    /// resolved outside the tunnel; the answers are tagged so the builder
    /// can route those queries to the physical interface.
    pub fn local_dns(&self, direct: &[String]) -> serde_json::Value {
        use serde_json::{Value, json};
        let mut servers: Vec<Value> = Vec::new();
        let doh = ["https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"];

        let local: Vec<String> = self
            .system_route
            .iter()
            .filter(|e| e.starts_with("domain:") || e.starts_with("full:"))
            .cloned()
            .collect();
        if !local.is_empty() {
            servers.push(json!({
                "address": "localhost",
                "domains": local,
                "skipFallback": true
            }));
        }

        if !direct.is_empty() {
            let domains: Vec<String> = direct.iter().map(|h| format!("full:{h}")).collect();
            for addr in doh {
                servers.push(json!({
                    "address": addr,
                    "domains": domains,
                    "skipFallback": true,
                    "tag": crate::xray::DIRECT_DNS_TAG
                }));
            }
        }
        for addr in doh {
            servers.push(json!(addr));
        }

        let mut dns = json!({ "servers": servers });
        match self.preferred_ip.as_str() {
            "ipv4" => dns["queryStrategy"] = json!("UseIPv4"),
            "ipv6" => dns["queryStrategy"] = json!("UseIPv6"),
            _ => {}
        }
        dns
    }

    fn validate_auto_switch(&mut self) -> Result<(), String> {
        if !self.ping.download_url.is_empty()
            && !self.ping.download_url.starts_with("http://")
            && !self.ping.download_url.starts_with("https://")
        {
            return Err("ping.download_url must be an http(s) URL".into());
        }
        if self.auto_switch.interval.is_zero() {
            if self.auto_switch.enabled {
                self.warnings.push(
                    "auto_switch.interval is 0, so auto-switching is off; set an interval to enable it"
                        .into(),
                );
            }
            self.auto_switch.enabled = false;
        }
        let a = &self.auto_switch;
        if !a.interval.is_zero() && a.interval.as_std() < StdDuration::from_secs(15) {
            return Err("auto_switch.interval must be at least 15s (or 0 to disable)".into());
        }
        if a.stall.as_std() < StdDuration::from_secs(2) {
            return Err("auto_switch.stall must be at least 2s".into());
        }
        if a.failures < 1 {
            return Err("auto_switch.failures must be at least 1".into());
        }
        if a.timeout.as_std() < StdDuration::from_secs(1) {
            return Err("auto_switch.timeout must be at least 1s".into());
        }
        Ok(())
    }

    fn validate_tweaks(&self) -> Result<(), String> {
        if self.fragment.enabled {
            if self.fragment.packets != "tlshello" {
                match Range::parse(&self.fragment.packets) {
                    Ok(r) if r.from >= 1 => {}
                    _ => {
                        return Err(
                            "fragment.packets must be tlshello or a range starting at 1, like 1-3"
                                .into(),
                        );
                    }
                }
            }
            if self.fragment.length.from == 0 {
                return Err("fragment.length must start at 1 or more, e.g. 50-100".into());
            }
        }
        if self.noises.enabled {
            if self.noises.items.is_empty() {
                return Err("noises.enabled is true but noises.items is empty".into());
            }
            for (i, n) in self.noises.items.iter().enumerate() {
                let label = format!("noises.items[{i}]");
                match n.kind.as_str() {
                    "" | "array" | "str" | "base64" => {}
                    "hex" => {
                        if hex::decode(&n.packet).is_err() {
                            return Err(format!("{label}: packet is not hex"));
                        }
                    }
                    _ => return Err(format!("{label}: type must be array, str, hex or base64")),
                }
                n.json_packet().map_err(|e| format!("{label}: {e}"))?;
                if !n.packet.is_empty() && n.rand.to > 0 {
                    return Err(format!("{label}: set either packet or rand, not both"));
                }
                if n.packet.is_empty() && n.rand.to == 0 {
                    return Err(format!("{label}: needs a packet or a rand length"));
                }
                if n.rand_range.to > 255 {
                    return Err(format!("{label}: rand_range must be within 0-255"));
                }
            }
        }
        if self.mux.enabled {
            let m = &self.mux;
            if !(1..=1024).contains(&m.concurrency) {
                return Err("mux.concurrency must be 1-1024".into());
            }
            if !(0..=1024).contains(&m.xudp_concurrency) {
                return Err("mux.xudp_concurrency must be 0-1024".into());
            }
            match m.xudp_proxy_udp443.as_str() {
                "" | "reject" | "allow" | "skip" => {}
                _ => return Err("mux.xudp_proxy_udp443 must be reject, allow or skip".into()),
            }
        }
        match self.preferred_ip.as_str() {
            "" | "auto" | "ipv4" | "ipv6" | "ipv4v6" | "ipv6v4" => {}
            _ => return Err("preferred_ip must be auto, ipv4, ipv6, ipv4v6 or ipv6v4".into()),
        }
        if self.tun.mtu != 0 && !(576..=9000).contains(&self.tun.mtu) {
            return Err("tun.mtu must be between 576 and 9000".into());
        }
        if !self.tun.name.is_empty()
            && (self.tun.name.len() > 15
                || !self
                    .tun
                    .name
                    .chars()
                    .all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '-' | '_')))
        {
            return Err("tun.name must be up to 15 letters, digits, '.', '-' or '_'".into());
        }
        Ok(())
    }
}

impl Noise {
    pub fn json_packet(&self) -> Result<serde_json::Value, String> {
        use serde_json::{Value, json};
        if self.packet.is_empty() {
            return Ok(Value::Null);
        }
        if self.kind.is_empty() || self.kind == "array" {
            let mut out = Vec::new();
            for part in self.packet.split(',') {
                let v = i64::from_str_radix(part.trim(), 0).map_err(|_| {
                    format!("noise packet: {:?} is not a byte (0-255)", part.trim())
                })?;
                if !(0..=255).contains(&v) {
                    return Err(format!(
                        "noise packet: {:?} is not a byte (0-255)",
                        part.trim()
                    ));
                }
                out.push(v);
            }
            return Ok(json!(out));
        }
        Ok(json!(self.packet))
    }
}

fn resolve_path(dir: &Path, p: &str) -> PathBuf {
    if p.is_empty() {
        return PathBuf::new();
    }
    if Path::new(p).is_absolute() {
        return PathBuf::from(p);
    }
    if let Some(rest) = p.strip_prefix('~')
        && let Some(home) = std::env::var_os("HOME")
    {
        return PathBuf::from(home).join(rest.trim_start_matches('/'));
    }
    dir.join(p)
}

/// Rejects `ext:../../x:tag` references: Xray joins the name to the asset
/// directory as-is, so a traversal would read any file.
pub fn check_geo_ref(v: &str) -> Result<(), String> {
    let v = v.trim().trim_start_matches('!');
    for prefix in ["ext:", "ext-ip:", "ext-domain:"] {
        let Some(rest) = v.strip_prefix(prefix) else {
            continue;
        };
        let file = rest.split(':').next().unwrap_or("");
        if file.is_empty()
            || file.contains('/')
            || file.contains('\\')
            || file == "."
            || file == ".."
        {
            return Err(format!(
                "{v:?}: the file must be a plain name in the assets directory"
            ));
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn defaults_match_the_go_program() {
        let c = Config::default();
        assert_eq!(c.listen.socks, "127.0.0.1:10808");
        assert_eq!(c.listen.http, "127.0.0.1:10809");
        assert_eq!(c.update_interval.as_std().as_secs(), 12 * 3600);
        assert!(c.auto_switch.enabled);
        assert_eq!(c.tun.mtu, 1500);
        assert!(c.resolve_locally);
    }

    #[test]
    fn missing_file_uses_defaults() {
        let d = tempfile::tempdir().unwrap();
        let c = Config::load(d.path()).unwrap();
        assert_eq!(c.log_level, "warning");
    }

    #[test]
    fn parses_yaml_and_rejects_typos() {
        let d = tempfile::tempdir().unwrap();
        std::fs::write(
            d.path().join("config.yaml"),
            "log_level: info\nlisten:\n  socks: 127.0.0.1:9999\n",
        )
        .unwrap();
        let c = Config::load(d.path()).unwrap();
        assert_eq!(c.log_level, "info");
        assert_eq!(c.listen.socks, "127.0.0.1:9999");
        // Unspecified fields keep their defaults.
        assert_eq!(c.listen.http, "127.0.0.1:10809");

        std::fs::write(d.path().join("config.yaml"), "loglevel: info\n").unwrap();
        assert!(Config::load(d.path()).is_err());
    }

    #[test]
    fn rejects_bad_ranges_and_mux() {
        let d = tempfile::tempdir().unwrap();
        std::fs::write(
            d.path().join("config.yaml"),
            "fragment:\n  enabled: true\n  length: 100-50\n",
        )
        .unwrap();
        assert!(Config::load(d.path()).is_err());

        std::fs::write(
            d.path().join("config.yaml"),
            "mux:\n  enabled: true\n  concurrency: 0\n",
        )
        .unwrap();
        assert!(Config::load(d.path()).is_err());
    }

    #[test]
    fn geo_refs_cannot_escape_the_asset_dir() {
        assert!(check_geo_ref("ext:geoip.dat:ru").is_ok());
        assert!(check_geo_ref("ext:../../x:ru").is_err());
        assert!(check_geo_ref("ext:/etc/passwd:ru").is_err());
    }
}

#[cfg(test)]
mod empty_file_tests {
    use super::*;

    #[test]
    fn an_empty_config_is_all_defaults() {
        let d = tempfile::tempdir().unwrap();
        std::fs::write(d.path().join("config.yaml"), "\n\n").unwrap();
        let c = Config::load(d.path()).unwrap();
        assert_eq!(c.listen.socks, "127.0.0.1:10808");
    }
}
