//! Share links and Xray JSON configs converted to Xray outbounds.

mod links;
mod sanitize;

use anyhow::{Result, bail};
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};

pub use sanitize::sanitize_probe;

/// Protocols that carry a user's traffic to a remote server.
pub const PROXY_PROTOCOLS: &[&str] = &[
    "vless",
    "vmess",
    "trojan",
    "shadowsocks",
    "socks",
    "http",
    "hysteria",
    "wireguard",
];

/// Outbounds that never carry user traffic to a remote server.
pub const HELPER_PROTOCOLS: &[&str] =
    &["freedom", "blackhole", "dns", "loopback", "direct", "block"];

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Server {
    pub name: String,
    pub protocol: String,
    pub address: String,
    pub port: u16,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub link: Option<String>,
    /// The Xray outbound object.
    pub outbound: Value,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub chain: Vec<Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pool: Option<Pool>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub warnings: Vec<String>,
}

/// A group of outbounds Xray balances between.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Pool {
    /// Members keep their original tags until `outbounds` renames them.
    pub members: Vec<Value>,
    pub selector: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub strategy: Option<Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub probe: Option<Value>,
}

impl Server {
    pub fn primaries(&self) -> usize {
        self.pool.as_ref().map(|p| p.members.len()).unwrap_or(1)
    }

    /// Pool members as standalone servers, or an empty list.
    pub fn members(&self) -> Vec<Server> {
        let Some(pool) = &self.pool else {
            return Vec::new();
        };
        pool.members
            .iter()
            .enumerate()
            .filter_map(|(i, raw)| {
                let ob = raw.as_object()?;
                let (address, port) = endpoint(ob);
                Some(Server {
                    name: format!("{} #{}", self.name, i + 1),
                    protocol: ob.get("protocol")?.as_str()?.to_string(),
                    address,
                    port,
                    link: None,
                    outbound: raw.clone(),
                    chain: self.chain.clone(),
                    pool: None,
                    warnings: Vec::new(),
                })
            })
            .collect()
    }

    /// The server's outbounds: the server tagged `tag` (or pool members
    /// tagged `member_tag`), followed by chain helpers. Sanitized again so
    /// servers saved by older versions get the same treatment.
    pub fn outbounds(&self, tag: &str) -> Result<Vec<Value>> {
        let mut obs: Vec<Value> = Vec::new();
        match &self.pool {
            Some(pool) => obs.extend(pool.members.iter().cloned()),
            None => obs.push(self.outbound.clone()),
        }
        obs.extend(self.chain.iter().cloned());
        let primaries = self.primaries();

        let (mut obs, warnings) = sanitize::sanitize_all(&obs, primaries)
            .map_err(|e| anyhow::anyhow!("server {:?}: {e}", self.name))?;
        let _ = warnings;

        for (i, ob) in obs.iter_mut().enumerate() {
            let Some(m) = ob.as_object_mut() else {
                continue;
            };
            let old = m
                .get("tag")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string();
            let new = if i >= primaries {
                chain_tag(tag, &old)
            } else if self.pool.is_some() {
                member_tag(tag, &old)
            } else {
                tag.to_string()
            };
            m.insert("tag".into(), Value::String(new.clone()));
            rename_dependencies(m, &old, &new);
        }
        Ok(obs)
    }
}

/// Helper outbounds live outside a tag's prefix, so a pool selector (a
/// prefix match) can never pick one.
pub fn chain_tag(tag: &str, helper: &str) -> String {
    format!("chain:{tag}~{}", escape_tag(helper))
}

pub fn member_tag(tag: &str, member: &str) -> String {
    format!("{tag}~{}", escape_tag(member))
}

/// Makes a provider-chosen name safe inside a tag. `~` only separates a
/// tag from its members, and a leading `#` is reserved for index tags.
pub fn escape_tag(s: &str) -> String {
    let mut out = s.replace('%', "%25").replace('~', "%7E");
    if let Some(rest) = out.strip_prefix('#') {
        out = format!("%23{rest}");
    }
    out
}

fn rename_dependencies(m: &mut Map<String, Value>, old: &str, new: &str) {
    fn walk(v: &mut Value, old: &str, new: &str) {
        match v {
            Value::Object(map) => {
                for (k, child) in map.iter_mut() {
                    if let Value::String(s) = child
                        && s == old
                        && (k == "dialerProxy" || matches!(k.as_str(), "tag" | "proxySettings"))
                    {
                        *s = new.to_string();
                    }
                    walk(child, old, new);
                }
            }
            Value::Array(items) => {
                for item in items {
                    walk(item, old, new);
                }
            }
            _ => {}
        }
    }
    // A proxySettings object's tag refers to the helper.
    if let Some(ps) = m.get_mut("proxySettings") {
        if let Some(t) = ps.get_mut("tag")
            && t.as_str() == Some(old)
        {
            *t = Value::String(new.to_string());
        }
    }
    let mut root = Value::Object(m.clone());
    walk(&mut root, old, new);
    if let Value::Object(updated) = root {
        *m = updated;
    }
}

/// Converts one share link into a server.
pub fn parse_link(link: &str) -> Result<Server> {
    let link = link.trim();
    let Some((scheme, _)) = link.split_once("://") else {
        bail!("not a share link: {:?}", truncate(link, 40));
    };
    let mut s = match scheme.to_ascii_lowercase().as_str() {
        "vless" => links::parse_vless(link)?,
        "vmess" => links::parse_vmess(link)?,
        "trojan" => links::parse_trojan(link)?,
        "ss" => links::parse_shadowsocks(link)?,
        "hysteria2" | "hy2" => links::parse_hysteria2(link)?,
        "socks" | "socks5" | "socks5h" => links::parse_socks(link)?,
        "http" | "https" => links::parse_http(link)?,
        "wireguard" | "wg" => links::parse_wireguard(link)?,
        "happ" => bail!(
            "happ:// links are app-specific (often encrypted) and can't be imported; use the plain subscription URL instead"
        ),
        other => bail!("unsupported scheme {other:?}"),
    };
    s.link = Some(link.to_string());
    if s.name.is_empty() {
        s.name = format!("{}:{}", s.address, s.port);
    }
    Ok(s)
}

/// Parses newline-separated links, skipping blanks and comments. Failures
/// are collected instead of aborting the whole list.
pub fn parse_links(text: &str) -> (Vec<Server>, Vec<anyhow::Error>) {
    let mut servers = Vec::new();
    let mut errs = Vec::new();
    for line in text.lines() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') || line.starts_with("//") {
            continue;
        }
        match parse_link(line) {
            Ok(s) => servers.push(s),
            Err(e) => errs.push(e),
        }
    }
    (servers, errs)
}

/// Parses an Xray JSON config, or an array of them (what panels like
/// Remnawave/Marzban serve to Happ). Each config becomes one server.
pub fn parse_xray_json(data: &[u8]) -> (Vec<Server>, Vec<anyhow::Error>) {
    let text = String::from_utf8_lossy(data);
    let text = text.trim();
    let parsed: Result<Vec<Value>, _> = if text.starts_with('[') {
        serde_json::from_str(text).map_err(|e| anyhow::anyhow!("json: {e}"))
    } else {
        serde_json::from_str::<Value>(text)
            .map(|v| vec![v])
            .map_err(|e| anyhow::anyhow!("json: {e}"))
    };
    let configs = match parsed {
        Ok(c) => c,
        Err(e) => return (Vec::new(), vec![e]),
    };
    let mut servers = Vec::new();
    let mut errs = Vec::new();
    for (i, cfg) in configs.iter().enumerate() {
        match server_from_config(cfg) {
            Ok(s) => servers.push(s),
            Err(e) => errs.push(anyhow::anyhow!("config #{}: {e}", i + 1)),
        }
    }
    (servers, errs)
}

fn server_from_config(cfg: &Value) -> Result<Server> {
    if let Some(s) = pool_from_config(cfg)? {
        return Ok(s);
    }
    let outbounds = cfg
        .get("outbounds")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    let mut by_tag: std::collections::HashMap<String, Value> = std::collections::HashMap::new();
    let mut main: Option<Value> = None;
    for ob in &outbounds {
        let Some(m) = ob.as_object() else { continue };
        let tag = m.get("tag").and_then(Value::as_str).unwrap_or("");
        let proto = m.get("protocol").and_then(Value::as_str).unwrap_or("");
        if !tag.is_empty() {
            by_tag.insert(tag.to_string(), ob.clone());
        }
        if tag == "proxy" && HELPER_PROTOCOLS.contains(&proto) {
            bail!("the \"proxy\" outbound is {proto}, which doesn't go through a server");
        }
        if tag == "proxy" || (main.is_none() && !HELPER_PROTOCOLS.contains(&proto)) {
            main = Some(ob.clone());
        }
    }
    let main = main.ok_or_else(|| anyhow::anyhow!("no proxy outbound found"))?;
    let main_obj = main
        .as_object()
        .ok_or_else(|| anyhow::anyhow!("bad outbound"))?;
    if !main_obj.contains_key("protocol") {
        bail!("proxy outbound has no protocol");
    }

    let mut chain = Vec::new();
    let mut seen = std::collections::HashSet::new();
    let main_tag = main_obj
        .get("tag")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    seen.insert(main_tag);
    let mut queue = dependencies(main_obj);
    while let Some(tag) = queue.pop() {
        if !seen.insert(tag.clone()) {
            continue;
        }
        let dep = by_tag
            .get(&tag)
            .ok_or_else(|| anyhow::anyhow!("outbound references unknown tag {tag:?}"))?;
        chain.push(dep.clone());
        if let Some(d) = dep.as_object() {
            queue.extend(dependencies(d));
        }
    }

    let mut all = vec![main];
    all.extend(chain);
    let (mut obs, warnings) = sanitize::sanitize_all(&all, 1)?;
    let main = obs.remove(0);
    let chain = obs;

    let ob = main.as_object().expect("sanitized outbound is an object");
    let protocol = ob
        .get("protocol")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let (address, port) = endpoint(ob);
    let mut name = cfg
        .get("remarks")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    if name.is_empty() {
        name = format!("{address}:{port}");
    }
    Ok(Server {
        name,
        protocol,
        address,
        port,
        link: None,
        outbound: main,
        chain,
        pool: None,
        warnings,
    })
}

fn pool_from_config(cfg: &Value) -> Result<Option<Server>> {
    let routing = cfg.get("routing").and_then(Value::as_object);
    let Some(routing) = routing else {
        return Ok(None);
    };
    let balancers = routing
        .get("balancers")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    if balancers.is_empty() {
        return Ok(None);
    }
    let mut target = String::new();
    for rule in routing
        .get("rules")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
    {
        let Some(rule) = rule.as_object() else {
            continue;
        };
        let Some(bt) = rule.get("balancerTag").and_then(Value::as_str) else {
            continue;
        };
        let inbounds = rule
            .get("inboundTag")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default();
        let for_user = inbounds.is_empty()
            || inbounds
                .iter()
                .any(|i| matches!(i.as_str(), Some("socks") | Some("http")));
        if for_user {
            target = bt.to_string();
            break;
        }
    }
    if target.is_empty() {
        return Ok(None);
    }
    let balancer = balancers
        .iter()
        .find(|b| b.get("tag").and_then(Value::as_str) == Some(target.as_str()))
        .ok_or_else(|| anyhow::anyhow!("routing uses unknown balancer {target:?}"))?;
    let selector: Vec<String> = balancer
        .get("selector")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|s| s.as_str().filter(|s| !s.is_empty()).map(str::to_string))
        .collect();

    let outbounds = cfg
        .get("outbounds")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    let mut by_tag = std::collections::HashMap::new();
    let mut members = Vec::new();
    for ob in &outbounds {
        let Some(m) = ob.as_object() else { continue };
        let tag = m.get("tag").and_then(Value::as_str).unwrap_or("");
        if tag.is_empty() {
            continue;
        }
        by_tag.insert(tag.to_string(), ob.clone());
        let proto = m.get("protocol").and_then(Value::as_str).unwrap_or("");
        if HELPER_PROTOCOLS.contains(&proto) {
            continue;
        }
        if selector.iter().any(|s| tag.starts_with(s)) {
            members.push(ob.clone());
        }
    }
    if members.is_empty() {
        bail!("balancer {target:?} has no servers");
    }

    let mut seen: std::collections::HashSet<String> = members
        .iter()
        .filter_map(|m| m.get("tag").and_then(Value::as_str).map(str::to_string))
        .collect();
    let mut queue = Vec::new();
    for m in &members {
        if let Some(m) = m.as_object() {
            queue.extend(dependencies(m));
        }
    }
    let mut chain = Vec::new();
    while let Some(tag) = queue.pop() {
        if !seen.insert(tag.clone()) {
            continue;
        }
        let dep = by_tag
            .get(&tag)
            .ok_or_else(|| anyhow::anyhow!("outbound references unknown tag {tag:?}"))?;
        chain.push(dep.clone());
        if let Some(d) = dep.as_object() {
            queue.extend(dependencies(d));
        }
    }

    let mut all = members.clone();
    all.extend(chain.clone());
    let (obs, warnings) = sanitize::sanitize_all(&all, members.len())?;
    let (clean_members, clean_chain) = obs.split_at(members.len());

    let first = clean_members[0]
        .as_object()
        .ok_or_else(|| anyhow::anyhow!("bad balancer member"))?;
    let protocol = first
        .get("protocol")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let (address, port) = endpoint(first);
    let mut name = cfg
        .get("remarks")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    if name.is_empty() {
        name = format!("{address}:{port}");
    }
    Ok(Some(Server {
        name,
        protocol,
        address,
        port,
        link: None,
        outbound: clean_members[0].clone(),
        chain: clean_chain.to_vec(),
        pool: Some(Pool {
            members: clean_members.to_vec(),
            selector,
            strategy: balancer.get("strategy").cloned(),
            probe: cfg
                .get("burstObservatory")
                .and_then(|b| b.get("pingConfig"))
                .cloned(),
        }),
        warnings,
    }))
}

fn dependencies(m: &Map<String, Value>) -> Vec<String> {
    let mut out = Vec::new();
    if let Some(t) = m
        .get("proxySettings")
        .and_then(|p| p.get("tag"))
        .and_then(Value::as_str)
    {
        out.push(t.to_string());
    }
    if let Some(t) = m
        .get("streamSettings")
        .and_then(|s| s.get("sockopt"))
        .and_then(|s| s.get("dialerProxy"))
        .and_then(Value::as_str)
    {
        out.push(t.to_string());
    }
    for key in ["xhttpSettings", "splithttpSettings"] {
        if let Some(t) = m
            .get("streamSettings")
            .and_then(|s| s.get(key))
            .and_then(|x| x.get("downloadSettings"))
            .and_then(|d| d.get("sockopt"))
            .and_then(|s| s.get("dialerProxy"))
            .and_then(Value::as_str)
        {
            out.push(t.to_string());
        }
    }
    out
}

fn endpoint(m: &Map<String, Value>) -> (String, u16) {
    if let Some(settings) = m.get("settings") {
        if let Some(a) = settings.get("address").and_then(Value::as_str) {
            let p = settings
                .get("port")
                .and_then(|p| p.as_u64().or_else(|| p.as_str()?.parse().ok()))
                .unwrap_or(0);
            return (a.to_string(), p as u16);
        }
        for key in ["vnext", "servers"] {
            if let Some(first) = settings
                .get(key)
                .and_then(|v| v.as_array())
                .and_then(|a| a.first())
            {
                let a = first
                    .get("address")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                let p = first.get("port").and_then(Value::as_u64).unwrap_or(0) as u16;
                return (a, p);
            }
        }
    }
    (String::new(), 0)
}

pub(crate) fn decode_base64(s: &str) -> Result<Vec<u8>> {
    use base64::Engine;
    let cleaned: String = s
        .trim()
        .chars()
        .filter(|c| !matches!(c, '\n' | '\r' | ' '))
        .collect();
    let cleaned = cleaned.trim_end_matches('=');
    if let Ok(v) = base64::engine::general_purpose::STANDARD_NO_PAD.decode(cleaned) {
        return Ok(v);
    }
    base64::engine::general_purpose::URL_SAFE_NO_PAD
        .decode(cleaned)
        .map_err(|e| anyhow::anyhow!("base64: {e}"))
}

fn truncate(s: &str, n: usize) -> &str {
    match s.char_indices().nth(n) {
        Some((i, _)) => &s[..i],
        None => s,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn escapes_tags() {
        assert_eq!(escape_tag("a~b%c"), "a%7Eb%25c");
        assert_eq!(escape_tag("#1"), "%231");
        assert_eq!(member_tag("proxy", "x"), "proxy~x");
        assert_eq!(chain_tag("proxy", "x"), "chain:proxy~x");
    }

    #[test]
    fn parses_vless_reality() {
        let s = parse_link(
            "vless://11111111-2222-3333-4444-555555555555@example.com:443?type=tcp&security=reality&sni=www.microsoft.com&fp=chrome&pbk=PUBKEY&sid=abc&flow=xtls-rprx-vision#My%20Server",
        )
        .unwrap();
        assert_eq!(s.name, "My Server");
        assert_eq!(s.protocol, "vless");
        assert_eq!(s.address, "example.com");
        assert_eq!(s.port, 443);
        let ob = &s.outbound;
        assert_eq!(ob["streamSettings"]["security"], "reality");
        assert_eq!(ob["settings"]["flow"], "xtls-rprx-vision");
    }

    #[test]
    fn parses_vmess_base64() {
        let body = serde_json::json!({
            "v": "2", "ps": "vm", "add": "1.2.3.4", "port": "8080",
            "id": "uuid", "net": "ws", "path": "/ws", "host": "h", "tls": "tls"
        });
        use base64::Engine;
        let enc = base64::engine::general_purpose::STANDARD.encode(body.to_string());
        let s = parse_link(&format!("vmess://{enc}")).unwrap();
        assert_eq!(s.name, "vm");
        assert_eq!(s.port, 8080);
        assert_eq!(s.outbound["streamSettings"]["wsSettings"]["path"], "/ws");
    }

    #[test]
    fn parses_shadowsocks_sip002() {
        use base64::Engine;
        let user = base64::engine::general_purpose::STANDARD.encode("aes-256-gcm:pw");
        let s = parse_link(&format!("ss://{user}@example.com:8388#SS")).unwrap();
        assert_eq!(s.protocol, "shadowsocks");
        assert_eq!(s.outbound["settings"]["method"], "aes-256-gcm");
        assert_eq!(s.outbound["settings"]["password"], "pw");
    }

    #[test]
    fn parses_hysteria2_obfs_and_hop() {
        let s = parse_link(
            "hysteria2://user:pass@example.com:443?sni=x&obfs=salamander&obfs-password=p&mport=1000-2000&hop-interval=30",
        )
        .unwrap();
        assert_eq!(
            s.outbound["streamSettings"]["hysteriaSettings"]["auth"],
            "user:pass"
        );
        assert_eq!(
            s.outbound["streamSettings"]["finalmask"]["udp"][0]["type"],
            "salamander"
        );
        assert_eq!(
            s.outbound["streamSettings"]["finalmask"]["quicParams"]["udpHop"]["ports"],
            "1000-2000"
        );
    }

    #[test]
    fn parses_socks_and_http() {
        let s = parse_link("socks5://u:p@127.0.0.1:1080#s").unwrap();
        assert_eq!(s.outbound["settings"]["user"], "u");
        let h = parse_link("https://example.com:8443#h").unwrap();
        assert_eq!(h.outbound["streamSettings"]["security"], "tls");
    }

    #[test]
    fn parses_xray_json() {
        let cfg = serde_json::json!({
            "remarks": "json server",
            "outbounds": [
                {"tag": "direct", "protocol": "freedom"},
                {"tag": "proxy", "protocol": "trojan", "settings": {"address": "a.com", "port": 443, "password": "p"}}
            ]
        });
        let (servers, errs) = parse_xray_json(cfg.to_string().as_bytes());
        assert!(errs.is_empty(), "{errs:?}");
        assert_eq!(servers.len(), 1);
        assert_eq!(servers[0].name, "json server");
        assert_eq!(servers[0].protocol, "trojan");
    }

    #[test]
    fn rejects_proxy_tag_that_is_direct() {
        let cfg = serde_json::json!({
            "outbounds": [{"tag": "proxy", "protocol": "freedom"}]
        });
        let (_, errs) = parse_xray_json(cfg.to_string().as_bytes());
        assert_eq!(errs.len(), 1);
    }
}
