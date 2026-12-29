//! Rebuilds provider-supplied outbounds from an allowlist.
//!
//! Subscriptions are provider-controlled and, in TUN mode, Xray runs as
//! root. Anything that reads local files, changes the host's network stack
//! or opens reverse tunnels is dropped. Null values are dropped too; Xray's
//! config builder crashes on some of them.

use std::time::Duration as StdDuration;

use anyhow::{Result, bail};
use serde_json::{Map, Value, json};

use super::{HELPER_PROTOCOLS, PROXY_PROTOCOLS};

#[derive(Default)]
struct Cleaner {
    dropped: Vec<String>,
    proto: String,
}

impl Cleaner {
    fn drop(&mut self, path: &str) {
        if !self.dropped.iter().any(|p| p == path) {
            self.dropped.push(path.to_string());
        }
    }
}

#[derive(Clone, Copy)]
enum Kind {
    Scalar,
    Scalars,
    StringMap,
    Data,
    Apply(fn(&Value, &str, &mut Cleaner) -> Option<Value>),
    List(fn(&Value, &str, &mut Cleaner) -> Option<Value>),
}

const SCALAR: Kind = Kind::Scalar;
const SCALARS: Kind = Kind::Scalars;
const STRING_MAP: Kind = Kind::StringMap;
const DATA: Kind = Kind::Data;

fn join(path: &str, key: &str) -> String {
    if path.is_empty() {
        key.to_string()
    } else {
        format!("{path}.{key}")
    }
}

fn apply(kind: Kind, v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    match kind {
        Kind::Scalar => scalar(v, path, c),
        Kind::Scalars => scalars(v, path, c),
        Kind::StringMap => string_map(v, path, c),
        Kind::Data => Some(data(v)),
        Kind::Apply(f) => f(v, path, c),
        Kind::List(f) => {
            let Some(items) = v.as_array() else {
                c.drop(path);
                return None;
            };
            let mut out = Vec::new();
            for item in items {
                if item.is_null() {
                    continue;
                }
                if let Some(nv) = f(item, &format!("{path}[]"), c) {
                    out.push(nv);
                }
            }
            Some(Value::Array(out))
        }
    }
}

fn object(v: &Value, path: &str, c: &mut Cleaner, rules: &[(&str, Kind)]) -> Option<Value> {
    let Some(m) = v.as_object() else {
        c.drop(path);
        return None;
    };
    let mut out = Map::new();
    for (k, val) in m {
        if val.is_null() {
            continue;
        }
        match rules.iter().find(|(name, _)| name == k) {
            Some((_, kind)) => {
                if let Some(nv) = apply(*kind, val, &join(path, k), c) {
                    out.insert(k.clone(), nv);
                }
            }
            None => c.drop(&join(path, k)),
        }
    }
    Some(Value::Object(out))
}

fn scalar(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    if v.is_string() || v.is_number() || v.is_boolean() {
        Some(v.clone())
    } else {
        c.drop(path);
        None
    }
}

fn scalars(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    if v.is_array() {
        return apply(Kind::List(scalar_cb), v, path, c);
    }
    scalar(v, path, c)
}

fn scalar_cb(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    scalar(v, path, c)
}

fn string_map(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    let Some(m) = v.as_object() else {
        c.drop(path);
        return None;
    };
    let mut out = Map::new();
    for (k, val) in m {
        if let Some(s) = val.as_str() {
            out.insert(k.clone(), Value::String(s.to_string()));
        } else if !val.is_null() {
            c.drop(&join(path, k));
        }
    }
    Some(Value::Object(out))
}

/// Plain data Xray parses without side effects: copied, minus nulls.
fn data(v: &Value) -> Value {
    match v {
        Value::Object(m) => Value::Object(
            m.iter()
                .filter(|(_, v)| !v.is_null())
                .map(|(k, v)| (k.clone(), data(v)))
                .collect(),
        ),
        Value::Array(items) => {
            Value::Array(items.iter().filter(|v| !v.is_null()).map(data).collect())
        }
        other => other.clone(),
    }
}

fn stream(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    stream_impl(v, path, c, false)
}

fn stream_download(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    stream_impl(v, path, c, true)
}

fn stream_impl(v: &Value, path: &str, c: &mut Cleaner, download: bool) -> Option<Value> {
    let mut rules: Vec<(&str, Kind)> = vec![
        ("network", SCALAR),
        ("security", SCALAR),
        ("tlsSettings", Kind::Apply(tls)),
        ("realitySettings", Kind::Apply(reality)),
        ("rawSettings", Kind::Apply(header_object)),
        ("tcpSettings", Kind::Apply(header_object)),
        ("wsSettings", Kind::Apply(ws)),
        ("httpupgradeSettings", Kind::Apply(ws)),
        ("grpcSettings", Kind::Apply(grpc)),
        ("kcpSettings", Kind::Apply(kcp)),
        (
            "xhttpSettings",
            Kind::Apply(if download { xhttp_download } else { xhttp }),
        ),
        (
            "splithttpSettings",
            Kind::Apply(if download { xhttp_download } else { xhttp }),
        ),
        ("hysteriaSettings", Kind::Apply(hysteria_settings)),
        ("finalmask", Kind::Apply(finalmask)),
        ("sockopt", Kind::Apply(sockopt)),
    ];
    if download {
        rules.push(("address", SCALAR));
        rules.push(("port", SCALAR));
    }
    object(v, path, c, &rules)
}

fn header_object(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(v, path, c, &[("header", DATA)])
}

fn ws(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    headers(v, path, c, &[("heartbeatPeriod", SCALAR)])
}

fn headers(v: &Value, path: &str, c: &mut Cleaner, extra: &[(&str, Kind)]) -> Option<Value> {
    let mut rules = vec![("host", SCALAR), ("path", SCALAR), ("headers", STRING_MAP)];
    rules.extend_from_slice(extra);
    object(v, path, c, &rules)
}

fn grpc(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("authority", SCALAR),
            ("serviceName", SCALAR),
            ("multiMode", SCALAR),
            ("idle_timeout", SCALAR),
            ("health_check_timeout", SCALAR),
            ("permit_without_stream", SCALAR),
            ("initial_windows_size", SCALAR),
            ("user_agent", SCALAR),
        ],
    )
}

fn kcp(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("mtu", SCALAR),
            ("tti", SCALAR),
            ("uplinkCapacity", SCALAR),
            ("downlinkCapacity", SCALAR),
            ("congestion", SCALAR),
            ("readBufferSize", SCALAR),
            ("writeBufferSize", SCALAR),
            ("seed", SCALAR),
            ("header", DATA),
        ],
    )
}

fn hysteria_settings(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("version", SCALAR),
            ("auth", SCALAR),
            ("udpIdleTimeout", SCALAR),
            ("congestion", SCALAR),
            ("up", SCALAR),
            ("down", SCALAR),
            ("udphop", DATA),
        ],
    )
}

fn tls(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("serverName", SCALARS),
            ("alpn", SCALARS),
            ("fingerprint", SCALAR),
            ("minVersion", SCALAR),
            ("maxVersion", SCALAR),
            ("cipherSuites", SCALAR),
            ("curvePreferences", SCALARS),
            ("enableSessionResumption", SCALAR),
            ("pinnedPeerCertSha256", SCALAR),
            ("verifyPeerCertByName", SCALARS),
            ("verifyPeerCertInNames", SCALARS),
            ("echConfigList", SCALAR),
            ("echForceQuery", SCALAR),
        ],
    )
}

fn reality(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("serverName", SCALARS),
            ("fingerprint", SCALAR),
            ("password", SCALAR),
            ("publicKey", SCALAR),
            ("shortId", SCALAR),
            ("spiderX", SCALAR),
            ("mldsa65Verify", SCALAR),
        ],
    )
}

fn sockopt(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("domainStrategy", SCALAR),
            ("dialerProxy", SCALAR),
            ("tcpFastOpen", SCALAR),
            ("tcpKeepAliveInterval", SCALAR),
            ("tcpKeepAliveIdle", SCALAR),
            ("tcpUserTimeout", SCALAR),
            ("tcpWindowClamp", SCALAR),
            ("tcpMaxSeg", SCALAR),
            ("tcpMptcp", SCALAR),
            ("v6only", SCALAR),
            ("penetrate", SCALAR),
            ("addressPortStrategy", SCALAR),
            ("happyEyeballs", Kind::Apply(happy_eyeballs)),
        ],
    )
}

fn happy_eyeballs(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("prioritizeIPv6", SCALAR),
            ("tryDelayMs", SCALAR),
            ("interleave", SCALAR),
            ("maxConcurrentTry", SCALAR),
        ],
    )
}

fn xhttp(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    xhttp_impl(v, path, c, false)
}

fn xhttp_download(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    xhttp_impl(v, path, c, true)
}

fn xhttp_impl(v: &Value, path: &str, c: &mut Cleaner, download: bool) -> Option<Value> {
    let Some(m) = v.as_object() else {
        c.drop(path);
        return None;
    };
    // Xray replaces the settings with "extra" (keeping host, path and
    // mode). Flatten it the same way, then clean the result.
    let mut merged: Map<String, Value> = Map::new();
    match m.get("extra") {
        Some(Value::Object(extra)) => {
            merged.extend(extra.clone());
            for k in ["host", "path", "mode"] {
                merged.remove(k);
                if let Some(val) = m.get(k) {
                    merged.insert(k.to_string(), val.clone());
                }
            }
        }
        Some(Value::Null) | None => {
            merged.extend(m.clone());
        }
        Some(_) => {
            c.drop(&join(path, "extra"));
            merged.extend(m.clone());
        }
    }
    if merged.get("extra").is_some() {
        c.drop(&join(path, "extra.extra"));
    }
    merged.remove("extra");

    let mut rules: Vec<(&str, Kind)> = vec![
        ("host", SCALAR),
        ("path", SCALAR),
        ("headers", STRING_MAP),
        ("mode", SCALAR),
        ("xPaddingObfsMode", SCALAR),
        ("xPaddingKey", SCALAR),
        ("xPaddingHeader", SCALAR),
        ("xPaddingPlacement", SCALAR),
        ("xPaddingMethod", SCALAR),
        ("uplinkHTTPMethod", SCALAR),
        ("sessionPlacement", SCALAR),
        ("sessionKey", SCALAR),
        ("seqPlacement", SCALAR),
        ("seqKey", SCALAR),
        ("uplinkDataPlacement", SCALAR),
        ("uplinkDataKey", SCALAR),
        ("noGRPCHeader", SCALAR),
        ("noSSEHeader", SCALAR),
        ("scMaxBufferedPosts", SCALAR),
        ("xPaddingBytes", DATA),
        ("uplinkChunkSize", DATA),
        ("scMaxEachPostBytes", DATA),
        ("scMinPostsIntervalMs", DATA),
        ("scStreamUpServerSecs", DATA),
        ("xmux", Kind::Apply(xmux)),
    ];
    if !download {
        rules.push(("downloadSettings", Kind::Apply(stream_download)));
    }
    object(&Value::Object(merged), path, c, &rules)
}

fn xmux(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("maxConcurrency", SCALAR),
            ("maxConnections", SCALAR),
            ("cMaxReuseTimes", SCALAR),
            ("hMaxRequestTimes", SCALAR),
            ("hMaxReusableSecs", SCALAR),
            ("hKeepAlivePeriod", SCALAR),
        ],
    )
}

fn finalmask(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("tcp", Kind::List(mask_tcp)),
            ("udp", Kind::List(mask_udp)),
            ("quicParams", Kind::Apply(quic_params)),
        ],
    )
}

fn mask(v: &Value, path: &str, c: &mut Cleaner, types: &[&str]) -> Option<Value> {
    let Some(m) = v.as_object() else {
        c.drop(path);
        return None;
    };
    let t = m.get("type").and_then(Value::as_str).unwrap_or("");
    if !types.contains(&t) {
        c.drop(&format!("{path}({t})"));
        return None;
    }
    object(v, path, c, &[("type", SCALAR), ("settings", DATA)])
}

fn mask_tcp(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    mask(v, path, c, &["header-custom", "fragment", "sudoku"])
}

fn mask_udp(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    mask(
        v,
        path,
        c,
        &[
            "header-custom",
            "header-dns",
            "header-dtls",
            "header-srtp",
            "header-utp",
            "header-wechat",
            "header-wireguard",
            "mkcp-original",
            "mkcp-aes128gcm",
            "noise",
            "salamander",
            "sudoku",
            "xdns",
        ],
    )
}

fn quic_params(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("congestion", SCALAR),
            ("initStreamReceiveWindow", SCALAR),
            ("maxStreamReceiveWindow", SCALAR),
            ("initConnectionReceiveWindow", SCALAR),
            ("maxConnectionReceiveWindow", SCALAR),
            ("maxIdleTimeout", SCALAR),
            ("keepAlivePeriod", SCALAR),
            ("disablePathMTUDiscovery", SCALAR),
            ("maxIncomingStreams", SCALAR),
            ("brutalUp", DATA),
            ("brutalDown", DATA),
            ("udpHop", DATA),
        ],
    )
}

fn settings(proto: &str, v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    match proto {
        "vless" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("id", SCALAR),
                ("flow", SCALAR),
                ("encryption", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("vnext", Kind::List(vless_vnext)),
            ],
        ),
        "vmess" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("id", SCALAR),
                ("security", SCALAR),
                ("experiments", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("vnext", Kind::List(vmess_vnext)),
            ],
        ),
        "trojan" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("password", SCALAR),
                ("flow", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("servers", Kind::List(trojan_server)),
            ],
        ),
        "shadowsocks" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("method", SCALAR),
                ("password", SCALAR),
                ("uot", SCALAR),
                ("uotVersion", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("servers", Kind::List(ss_server)),
            ],
        ),
        "socks" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("user", SCALAR),
                ("pass", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("servers", Kind::List(socks_server)),
            ],
        ),
        "http" => object(
            v,
            path,
            c,
            &[
                ("address", SCALARS),
                ("port", SCALARS),
                ("user", SCALAR),
                ("pass", SCALAR),
                ("level", SCALARS),
                ("email", SCALARS),
                ("headers", STRING_MAP),
                ("servers", Kind::List(socks_server)),
            ],
        ),
        "hysteria" => object(
            v,
            path,
            c,
            &[("version", SCALAR), ("address", SCALARS), ("port", SCALARS)],
        ),
        "wireguard" => object(
            v,
            path,
            c,
            &[
                ("secretKey", SCALAR),
                ("address", SCALARS),
                ("mtu", SCALAR),
                ("workers", SCALAR),
                ("reserved", SCALARS),
                ("domainStrategy", SCALAR),
                ("noKernelTun", SCALAR),
                ("peers", Kind::List(wg_peer)),
            ],
        ),
        "freedom" => object(
            v,
            path,
            c,
            &[
                ("domainStrategy", SCALAR),
                ("targetStrategy", SCALAR),
                ("fragment", DATA),
                ("noise", DATA),
                ("noises", Kind::List(data_cb)),
            ],
        ),
        _ => None,
    }
}

fn data_cb(v: &Value, _: &str, _: &mut Cleaner) -> Option<Value> {
    Some(data(v))
}

fn vless_vnext(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("address", SCALARS),
            ("port", SCALARS),
            ("users", Kind::List(vless_user)),
        ],
    )
}

fn vless_user(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("id", SCALAR),
            ("flow", SCALAR),
            ("encryption", SCALAR),
            ("level", SCALARS),
            ("email", SCALARS),
        ],
    )
}

fn vmess_vnext(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("address", SCALARS),
            ("port", SCALARS),
            ("users", Kind::List(vmess_user)),
        ],
    )
}

fn vmess_user(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("id", SCALAR),
            ("security", SCALAR),
            ("experiments", SCALAR),
            ("alterId", SCALAR),
            ("level", SCALARS),
            ("email", SCALARS),
        ],
    )
}

fn trojan_server(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("address", SCALARS),
            ("port", SCALARS),
            ("password", SCALAR),
            ("flow", SCALAR),
            ("level", SCALARS),
            ("email", SCALARS),
        ],
    )
}

fn ss_server(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("address", SCALARS),
            ("port", SCALARS),
            ("method", SCALAR),
            ("password", SCALAR),
            ("uot", SCALAR),
            ("uotVersion", SCALAR),
            ("level", SCALARS),
            ("email", SCALARS),
        ],
    )
}

fn socks_server(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("address", SCALARS),
            ("port", SCALARS),
            ("users", Kind::List(auth_user)),
        ],
    )
}

fn auth_user(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("user", SCALAR),
            ("pass", SCALAR),
            ("level", SCALARS),
            ("email", SCALARS),
        ],
    )
}

fn wg_peer(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("publicKey", SCALAR),
            ("preSharedKey", SCALAR),
            ("endpoint", SCALAR),
            ("keepAlive", SCALAR),
            ("allowedIPs", SCALARS),
        ],
    )
}

fn proxy_settings(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(v, path, c, &[("tag", SCALAR), ("transportLayer", SCALAR)])
}

fn mux_settings(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    object(
        v,
        path,
        c,
        &[
            ("enabled", SCALAR),
            ("concurrency", SCALAR),
            ("xudpConcurrency", SCALAR),
            ("xudpProxyUDP443", SCALAR),
        ],
    )
}

fn sanitize_outbound(ob: &Map<String, Value>, helper: bool) -> Result<(Value, Vec<String>)> {
    let proto = ob.get("protocol").and_then(Value::as_str).unwrap_or("");
    if !PROXY_PROTOCOLS.contains(&proto) {
        if proto == "freedom" && helper {
            // Allowed only as a chain helper, for fragmentation.
        } else if proto.is_empty() {
            bail!("outbound has no protocol");
        } else if HELPER_PROTOCOLS.contains(&proto) {
            bail!("{proto} outbound doesn't go through a server");
        } else {
            bail!("unsupported protocol {proto:?}");
        }
    }
    let mut c = Cleaner {
        dropped: Vec::new(),
        proto: proto.to_string(),
    };
    let rules: Vec<(&str, Kind)> = vec![
        ("tag", SCALAR),
        ("protocol", SCALAR),
        ("streamSettings", Kind::Apply(stream)),
        ("proxySettings", Kind::Apply(proxy_settings)),
        ("mux", Kind::Apply(mux_settings)),
        ("targetStrategy", SCALAR),
        ("settings", Kind::Apply(settings_for)),
    ];
    let mut out = object(&Value::Object(ob.clone()), "", &mut c, &rules)
        .unwrap_or_else(|| Value::Object(Map::new()));
    if proto == "wireguard" {
        // Kernel WireGuard needs root and changes sysctls; userspace works
        // anywhere.
        if let Some(settings) = out.get_mut("settings") {
            if let Some(m) = settings.as_object_mut() {
                m.insert("noKernelTun".into(), json!(true));
            }
        }
    }
    Ok((out, c.dropped))
}

fn settings_for(v: &Value, path: &str, c: &mut Cleaner) -> Option<Value> {
    let proto = c.proto.clone();
    settings(&proto, v, path, c)
}

/// Cleans a server's outbounds (helpers after the first `primaries`) and
/// summarises what was dropped in one warning.
pub(crate) fn sanitize_all(obs: &[Value], primaries: usize) -> Result<(Vec<Value>, Vec<String>)> {
    let mut out = Vec::new();
    let mut dropped = Vec::new();
    for (i, raw) in obs.iter().enumerate() {
        let Some(ob) = raw.as_object() else {
            bail!("outbound is not an object");
        };
        let (clean, d) = sanitize_outbound(ob, i >= primaries).map_err(|e| {
            match ob.get("tag").and_then(Value::as_str) {
                Some(t) if !t.is_empty() => anyhow::anyhow!("outbound {t:?}: {e}"),
                _ => e,
            }
        })?;
        out.push(clean);
        for p in d {
            if p == "streamSettings.tlsSettings.allowInsecure" {
                continue;
            }
            if !dropped.contains(&p) {
                dropped.push(p);
            }
        }
    }
    let mut warnings = Vec::new();
    for raw in obs {
        if raw
            .get("streamSettings")
            .and_then(|s| s.get("tlsSettings"))
            .and_then(|t| t.get("allowInsecure"))
            .and_then(Value::as_bool)
            == Some(true)
        {
            warnings.push(
                "allowInsecure is no longer supported by Xray; certificate will be verified".into(),
            );
            break;
        }
    }
    if !dropped.is_empty() {
        const SHOW: usize = 6;
        let mut msg = dropped
            .iter()
            .take(SHOW)
            .cloned()
            .collect::<Vec<_>>()
            .join(", ");
        if dropped.len() > SHOW {
            msg.push_str(&format!(" and {} more", dropped.len() - SHOW));
        }
        warnings.push(format!("ignored unsupported or unsafe options: {msg}"));
    }
    Ok((out, warnings))
}

/// Health check bounds. Xray probes every member `sampling` times per
/// interval, so these cap how hard a provider can make it work.
pub const DEFAULT_PROBE_URL: &str = "https://www.gstatic.com/generate_204";

pub fn sanitize_probe(pc: &Map<String, Value>) -> Value {
    let mut out = Map::new();
    let destination = pc
        .get("destination")
        .and_then(Value::as_str)
        .and_then(|d| url::Url::parse(d.trim()).ok())
        .filter(|u| u.scheme() == "https" && u.host_str().is_some())
        .map(|u| u.to_string())
        .unwrap_or_else(|| DEFAULT_PROBE_URL.to_string());
    out.insert("destination".into(), json!(destination));

    let duration = |key: &str, def: StdDuration, lo: StdDuration, hi: StdDuration| -> String {
        let d = pc
            .get(key)
            .and_then(Value::as_str)
            .and_then(|s| humantime::parse_duration(s).ok())
            .unwrap_or(def)
            .clamp(lo, hi);
        humantime::format_duration(d).to_string()
    };
    out.insert(
        "interval".into(),
        json!(duration(
            "interval",
            StdDuration::from_secs(60),
            StdDuration::from_secs(10),
            StdDuration::from_secs(3600)
        )),
    );
    out.insert(
        "timeout".into(),
        json!(duration(
            "timeout",
            StdDuration::from_secs(5),
            StdDuration::from_secs(1),
            StdDuration::from_secs(30)
        )),
    );
    let samples = pc
        .get("sampling")
        .and_then(|v| v.as_i64())
        .unwrap_or(2)
        .clamp(1, 10);
    out.insert("sampling".into(), json!(samples));
    if let Some(m) = pc.get("httpMethod").and_then(Value::as_str)
        && (m == "GET" || m == "HEAD")
    {
        out.insert("httpMethod".into(), json!(m));
    }
    Value::Object(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drops_dangerous_socket_options() {
        let ob = json!({
            "tag": "x",
            "protocol": "vless",
            "settings": {"address": "a", "port": 1, "id": "i"},
            "streamSettings": {
                "network": "raw",
                "sockopt": {"mark": 255, "interface": "eth0", "dialerProxy": "helper"},
                "tlsSettings": {"serverName": "s", "allowInsecure": true, "certificateFile": "/etc/passwd"}
            },
            "ungated": {"x": 1}
        });
        let (obs, warnings) = sanitize_all(&[ob], 1).unwrap();
        let s = &obs[0]["streamSettings"]["sockopt"];
        assert!(s.get("mark").is_none());
        assert!(s.get("interface").is_none());
        assert_eq!(s["dialerProxy"], "helper");
        assert!(
            obs[0]["streamSettings"]["tlsSettings"]
                .get("allowInsecure")
                .is_none()
        );
        assert!(obs[0].get("ungated").is_none());
        assert!(warnings.iter().any(|w| w.contains("ignored unsupported")));
    }

    #[test]
    fn rejects_direct_proxy_outbound() {
        let ob = json!({"protocol": "freedom", "settings": {}});
        assert!(sanitize_all(&[ob], 1).is_err());
    }

    #[test]
    fn keeps_freedom_as_helper() {
        let obs = vec![
            json!({"protocol": "vless", "settings": {"address": "a", "port": 1, "id": "i"}}),
            json!({"tag": "frag", "protocol": "freedom", "settings": {"fragment": {"x": 1}}}),
        ];
        let (out, _) = sanitize_all(&obs, 1).unwrap();
        assert_eq!(out.len(), 2);
        assert_eq!(out[1]["protocol"], "freedom");
    }

    #[test]
    fn wireguard_never_uses_the_kernel() {
        let ob = json!({"protocol": "wireguard", "settings": {
            "secretKey": "k", "peerPublicKey": "p", "kernelMode": true,
            "peers": [{"publicKey": "p", "endpoint": "h:1"}]
        }});
        let (obs, _) = sanitize_all(&[ob], 1).unwrap();
        assert_eq!(obs[0]["settings"]["noKernelTun"], true);
        assert!(obs[0]["settings"].get("kernelMode").is_none());
    }

    #[test]
    fn clamps_provider_health_checks() {
        let pc = json!({
            "destination": "http://evil.example/",
            "interval": "1s",
            "timeout": "10m",
            "sampling": 1000
        });
        let out = sanitize_probe(pc.as_object().unwrap());
        assert_eq!(out["destination"], DEFAULT_PROBE_URL);
        assert_eq!(out["sampling"], 10);
        assert_eq!(out["interval"], "10s");
    }
}
