//! Parsers for the individual share-link schemes.

use std::collections::HashMap;

use anyhow::{Context, Result, bail};
use percent_encoding::percent_decode_str;
use serde_json::{Map, Value, json};
use url::Url;

use super::{Server, decode_base64, sanitize};

struct StdUrl {
    url: Url,
    q: HashMap<String, String>,
}

impl StdUrl {
    fn port(&self) -> Result<u16> {
        let p = self
            .url
            .port()
            .or_else(|| self.url.port_or_known_default())
            .with_context(|| "missing port")?;
        if p == 0 {
            bail!("bad port");
        }
        Ok(p)
    }

    fn name(&self) -> String {
        let name = self.url.fragment().unwrap_or("");
        percent_decode_str(name)
            .decode_utf8_lossy()
            .trim()
            .to_string()
    }

    fn get(&self, keys: &[&str]) -> String {
        for k in keys {
            if let Some(v) = self.q.get(*k)
                && !v.is_empty()
            {
                return v.clone();
            }
        }
        String::new()
    }

    fn user(&self) -> String {
        percent_decode_str(self.url.username())
            .decode_utf8_lossy()
            .to_string()
    }

    fn pass(&self) -> Option<String> {
        self.url
            .password()
            .map(|p| percent_decode_str(p).decode_utf8_lossy().to_string())
    }
}

/// Percent-encodes `/` in the userinfo. Base64 keys and passwords often
/// contain it unescaped, which would otherwise end the authority early.
fn escape_userinfo(link: &str) -> String {
    let Some((scheme, rest)) = link.split_once("://") else {
        return link.to_string();
    };
    let end = rest.find(['?', '#']).unwrap_or(rest.len());
    let authority = &rest[..end];
    let Some(at) = authority.find('@') else {
        return link.to_string();
    };
    if !rest[..at].contains('/') {
        return link.to_string();
    }
    format!(
        "{scheme}://{}{}",
        rest[..at].replace('/', "%2F"),
        &rest[at..]
    )
}

fn parse_std(link: &str) -> Result<StdUrl> {
    let link = escape_userinfo(link);
    let url = Url::parse(&link).with_context(|| "bad URL")?;
    if url.host_str().unwrap_or("").is_empty() {
        bail!("missing host");
    }
    if url.port().is_none() && url.port_or_known_default().is_none() {
        bail!("missing port");
    }
    let mut q = HashMap::new();
    for (k, v) in url.query_pairs() {
        q.entry(k.into_owned()).or_insert(v.into_owned());
    }
    Ok(StdUrl { url, q })
}

struct StreamParams {
    network: String,
    security: String,
    host: String,
    path: String,
    header_type: String,
    sni: String,
    alpn: String,
    fingerprint: String,
    service_name: String,
    authority: String,
    mode: String,
    extra: String,
    seed: String,
    public_key: String,
    short_id: String,
    spider_x: String,
    pqv: String,
    pcs: String,
    vcn: String,
    ech: String,
    insecure: bool,
}

impl StreamParams {
    fn from_query(u: &StdUrl, default_security: &str) -> Self {
        Self {
            network: u.get(&["type", "net"]),
            security: or_default(u.get(&["security"]), default_security),
            host: u.get(&["host"]),
            path: u.get(&["path"]),
            header_type: u.get(&["headerType"]),
            sni: u.get(&["sni", "peer"]),
            alpn: u.get(&["alpn"]),
            fingerprint: u.get(&["fp"]),
            service_name: u.get(&["serviceName"]),
            authority: u.get(&["authority"]),
            mode: u.get(&["mode"]),
            extra: u.get(&["extra"]),
            seed: u.get(&["seed"]),
            public_key: u.get(&["pbk", "password"]),
            short_id: u.get(&["sid"]),
            spider_x: u.get(&["spx"]),
            pqv: u.get(&["pqv"]),
            pcs: u.get(&["pcs", "pinSHA256"]),
            vcn: u.get(&["vcn"]),
            ech: u.get(&["ech"]),
            insecure: is_true(&u.get(&["allowInsecure", "insecure"])),
        }
    }

    fn build(&self, default_sni: &str) -> (Map<String, Value>, Vec<String>) {
        let mut warnings = Vec::new();
        let mut network = self.network.to_ascii_lowercase();
        match network.as_str() {
            "" | "tcp" | "raw" => network = "raw".into(),
            "splithttp" => network = "xhttp".into(),
            "http" | "h2" => {
                warnings.push("h2 transport is not supported by Xray anymore; using xhttp".into());
                network = "xhttp".into();
            }
            _ => {}
        }
        let mut ss = Map::new();
        ss.insert("network".into(), json!(network));

        match network.as_str() {
            "raw" => {
                if self.header_type == "http" {
                    let mut req = Map::new();
                    if !self.path.is_empty() {
                        req.insert(
                            "path".into(),
                            json!(self.path.split(',').collect::<Vec<_>>()),
                        );
                    }
                    if !self.host.is_empty() {
                        let mut headers = Map::new();
                        headers.insert(
                            "Host".into(),
                            json!(self.host.split(',').collect::<Vec<_>>()),
                        );
                        req.insert("headers".into(), Value::Object(headers));
                    }
                    ss.insert(
                        "rawSettings".into(),
                        json!({"header": {"type": "http", "request": req}}),
                    );
                }
            }
            "ws" => {
                let mut ws = Map::new();
                ws.insert("path".into(), json!(or_default(self.path.clone(), "/")));
                if !self.host.is_empty() {
                    ws.insert("host".into(), json!(self.host));
                }
                ss.insert("wsSettings".into(), Value::Object(ws));
            }
            "httpupgrade" => {
                let mut hu = Map::new();
                hu.insert("path".into(), json!(or_default(self.path.clone(), "/")));
                if !self.host.is_empty() {
                    hu.insert("host".into(), json!(self.host));
                }
                ss.insert("httpupgradeSettings".into(), Value::Object(hu));
            }
            "grpc" => {
                let mut g = Map::new();
                g.insert("serviceName".into(), json!(self.service_name));
                if !self.authority.is_empty() {
                    g.insert("authority".into(), json!(self.authority));
                }
                if self.mode == "multi" {
                    g.insert("multiMode".into(), json!(true));
                }
                ss.insert("grpcSettings".into(), Value::Object(g));
            }
            "xhttp" => {
                let mut x = Map::new();
                x.insert("path".into(), json!(or_default(self.path.clone(), "/")));
                if !self.host.is_empty() {
                    x.insert("host".into(), json!(self.host));
                }
                if !self.mode.is_empty() {
                    x.insert("mode".into(), json!(self.mode));
                }
                if !self.extra.is_empty() {
                    match serde_json::from_str::<Value>(&self.extra) {
                        Ok(Value::Object(extra)) => {
                            for (k, v) in extra {
                                x.insert(k, v);
                            }
                        }
                        Ok(_) => warnings.push("ignored xhttp extra: not a JSON object".into()),
                        Err(e) => warnings.push(format!("ignored malformed xhttp extra: {e}")),
                    }
                }
                ss.insert("xhttpSettings".into(), Value::Object(x));
            }
            "kcp" | "mkcp" => {
                ss.insert("network".into(), json!("kcp"));
                let mut k = Map::new();
                if !self.seed.is_empty() {
                    k.insert("seed".into(), json!(self.seed));
                }
                if !self.header_type.is_empty() && self.header_type != "none" {
                    k.insert("header".into(), json!({ "type": self.header_type }));
                }
                ss.insert("kcpSettings".into(), Value::Object(k));
            }
            other => warnings.push(format!("unknown transport {other:?} passed through as-is")),
        }

        let mut sni = self.sni.clone();
        if sni.is_empty() {
            sni = self.host.clone();
        }
        if sni.is_empty() {
            sni = default_sni.to_string();
        }

        match self.security.to_ascii_lowercase().as_str() {
            "" | "none" => {}
            "tls" | "xtls" => {
                ss.insert("security".into(), json!("tls"));
                let mut tls = Map::new();
                tls.insert("serverName".into(), json!(sni));
                if !self.fingerprint.is_empty() {
                    tls.insert("fingerprint".into(), json!(self.fingerprint));
                }
                if !self.alpn.is_empty() {
                    tls.insert("alpn".into(), json!(split_list(&self.alpn)));
                }
                if !self.pcs.is_empty() {
                    tls.insert("pinnedPeerCertSha256".into(), json!(self.pcs));
                }
                if !self.vcn.is_empty() {
                    tls.insert("verifyPeerCertByName".into(), json!(self.vcn));
                }
                if !self.ech.is_empty() {
                    tls.insert("echConfigList".into(), json!(self.ech));
                }
                if self.insecure && self.pcs.is_empty() {
                    warnings.push(
                        "allowInsecure is no longer supported by Xray; certificate will be verified"
                            .into(),
                    );
                }
                ss.insert("tlsSettings".into(), Value::Object(tls));
            }
            "reality" => {
                ss.insert("security".into(), json!("reality"));
                let mut r = Map::new();
                r.insert("serverName".into(), json!(sni));
                r.insert("password".into(), json!(self.public_key));
                r.insert(
                    "fingerprint".into(),
                    json!(or_default(self.fingerprint.clone(), "chrome")),
                );
                if !self.short_id.is_empty() {
                    r.insert("shortId".into(), json!(self.short_id));
                }
                if !self.spider_x.is_empty() {
                    r.insert("spiderX".into(), json!(self.spider_x));
                }
                if !self.pqv.is_empty() {
                    r.insert("mldsa65Verify".into(), json!(self.pqv));
                }
                ss.insert("realitySettings".into(), Value::Object(r));
            }
            other => warnings.push(format!("unknown security {other:?} ignored")),
        }
        (ss, warnings)
    }
}

pub fn parse_vless(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let id = u.user();
    if id.is_empty() {
        bail!("missing user id");
    }
    let (stream, warnings) =
        StreamParams::from_query(&u, "none").build(u.url.host_str().unwrap_or(""));
    let mut settings = Map::new();
    settings.insert("address".into(), json!(u.url.host_str().unwrap_or("")));
    settings.insert("port".into(), json!(port));
    settings.insert("id".into(), json!(id));
    settings.insert(
        "encryption".into(),
        json!(or_default(u.get(&["encryption"]), "none")),
    );
    let flow = u.get(&["flow"]);
    if !flow.is_empty() {
        settings.insert("flow".into(), json!(flow));
    }
    new_server(
        u.name(),
        "vless",
        u.url.host_str().unwrap_or(""),
        port,
        Value::Object(settings),
        Some(Value::Object(stream)),
        warnings,
    )
}

pub fn parse_trojan(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let password = u.user();
    if password.is_empty() {
        bail!("missing password");
    }
    let (stream, warnings) =
        StreamParams::from_query(&u, "tls").build(u.url.host_str().unwrap_or(""));
    let settings = json!({
        "address": u.url.host_str().unwrap_or(""),
        "port": port,
        "password": password,
    });
    new_server(
        u.name(),
        "trojan",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        Some(Value::Object(stream)),
        warnings,
    )
}

pub fn parse_vmess(link: &str) -> Result<Server> {
    let body = &link["vmess://".len()..];
    let body = body.split('#').next().unwrap_or("");
    let raw = decode_base64(body)?;
    let v: Value = serde_json::from_slice(&raw).with_context(|| "json")?;
    let obj = v.as_object().with_context(|| "json: expected an object")?;
    let s = |k: &str| -> String {
        match obj.get(k) {
            Some(Value::String(s)) => s.clone(),
            Some(Value::Number(n)) => n.to_string(),
            Some(Value::Bool(b)) => b.to_string(),
            _ => String::new(),
        }
    };
    let address = s("add");
    let port: u16 = s("port")
        .parse()
        .map_err(|_| anyhow::anyhow!("bad port {:?}", s("port")))?;
    if port == 0 || address.is_empty() || s("id").is_empty() {
        bail!("missing address or id");
    }
    let mut p = StreamParams {
        network: s("net"),
        security: s("tls"),
        host: s("host"),
        path: s("path"),
        header_type: s("type"),
        sni: s("sni"),
        alpn: s("alpn"),
        fingerprint: s("fp"),
        service_name: String::new(),
        authority: String::new(),
        mode: s("mode"),
        extra: String::new(),
        seed: String::new(),
        public_key: String::new(),
        short_id: String::new(),
        spider_x: String::new(),
        pqv: String::new(),
        pcs: String::new(),
        vcn: String::new(),
        ech: String::new(),
        insecure: is_true(&s("allowInsecure")) || is_true(&s("insecure")),
    };
    if p.network == "grpc" {
        p.service_name = p.path.clone();
        p.mode = s("type");
        p.header_type = String::new();
    }
    if p.network == "kcp" {
        p.seed = p.path.clone();
    }
    let (stream, warnings) = p.build(&address);
    let settings = json!({
        "address": address,
        "port": port,
        "id": s("id"),
        "security": or_default(s("scy"), "auto"),
    });
    new_server(
        s("ps"),
        "vmess",
        &address,
        port,
        settings,
        Some(Value::Object(stream)),
        warnings,
    )
}

pub fn parse_shadowsocks(link: &str) -> Result<Server> {
    let mut rest = &link["ss://".len()..];
    let mut name = String::new();
    if let Some((before, frag)) = rest.split_once('#') {
        name = percent_decode_str(frag)
            .decode_utf8_lossy()
            .trim()
            .to_string();
        rest = before;
    }
    let mut owned;
    if !rest.contains('@') {
        let (body, query) = match rest.split_once('?') {
            Some((b, q)) => (b, Some(q)),
            None => (rest, None),
        };
        let dec = decode_base64(body)?;
        owned = String::from_utf8_lossy(&dec).to_string();
        if let Some(q) = query {
            owned.push('?');
            owned.push_str(q);
        }
        rest = &owned;
    }
    let u = parse_std(&format!("ss://{rest}"))?;
    let port = u.port()?;
    let (method, password) = match u.pass() {
        Some(p) => (u.user(), p),
        None => {
            let dec = decode_base64(&u.user())?;
            let s = String::from_utf8_lossy(&dec);
            match s.split_once(':') {
                Some((m, p)) => (m.to_string(), p.to_string()),
                None => bail!("decode userinfo: expected method:password"),
            }
        }
    };
    if method.is_empty() || password.is_empty() {
        bail!("missing method or password");
    }
    let mut warnings = Vec::new();
    let plugin = u.get(&["plugin"]);
    if !plugin.is_empty() {
        warnings.push(format!("shadowsocks plugins are not supported: {plugin}"));
    }
    let mut settings = json!({
        "address": u.url.host_str().unwrap_or(""),
        "port": port,
        "method": method,
        "password": password,
    });
    if is_true(&u.get(&["uot"])) {
        settings["uot"] = json!(true);
    }
    new_server(
        name.trim(),
        "shadowsocks",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        Some(json!({"network": "raw"})),
        warnings,
    )
}

pub fn parse_hysteria2(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let mut auth = u.user();
    if let Some(p) = u.pass() {
        auth.push(':');
        auth.push_str(&p);
    }
    let mut tls = json!({
        "serverName": or_default(u.get(&["sni", "peer"]), u.url.host_str().unwrap_or("")),
        "alpn": ["h3"],
    });
    let mut warnings = Vec::new();
    let pcs = u.get(&["pinSHA256", "pcs"]);
    if !pcs.is_empty() {
        tls["pinnedPeerCertSha256"] = json!(pcs);
    } else if is_true(&u.get(&["insecure"])) {
        warnings
            .push("insecure is no longer supported by Xray; certificate will be verified".into());
    }
    let mut stream = json!({
        "network": "hysteria",
        "security": "tls",
        "tlsSettings": tls,
        "hysteriaSettings": {"version": 2, "auth": auth},
    });
    let obfs = u.get(&["obfs"]);
    if !obfs.is_empty() {
        if obfs != "salamander" {
            bail!("unsupported obfs {obfs:?}");
        }
        stream["finalmask"] = json!({"udp": [{
            "type": "salamander",
            "settings": {"password": u.get(&["obfs-password"])}
        }]});
    }
    let mut quic = Map::new();
    let mport = u.get(&["mport"]);
    if !mport.is_empty() {
        let mut hop = Map::new();
        hop.insert("ports".into(), json!(mport));
        let iv = u.get(&["hop-interval", "hopInterval"]);
        if !iv.is_empty() {
            hop.insert("interval".into(), json!(iv.trim_end_matches('s')));
        }
        quic.insert("udpHop".into(), Value::Object(hop));
    }
    let cc = u.get(&["congestion"]);
    if !cc.is_empty() {
        quic.insert("congestion".into(), json!(cc));
    }
    if !quic.is_empty() {
        if stream.get("finalmask").is_none() {
            stream["finalmask"] = json!({});
        }
        stream["finalmask"]["quicParams"] = Value::Object(quic);
    }
    let settings = json!({"version": 2, "address": u.url.host_str().unwrap_or(""), "port": port});
    new_server(
        u.name(),
        "hysteria",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        Some(stream),
        warnings,
    )
}

pub fn parse_socks(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let mut settings = json!({
        "address": u.url.host_str().unwrap_or(""),
        "port": port,
    });
    let mut user = u.user();
    let mut pass = u.pass();
    if !user.is_empty() && pass.is_none() {
        if let Ok(dec) = decode_base64(&user) {
            let s = String::from_utf8_lossy(&dec);
            if let Some((a, b)) = s.split_once(':') {
                user = a.to_string();
                pass = Some(b.to_string());
            }
        }
    }
    if !user.is_empty() {
        settings["user"] = json!(user);
        settings["pass"] = json!(pass.unwrap_or_default());
    }
    new_server(
        u.name(),
        "socks",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        None,
        Vec::new(),
    )
}

pub fn parse_http(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let mut settings = json!({
        "address": u.url.host_str().unwrap_or(""),
        "port": port,
    });
    if !u.user().is_empty() {
        settings["user"] = json!(u.user());
        settings["pass"] = json!(u.pass().unwrap_or_default());
    }
    let stream = if u.url.scheme() == "https" || u.get(&["security"]) == "tls" {
        let mut tls = Map::new();
        tls.insert(
            "serverName".into(),
            json!(or_default(u.get(&["sni"]), u.url.host_str().unwrap_or(""))),
        );
        let fp = u.get(&["fp"]);
        if !fp.is_empty() {
            tls.insert("fingerprint".into(), json!(fp));
        }
        Some(json!({"network": "raw", "security": "tls", "tlsSettings": tls}))
    } else {
        None
    };
    new_server(
        u.name(),
        "http",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        stream,
        Vec::new(),
    )
}

pub fn parse_wireguard(link: &str) -> Result<Server> {
    let u = parse_std(link)?;
    let port = u.port()?;
    let mut secret = u.user();
    if secret.is_empty() {
        secret = u.get(&["privatekey", "privateKey", "secretKey"]);
    }
    let public = u.get(&["publickey", "publicKey", "peer_public_key"]);
    if secret.is_empty() || public.is_empty() {
        bail!("missing private or public key");
    }
    let secret = secret.replace(' ', "+");
    let public = public.replace(' ', "+");
    let mut addresses = split_list(&u.get(&["address", "ip", "local_address"]));
    if addresses.is_empty() {
        addresses.push("10.0.0.2/32".into());
    }
    let mut peer = Map::new();
    peer.insert("publicKey".into(), json!(public));
    peer.insert("endpoint".into(), json!(endpoint_host(&u)));
    let psk = u.get(&["presharedkey", "preSharedKey", "psk"]);
    if !psk.is_empty() {
        peer.insert("preSharedKey".into(), json!(psk.replace(' ', "+")));
    }
    if let Ok(ka) = u.get(&["keepalive"]).parse::<i64>()
        && ka > 0
    {
        peer.insert("keepAlive".into(), json!(ka));
    }
    let mut settings = json!({
        "secretKey": secret,
        "address": addresses,
        "peers": [Value::Object(peer)],
    });
    if let Ok(mtu) = u.get(&["mtu"]).parse::<i64>()
        && mtu > 0
    {
        settings["mtu"] = json!(mtu);
    }
    let reserved = u.get(&["reserved"]);
    if !reserved.is_empty() {
        let mut vals = Vec::new();
        for part in split_list(&reserved) {
            let n: i64 = part
                .parse()
                .map_err(|_| anyhow::anyhow!("bad reserved value {:?}", reserved))?;
            if !(0..=255).contains(&n) {
                bail!("bad reserved value {:?}", reserved);
            }
            vals.push(n);
        }
        settings["reserved"] = json!(vals);
    }
    new_server(
        u.name(),
        "wireguard",
        u.url.host_str().unwrap_or(""),
        port,
        settings,
        None,
        Vec::new(),
    )
}

fn endpoint_host(u: &StdUrl) -> String {
    let host = u.url.host_str().unwrap_or("");
    let port = u.port().unwrap_or(0);
    if host.contains(':') && !host.starts_with('[') {
        format!("[{host}]:{port}")
    } else {
        format!("{host}:{port}")
    }
}

fn new_server(
    name: impl Into<String>,
    protocol: &str,
    address: &str,
    port: u16,
    settings: Value,
    stream: Option<Value>,
    mut warnings: Vec<String>,
) -> Result<Server> {
    let mut ob = Map::new();
    ob.insert("protocol".into(), json!(protocol));
    ob.insert("settings".into(), settings);
    if let Some(stream) = stream {
        ob.insert("streamSettings".into(), stream);
    }
    let ob = Value::Object(ob);
    let (obs, more) = sanitize::sanitize_all(&[ob], 1)?;
    warnings.extend(more);
    Ok(Server {
        name: name.into(),
        protocol: protocol.to_string(),
        address: address.to_string(),
        port,
        link: None,
        outbound: obs[0].clone(),
        chain: Vec::new(),
        pool: None,
        warnings,
    })
}

fn or_default(s: String, def: &str) -> String {
    if s.is_empty() { def.to_string() } else { s }
}

fn is_true(s: &str) -> bool {
    matches!(s.to_ascii_lowercase().as_str(), "1" | "true" | "yes")
}

fn split_list(s: &str) -> Vec<String> {
    s.split(',')
        .map(str::trim)
        .filter(|p| !p.is_empty())
        .map(str::to_string)
        .collect()
}
