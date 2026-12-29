//! Turns the loaded settings into an Xray JSON config.

use std::collections::{BTreeMap, HashMap, HashSet};

use anyhow::{Result, bail};
use serde_json::{Map, Value, json};

use crate::config::Config;
use crate::rules::{OLD_LOCAL_DOMAINS, Rule, Rules, is_old_local_rule};
use crate::share::{self, Server};
use crate::state::State;

/// Marks Xray's DNS queries that must not use the tunnel.
pub const DIRECT_DNS_TAG: &str = "dns-direct";

/// Everything needed to build a runnable proxy config.
pub struct Plan<'a> {
    pub config: &'a Config,
    pub rules: &'a Rules,
    pub state: &'a State,
    /// Overrides the saved selection.
    pub server: Option<&'a Server>,
    /// Interface outgoing sockets bind to ("" = system routing).
    pub interface: String,
    /// Loopback SOCKS address the TUN front forwards to.
    pub tun_listen: Option<String>,
    pub tun_account: Option<Account>,
}

#[derive(Debug, Clone)]
pub struct Account {
    pub user: String,
    pub pass: String,
}

impl Account {
    pub fn new() -> Self {
        use rand::RngCore;
        let mut b = [0u8; 24];
        rand::thread_rng().fill_bytes(&mut b);
        let h = hex::encode(b);
        Self {
            user: h[..16].to_string(),
            pass: h[16..].to_string(),
        }
    }
}

impl Default for Account {
    fn default() -> Self {
        Self::new()
    }
}

#[derive(Debug, Clone)]
enum Target {
    Outbound(String),
    Balancer(String),
}

impl Target {
    fn set(&self, m: &mut Map<String, Value>) {
        match self {
            Target::Outbound(t) => {
                m.insert("outboundTag".into(), json!(t));
            }
            Target::Balancer(t) => {
                m.insert("balancerTag".into(), json!(t));
            }
        }
    }

    fn tag(&self) -> &str {
        match self {
            Target::Outbound(t) | Target::Balancer(t) => t,
        }
    }
}

struct Builder {
    outbounds: Vec<Value>,
    balancers: Vec<Value>,
    observed: Vec<String>,
    probes: Vec<Value>,
    notes: Vec<String>,
}

impl Builder {
    fn prepare(&mut self, config: &Config, interface: &str, obs: &mut [Value], primaries: usize) {
        let count = primaries.min(obs.len());
        for ob in obs.iter_mut().take(count) {
            let notes = apply_tweaks(ob, config);
            self.notes.extend(notes);
        }
        if !interface.is_empty() {
            bind_interface(obs, interface);
        }
    }

    fn add_balancer(
        &mut self,
        tag: &str,
        selector: Vec<String>,
        strategy: Option<Value>,
        fallback: String,
        probe: Option<Value>,
    ) {
        self.balancers.push(json!({
            "tag": tag,
            "selector": selector,
            "strategy": strategy.unwrap_or(json!({"type": "leastPing"})),
            "fallbackTag": fallback,
        }));
        self.observed.extend(selector);
        if let Some(p) = probe {
            self.probes.push(p);
        }
    }

    fn add_server(
        &mut self,
        config: &Config,
        interface: &str,
        server: &Server,
        tag: &str,
    ) -> Result<Target> {
        let mut obs = server.outbounds(tag)?;
        let primaries = server.primaries().min(obs.len());
        self.prepare(config, interface, &mut obs, primaries);
        self.outbounds.extend(obs.clone());

        let Some(pool) = &server.pool else {
            return Ok(Target::Outbound(tag.to_string()));
        };
        let selector = pool
            .selector
            .iter()
            .map(|sel| share::member_tag(tag, sel))
            .collect();
        let first = obs
            .first()
            .and_then(|o| o.get("tag"))
            .and_then(Value::as_str)
            .unwrap_or(tag)
            .to_string();
        self.add_balancer(
            tag,
            selector,
            pool.strategy.clone(),
            first,
            pool.probe.clone(),
        );
        Ok(Target::Balancer(tag.to_string()))
    }
}

/// Builds the Xray config for proxy mode, plus notes about settings that
/// don't apply to the chosen servers.
pub fn build(p: Plan<'_>) -> Result<(Value, Vec<String>)> {
    let config = p.config;
    let rules = p.rules;
    let mut b = Builder {
        outbounds: Vec::new(),
        balancers: Vec::new(),
        observed: Vec::new(),
        probes: Vec::new(),
        notes: Vec::new(),
    };
    let mut targets: HashMap<String, Target> = HashMap::new();
    targets.insert("direct".into(), Target::Outbound("direct".into()));
    targets.insert("block".into(), Target::Outbound("block".into()));

    let mut used: HashSet<String> = HashSet::new();
    used.insert(rules.default.clone());
    for r in &rules.rules {
        used.insert(r.outbound.clone());
    }

    let proxy = match p.server {
        Some(s) => Some(s.clone()),
        None => p.state.current().map(|e| e.server),
    };
    if let Some(server) = &proxy {
        let t = b.add_server(config, &p.interface, server, "proxy")?;
        targets.insert("proxy".into(), t);
    } else if used.contains("proxy") {
        bail!("no server selected; pick one with `proxy-router use <server>`");
    }

    let freedom = |tag: &str| -> Value {
        let mut ob = json!({"tag": tag, "protocol": "freedom"});
        if let Some(ds) = Some(config.preferred_ip_strategy()).filter(|s| !s.is_empty()) {
            // Current Xray migrated freedom.domainStrategy to sockopt.
            ob["streamSettings"] = json!({"sockopt": {"domainStrategy": ds}});
        }
        ob
    };
    let mut direct = vec![freedom("direct")];
    if !p.interface.is_empty() {
        bind_interface(&mut direct, &p.interface);
    }
    b.outbounds.extend(direct);
    b.outbounds
        .push(json!({"tag": "block", "protocol": "blackhole"}));

    let (sys_rules, sys_notes) = system_route_rules(&config.system_route, p.tun_listen.is_some());
    b.notes.extend(sys_notes);
    if rules.domain_strategy == "AsIs"
        && !sys_rules.is_empty()
        && config.system_route.iter().any(|e| is_system_route_name(e))
    {
        b.notes.push(
            "system_route: with domain_strategy AsIs, names are never resolved for routing, so SOCKS/HTTP clients asking for system_route names by name are not sent to the system route"
                .into(),
        );
    }
    if !sys_rules.is_empty() {
        b.outbounds.push(freedom("system"));
    }

    // Rules that target a specific server.
    let mut by_index: HashMap<usize, Target> = HashMap::new();
    let mut server_tags: HashSet<String> = HashSet::new();
    let mut uses: Vec<(String, String)> = vec![("default".into(), rules.default.clone())];
    for (i, r) in rules.rules.iter().enumerate() {
        uses.push((r.label(i), r.outbound.clone()));
    }
    for (label, outbound) in uses {
        let Some(query) = outbound.strip_prefix("server:") else {
            continue;
        };
        if targets.contains_key(&outbound) {
            continue;
        }
        let e = p
            .state
            .find(query.trim())
            .map_err(|e| anyhow::anyhow!("{label}: {e}"))?;
        if let Some(t) = by_index.get(&e.index) {
            targets.insert(outbound.clone(), t.clone());
            continue;
        }
        let mut tag = format!("server:{}", share::escape_tag(&e.server.name));
        if server_tags.contains(&tag) {
            tag = format!("server:#{}", e.index);
        }
        server_tags.insert(tag.clone());
        let t = b.add_server(config, &p.interface, &e.server, &tag)?;
        targets.insert(outbound, t.clone());
        by_index.insert(e.index, t);
    }

    // Pools from the rules file.
    for (name, spec) in &rules.pools {
        let ref_tag = format!("pool:{name}");
        if !used.contains(&ref_tag) {
            continue;
        }
        let mut seen = HashSet::new();
        let mut members = Vec::new();
        for q in spec.servers.iter() {
            for e in p.state.find_all(q) {
                if !seen.insert(e.index) {
                    continue;
                }
                if e.server.pool.is_some() {
                    b.notes.push(format!(
                        "pool {name}: skipping {} (it's a pool itself)",
                        e.server.name
                    ));
                    continue;
                }
                members.push(e);
            }
        }
        if members.is_empty() {
            bail!("pools.{name}: no servers match {:?}", spec.servers.0);
        }
        let mut first = String::new();
        for e in &members {
            let tag = share::member_tag(&ref_tag, &e.index.to_string());
            let mut obs = e.server.outbounds(&tag)?;
            b.prepare(config, &p.interface, &mut obs, 1);
            b.outbounds.extend(obs);
            if first.is_empty() {
                first = tag;
            }
        }
        let strategy = if spec.strategy.is_empty() {
            None
        } else {
            Some(json!({"type": spec.strategy}))
        };
        let selector = vec![share::member_tag(&ref_tag, "")];
        b.add_balancer(&ref_tag, selector, strategy, first, None);
        targets.insert(ref_tag, Target::Balancer(format!("pool:{name}")));
    }

    // Routing rules.
    let mut routing_rules = vec![json!({
        "inboundTag": [DIRECT_DNS_TAG],
        "outboundTag": "direct",
        "ruleTag": "dns_direct"
    })];
    if p.tun_listen.is_some() {
        b.outbounds.push(json!({
            "tag": "dns-out",
            "protocol": "dns",
            "settings": {"nonIPQuery": "reject"}
        }));
        routing_rules.push(json!({
            "inboundTag": ["tun"],
            "port": "53",
            "outboundTag": "dns-out",
            "ruleTag": "tun_dns"
        }));
    }
    routing_rules.extend(sys_rules);
    let mut rule_tags = TagGen::new();

    for (i, r) in rules.rules.iter().enumerate() {
        let mut r = r.clone();
        if is_old_local_rule(&r) {
            r.domain = crate::model::StringList::default();
            b.notes.push(format!(
                "{}: ignoring its domain list ({}), which apps could fake to skip the proxy; local names still go direct by their IPs. Delete that line from the rules file to silence this.",
                r.label(i),
                OLD_LOCAL_DOMAINS.join(", ")
            ));
        }
        let target = targets
            .get(&r.outbound)
            .cloned()
            .unwrap_or(Target::Outbound(r.outbound.clone()));
        routing_rules.extend(xray_rules(&r, &target, &mut rule_tags));
    }
    let mut catch_all = json!({"network": "tcp,udp"});
    if rules.domain_strategy == "IPIfNonMatch" {
        catch_all = json!({"ip": ["0.0.0.0/0", "::/0"]});
    }
    let def = targets
        .get(&rules.default)
        .cloned()
        .unwrap_or(Target::Outbound(rules.default.clone()));
    if let Some(m) = catch_all.as_object_mut() {
        def.set(m);
    }
    routing_rules.push(catch_all);
    b.outbounds = default_first(b.outbounds, &def, &b.balancers);

    let sniffing = json!({
        "enabled": true,
        "destOverride": ["http", "tls", "quic"],
        "routeOnly": true
    });
    if config.listen.user.is_empty() != config.listen.password.is_empty() {
        bail!("config.yaml: set both listen.user and listen.password, or neither");
    }
    let login = Account {
        user: config.listen.user.clone(),
        pass: config.listen.password.clone(),
    };
    let mut inbounds = Vec::new();
    for (proto, addr) in [
        ("socks", config.listen.socks.as_str()),
        ("http", config.listen.http.as_str()),
    ] {
        if addr.is_empty() {
            continue;
        }
        let mut inbound = inbound(proto, addr, &login, &sniffing)
            .map_err(|e| anyhow::anyhow!("config.yaml: listen.{proto}: {e}"))?;
        let host = inbound
            .get("listen")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if !is_loopback(&host) && login.user.is_empty() && !config.listen.allow_open {
            bail!(
                "config.yaml: listen.{proto}: {addr} is reachable from other machines; set listen.user and listen.password, or listen.allow_open: true to run an open proxy"
            );
        }
        inbounds.push(std::mem::take(&mut inbound));
    }
    if let Some(tun_listen) = &p.tun_listen {
        let account = p
            .tun_account
            .as_ref()
            .ok_or_else(|| anyhow::anyhow!("TUN: no login for the TUN front"))?;
        if account.user.is_empty() {
            bail!("TUN: no login for the TUN front");
        }
        let mut inbound = inbound("socks", tun_listen, account, &sniffing)
            .map_err(|e| anyhow::anyhow!("TUN: {e}"))?;
        let host = inbound
            .get("listen")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if !is_loopback(&host) {
            bail!("TUN: {tun_listen} is not a loopback address");
        }
        inbound["tag"] = json!("tun");
        inbounds.push(inbound);
    }
    if inbounds.is_empty() {
        bail!("config.yaml: listen.socks and listen.http are both empty");
    }

    let access = if config.access_log { "" } else { "none" };
    let mut routing = json!({
        "domainStrategy": rules.domain_strategy,
        "rules": routing_rules,
    });
    let mut out = json!({
        "log": {"loglevel": config.log_level, "access": access},
        "inbounds": inbounds,
        "outbounds": b.outbounds,
        "routing": routing,
    });
    if !b.balancers.is_empty() {
        routing["balancers"] = json!(b.balancers);
        out["routing"] = routing;
        out["burstObservatory"] = json!({
            "subjectSelector": b.observed,
            "pingConfig": pool_probe(&rules.pool_probe, &b.probes),
        });
    }
    if let Some(dns) = &rules.dns {
        out["dns"] = dns.clone();
    } else if config.resolve_locally || p.tun_listen.is_some() {
        let mut hosts = hostnames(&b.outbounds);
        if let Some(h) = probe_host(&out)
            && !hosts.contains(&h)
        {
            hosts.push(h);
        }
        out["dns"] = config.local_dns(&hosts);
    }
    Ok((out, b.notes))
}

/// The long-lived instance that owns the TUN device and forwards to the
/// main instance's loopback SOCKS inbound.
pub fn build_tun_front(name: &str, mtu: i64, main_addr: &str, login: &Account) -> Result<Value> {
    let (host, port) = split_host_port(main_addr)?;
    if login.user.is_empty() {
        bail!("TUN: no login for the main instance");
    }
    Ok(json!({
        "log": {"loglevel": "warning", "access": "none"},
        "inbounds": [{
            "tag": "tun-device",
            "protocol": "tun",
            "port": 0,
            "settings": {"name": name, "MTU": mtu},
        }],
        "outbounds": [{
            "tag": "main",
            "protocol": "socks",
            "settings": {"address": host, "port": port, "user": login.user, "pass": login.pass},
        }],
    }))
}

fn system_route_rules(entries: &[String], tun: bool) -> (Vec<Value>, Vec<String>) {
    let mut ips = Vec::new();
    let mut domains = Vec::new();
    for e in entries {
        let e = e.trim();
        if e.is_empty() {
            continue;
        }
        if is_system_route_name(e) {
            domains.push(e.to_string());
        } else {
            ips.push(e.to_string());
        }
    }
    let mut rules = Vec::new();
    let mut notes = Vec::new();
    let mut add = |key: &str, values: &[String]| {
        if values.is_empty() {
            return;
        }
        if tun {
            rules.push(json!({
                (key): values,
                "inboundTag": ["tun"],
                "outboundTag": "block",
                "ruleTag": "system_route_via_tun",
            }));
        }
        rules.push(json!({
            (key): values,
            "outboundTag": "system",
            "ruleTag": "system_route",
        }));
    };
    add("ip", &ips);
    if ips.is_empty() && !domains.is_empty() {
        add("domain", &domains);
        notes.push(
            "system_route has names but no IP ranges, so it matches names apps can fake; add the IP ranges those names resolve to"
                .into(),
        );
    }
    (rules, notes)
}

fn is_system_route_name(e: &str) -> bool {
    let e = e.trim();
    !e.is_empty()
        && !e.starts_with("geoip:")
        && !e.starts_with("!geoip:")
        && e.parse::<std::net::IpAddr>().is_err()
        && e.parse::<ipnet_prefix::Prefix>().is_err()
}

/// Minimal CIDR check without another dependency.
mod ipnet_prefix {
    pub struct Prefix;

    impl std::str::FromStr for Prefix {
        type Err = ();
        fn from_str(s: &str) -> Result<Self, Self::Err> {
            let (ip, bits) = s.split_once('/').ok_or(())?;
            let ip: std::net::IpAddr = ip.parse().map_err(|_| ())?;
            let bits: u8 = bits.parse().map_err(|_| ())?;
            let max = if ip.is_ipv4() { 32 } else { 128 };
            if bits <= max { Ok(Prefix) } else { Err(()) }
        }
    }
}

#[derive(Default)]
struct TagGen {
    used: HashSet<String>,
}

impl TagGen {
    fn new() -> Self {
        let mut used = HashSet::new();
        for tag in [
            "dns_direct",
            "tun_dns",
            "system_route",
            "system_route_via_tun",
        ] {
            used.insert(tag.to_string());
        }
        Self { used }
    }

    /// A unique, readable ruleTag. Xray rejects duplicates, and a rule
    /// with both domain and IP conditions becomes two Xray rules.
    fn make(&mut self, base: &str) -> Option<String> {
        if base.is_empty() {
            return None;
        }
        let mut candidate = base.to_string();
        let mut n = 2;
        while !self.used.insert(candidate.clone()) {
            candidate = format!("{base} ({n})");
            n += 1;
        }
        Some(candidate)
    }
}

fn xray_rules(r: &Rule, t: &Target, tags: &mut TagGen) -> Vec<Value> {
    let mut common = Map::new();
    t.set(&mut common);
    if !r.port.is_empty() {
        common.insert("port".into(), json!(r.port.0.join(",")));
    }
    if !r.network.is_empty() {
        common.insert("network".into(), json!(r.network.0.join(",")));
    }
    if !r.protocol.is_empty() {
        common.insert("protocol".into(), json!(r.protocol.0));
    }
    if !r.source.is_empty() {
        common.insert("source".into(), json!(r.source.0));
    }
    if !r.process.is_empty() {
        common.insert("process".into(), json!(r.process.0));
    }
    if !r.inbound.is_empty() {
        common.insert("inboundTag".into(), json!(r.inbound.0));
    }
    let with = |key: Option<&str>, values: &[String], tag: Option<String>| -> Value {
        let mut m = Map::new();
        if let Some(key) = key {
            m.insert(key.into(), json!(values));
        }
        for (k, v) in &common {
            m.insert(k.clone(), v.clone());
        }
        if let Some(tag) = tag {
            m.insert("ruleTag".into(), json!(tag));
        }
        Value::Object(m)
    };
    match (!r.domain.is_empty(), !r.ip.is_empty()) {
        (true, true) => {
            let (domain_tag, ip_tag) = if r.name.is_empty() {
                (None, None)
            } else {
                (
                    tags.make(&format!("{} (domain)", r.name)),
                    tags.make(&format!("{} (ip)", r.name)),
                )
            };
            vec![
                with(Some("domain"), &r.domain.0, domain_tag),
                with(Some("ip"), &r.ip.0, ip_tag),
            ]
        }
        (true, false) => {
            let tag = tags.make(&r.name);
            vec![with(Some("domain"), &r.domain.0, tag)]
        }
        (false, true) => {
            let tag = tags.make(&r.name);
            vec![with(Some("ip"), &r.ip.0, tag)]
        }
        (false, false) => {
            let tag = tags.make(&r.name);
            vec![with(None, &[], tag)]
        }
    }
}

fn inbound(protocol: &str, listen: &str, login: &Account, sniffing: &Value) -> Result<Value> {
    let (host, port) = split_host_port(listen)?;
    let mut settings = Map::new();
    if protocol == "socks" {
        settings.insert("udp".into(), json!(true));
    }
    if !login.user.is_empty() {
        settings.insert(
            "accounts".into(),
            json!([{"user": login.user, "pass": login.pass}]),
        );
        if protocol == "socks" {
            settings.insert("auth".into(), json!("password"));
        }
    }
    Ok(json!({
        "tag": protocol,
        "protocol": protocol,
        "listen": host,
        "port": port,
        "settings": settings,
        "sniffing": sniffing,
    }))
}

pub fn split_host_port(addr: &str) -> Result<(String, u16)> {
    let (host, port_str) = if let Some(rest) = addr.strip_prefix('[') {
        let (host, rest) = rest
            .split_once(']')
            .ok_or_else(|| anyhow::anyhow!("{addr:?}: expected host:port"))?;
        let port = rest
            .strip_prefix(':')
            .ok_or_else(|| anyhow::anyhow!("{addr:?}: expected host:port"))?;
        (host, port)
    } else {
        addr.rsplit_once(':')
            .ok_or_else(|| anyhow::anyhow!("{addr:?}: expected host:port"))?
    };
    let port: u16 = port_str
        .parse()
        .map_err(|_| anyhow::anyhow!("{addr:?}: bad port"))?;
    if port == 0 {
        bail!("{addr:?}: bad port");
    }
    let host = if host.is_empty() {
        "127.0.0.1".to_string()
    } else {
        host.to_string()
    };
    Ok((host, port))
}

fn is_loopback(host: &str) -> bool {
    host == "localhost"
        || host
            .parse::<std::net::IpAddr>()
            .map(|ip| ip.is_loopback())
            .unwrap_or(false)
}

fn default_first(obs: Vec<Value>, def: &Target, balancers: &[Value]) -> Vec<Value> {
    let mut tag = def.tag().to_string();
    if matches!(def, Target::Balancer(_)) {
        for b in balancers {
            if b.get("tag").and_then(Value::as_str) == Some(tag.as_str())
                && let Some(f) = b.get("fallbackTag").and_then(Value::as_str)
            {
                tag = f.to_string();
            }
        }
    }
    let Some(i) = obs
        .iter()
        .position(|o| o.get("tag").and_then(Value::as_str) == Some(tag.as_str()))
    else {
        return obs;
    };
    if i == 0 {
        return obs;
    }
    let mut out = Vec::with_capacity(obs.len());
    out.push(obs[i].clone());
    out.extend(obs.iter().take(i).cloned());
    out.extend(obs.iter().skip(i + 1).cloned());
    out
}

fn hostnames(obs: &[Value]) -> Vec<String> {
    let mut out = Vec::new();
    let mut add = |h: &str| {
        if !h.is_empty() && !is_ip_or_cidr(h) && !out.contains(&h.to_string()) {
            out.push(h.to_string());
        }
    };
    for ob in obs {
        let Some(settings) = ob.get("settings") else {
            continue;
        };
        if let Some(a) = settings.get("address").and_then(Value::as_str) {
            add(a);
        }
        for key in ["vnext", "servers"] {
            for item in settings
                .get(key)
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
            {
                if let Some(a) = item.get("address").and_then(Value::as_str) {
                    add(a);
                }
            }
        }
        for item in settings
            .get("peers")
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
        {
            if let Some(ep) = item.get("endpoint").and_then(Value::as_str)
                && let Ok((host, _)) = split_host_port(ep)
            {
                add(&host);
            }
        }
    }
    out
}

fn probe_host(xc: &Value) -> Option<String> {
    let dest = xc
        .get("burstObservatory")?
        .get("pingConfig")?
        .get("destination")?
        .as_str()?;
    url::Url::parse(dest).ok()?.host_str().map(str::to_string)
}

fn is_ip_or_cidr(s: &str) -> bool {
    s.parse::<std::net::IpAddr>().is_ok() || s.parse::<ipnet_prefix::Prefix>().is_ok()
}

fn pool_probe(pp: &crate::rules::PoolProbe, provider: &[Value]) -> Value {
    let mut probe = json!({
        "destination": "https://www.gstatic.com/generate_204",
        "interval": "30s",
        "sampling": 2,
        "timeout": "5s",
    });
    if let Some(first) = provider.first().and_then(Value::as_object) {
        probe = crate::share::sanitize_probe(first);
    }
    if !pp.url.is_empty() {
        probe = json!({
            "destination": pp.url,
            "interval": "30s",
            "sampling": 2,
            "timeout": "8s",
        });
    }
    if !pp.interval.is_zero() {
        probe["interval"] = json!(pp.interval.to_string());
    }
    probe
}

fn bind_interface(obs: &mut [Value], iface: &str) {
    if iface.is_empty() {
        return;
    }
    for ob in obs {
        let Some(m) = ob.as_object_mut() else {
            continue;
        };
        let ss = m.entry("streamSettings").or_insert_with(|| json!({}));
        let Some(ss) = ss.as_object_mut() else {
            continue;
        };
        bind_sockopt(ss, iface);
        for key in ["xhttpSettings", "splithttpSettings"] {
            if let Some(x) = ss.get_mut(key).and_then(Value::as_object_mut) {
                if let Some(ds) = x.get_mut("downloadSettings").and_then(Value::as_object_mut) {
                    bind_sockopt(ds, iface);
                }
            }
        }
    }
}

fn bind_sockopt(ss: &mut Map<String, Value>, iface: &str) {
    let so = ss.entry("sockopt").or_insert_with(|| json!({}));
    let Some(so) = so.as_object_mut() else {
        return;
    };
    if so
        .get("dialerProxy")
        .and_then(Value::as_str)
        .unwrap_or("")
        .is_empty()
    {
        so.insert("interface".into(), json!(iface));
    }
}

/// Adds Happ-style fragmentation, noises and mux to one server outbound.
fn apply_tweaks(ob: &mut Value, config: &Config) -> Vec<String> {
    let mut notes = Vec::new();
    let Some(m) = ob.as_object_mut() else {
        return notes;
    };
    let proto = m
        .get("protocol")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let network = m
        .get("streamSettings")
        .and_then(|s| s.get("network"))
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let udp =
        proto == "hysteria" || proto == "wireguard" || network == "kcp" || network == "hysteria";

    let fragment = config.fragment.clone();
    if fragment.enabled && !udp {
        let mut settings = json!({
            "packets": fragment.packets,
            "length": fragment.length.to_string(),
        });
        if !fragment.delay.is_zero() {
            settings["delay"] = json!(fragment.delay.to_string());
        }
        if !fragment.max_split.is_zero() {
            settings["maxSplit"] = json!(fragment.max_split.to_string());
        }
        append_mask(m, "tcp", json!({"type": "fragment", "settings": settings}));
    }

    if config.noises.enabled && udp {
        let mut items = Vec::new();
        for n in &config.noises.items {
            let mut item = json!({
                "type": if n.kind.is_empty() { "array" } else { n.kind.as_str() },
            });
            if let Ok(p) = n.json_packet()
                && !p.is_null()
            {
                item["packet"] = p;
            }
            if !n.rand.is_zero() {
                item["rand"] = json!(n.rand.to_string());
            }
            if !n.rand_range.is_zero() {
                item["randRange"] = json!(n.rand_range.to_string());
            }
            if !n.delay.is_zero() {
                item["delay"] = json!(n.delay.to_string());
            }
            items.push(item);
        }
        append_mask(
            m,
            "udp",
            json!({"type": "noise", "settings": {"noise": items}}),
        );
    }

    if config.mux.enabled {
        let flow = m
            .get("settings")
            .and_then(|s| s.get("flow"))
            .and_then(Value::as_str)
            .unwrap_or("");
        let mux_proto = matches!(
            proto.as_str(),
            "vless" | "vmess" | "trojan" | "shadowsocks" | "socks" | "http"
        );
        if !mux_proto {
            notes.push(format!("mux skipped: not supported by {proto}"));
        } else if !flow.is_empty() {
            notes.push(format!("mux skipped: not compatible with flow {flow}"));
        } else if network == "xhttp" || network == "splithttp" {
            notes.push("mux skipped: XHTTP has its own multiplexing (xmux)".into());
        } else {
            let mut mux = json!({"enabled": true, "concurrency": config.mux.concurrency});
            if config.mux.xudp_concurrency > 0 {
                mux["xudpConcurrency"] = json!(config.mux.xudp_concurrency);
            }
            if !config.mux.xudp_proxy_udp443.is_empty() {
                mux["xudpProxyUDP443"] = json!(config.mux.xudp_proxy_udp443);
            }
            m["mux"] = mux;
        }
    }

    if !config.target_strategy().is_empty() && !m.contains_key("targetStrategy") {
        m.insert("targetStrategy".into(), json!(config.target_strategy()));
    }
    if !config.preferred_ip_strategy().is_empty() {
        let ss = m.entry("streamSettings").or_insert_with(|| json!({}));
        if let Some(ss) = ss.as_object_mut() {
            let so = ss.entry("sockopt").or_insert_with(|| json!({}));
            if let Some(so) = so.as_object_mut()
                && !so.contains_key("domainStrategy")
            {
                so.insert(
                    "domainStrategy".into(),
                    json!(config.preferred_ip_strategy()),
                );
            }
        }
    }

    // Don't leave empty objects behind.
    if let Some(ss) = m.get_mut("streamSettings").and_then(Value::as_object_mut) {
        if ss
            .get("sockopt")
            .and_then(Value::as_object)
            .map(|o| o.is_empty())
            .unwrap_or(false)
        {
            ss.remove("sockopt");
        }
        if ss.is_empty() {
            m.remove("streamSettings");
        }
    }
    notes
}

fn append_mask(ob: &mut Map<String, Value>, layer: &str, mask: Value) {
    let ss = ob.entry("streamSettings").or_insert_with(|| json!({}));
    let Some(ss) = ss.as_object_mut() else {
        return;
    };
    let fm = ss.entry("finalmask").or_insert_with(|| json!({}));
    let Some(fm) = fm.as_object_mut() else {
        return;
    };
    let list = fm.entry(layer).or_insert_with(|| json!([])).as_array_mut();
    match list {
        Some(a) => a.push(mask),
        None => {
            fm.insert(layer.to_string(), json!([mask]));
        }
    }
}

/// Server lookup helper used by the CLI for `use` and `ping`.
pub fn entries_by_group(state: &State) -> BTreeMap<String, Vec<crate::state::Entry>> {
    let mut out: BTreeMap<String, Vec<crate::state::Entry>> = BTreeMap::new();
    for e in state.entries() {
        out.entry(e.group.clone()).or_default().push(e);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::Config;
    use crate::rules::Rules;
    use crate::state::State;

    fn server() -> Server {
        crate::share::parse_link(
            "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls#DE",
        )
        .unwrap()
    }

    #[test]
    fn builds_socks_and_http_inbounds() {
        let cfg = Config::default();
        let rules = Rules::default();
        let state = State::default();
        let s = server();
        let (out, _) = build(Plan {
            config: &cfg,
            rules: &rules,
            state: &state,
            server: Some(&s),
            interface: String::new(),
            tun_listen: None,
            tun_account: None,
        })
        .unwrap();
        assert_eq!(out["inbounds"][0]["protocol"], "socks");
        assert_eq!(out["inbounds"][1]["protocol"], "http");
        assert_eq!(out["outbounds"][0]["tag"], "proxy");
        assert!(out["dns"]["servers"].as_array().unwrap().len() >= 2);
    }

    #[test]
    fn refuses_to_listen_openly() {
        let mut cfg = Config::default();
        cfg.listen.socks = "0.0.0.0:10808".into();
        let rules = Rules::default();
        let state = State::default();
        let s = server();
        assert!(
            build(Plan {
                config: &cfg,
                rules: &rules,
                state: &state,
                server: Some(&s),
                interface: String::new(),
                tun_listen: None,
                tun_account: None,
            })
            .is_err()
        );
    }

    #[test]
    fn rule_targeting_a_server_gets_its_own_tag() {
        let cfg = Config::default();
        let mut rules = Rules::default();
        rules.rules.push(Rule {
            outbound: "server:DE".into(),
            domain: vec!["domain:x.com".into()].into(),
            ..Rule::default()
        });
        let mut state = State::default();
        state.subscriptions.push(crate::state::Subscription {
            name: "S".into(),
            servers: vec![server()],
            ..Default::default()
        });
        let (out, _) = build(Plan {
            config: &cfg,
            rules: &rules,
            state: &state,
            server: Some(&state.entries()[0].server),
            interface: String::new(),
            tun_listen: None,
            tun_account: None,
        })
        .unwrap();
        let tags: Vec<&str> = out["outbounds"]
            .as_array()
            .unwrap()
            .iter()
            .filter_map(|o| o["tag"].as_str())
            .collect();
        assert!(tags.contains(&"server:DE"), "{tags:?}");
    }

    #[test]
    fn splits_listen_addresses() {
        assert_eq!(split_host_port("127.0.0.1:1").unwrap().0, "127.0.0.1");
        assert_eq!(split_host_port(":8080").unwrap().0, "127.0.0.1");
        assert_eq!(split_host_port("[::1]:8080").unwrap().0, "::1");
        assert!(split_host_port("nope").is_err());
    }

    #[test]
    fn rule_tags_are_unique_and_unnamed_rules_have_none() {
        let cfg = Config::default();
        let mut rules = Rules::default();
        rules.rules.push(Rule {
            name: "same".into(),
            outbound: "direct".into(),
            domain: vec!["domain:a.example".into()].into(),
            ip: vec!["1.2.3.4/32".into()].into(),
            ..Rule::default()
        });
        rules.rules.push(Rule {
            name: "same".into(),
            outbound: "direct".into(),
            domain: vec!["domain:b.example".into()].into(),
            ..Rule::default()
        });
        rules.rules.push(Rule {
            outbound: "direct".into(),
            domain: vec!["domain:c.example".into()].into(),
            ip: vec!["5.6.7.8/32".into()].into(),
            ..Rule::default()
        });
        let mut state = State::default();
        state.subscriptions.push(crate::state::Subscription {
            name: "S".into(),
            servers: vec![server()],
            ..Default::default()
        });
        let (out, _) = build(Plan {
            config: &cfg,
            rules: &rules,
            state: &state,
            server: Some(&state.entries()[0].server),
            interface: String::new(),
            tun_listen: None,
            tun_account: None,
        })
        .unwrap();
        let mut tags = Vec::new();
        for r in out["routing"]["rules"].as_array().unwrap() {
            if let Some(tag) = r.get("ruleTag").and_then(Value::as_str) {
                tags.push(tag.to_string());
            }
        }
        let same: Vec<&String> = tags.iter().filter(|t| t.starts_with("same")).collect();
        assert_eq!(same.len(), 3, "{same:?}");
        let unique: std::collections::HashSet<_> = tags.iter().collect();
        assert_eq!(unique.len(), tags.len(), "duplicate ruleTag in {tags:?}");
        for rule in out["routing"]["rules"].as_array().unwrap() {
            let named = rule
                .get("domain")
                .and_then(Value::as_array)
                .map(|d| d.iter().any(|v| v == "domain:c.example"))
                .unwrap_or(false)
                || rule
                    .get("ip")
                    .and_then(Value::as_array)
                    .map(|i| i.iter().any(|v| v == "5.6.7.8/32"))
                    .unwrap_or(false);
            if named {
                assert!(
                    rule.get("ruleTag").is_none(),
                    "unnamed rules must not get a tag: {rule}"
                );
            }
        }
    }

    #[test]
    fn tun_front_forwards_to_loopback() {
        let v = build_tun_front("utun9", 1500, "127.0.0.1:9999", &Account::new()).unwrap();
        assert_eq!(v["inbounds"][0]["protocol"], "tun");
        assert_eq!(v["outbounds"][0]["protocol"], "socks");
    }
}
