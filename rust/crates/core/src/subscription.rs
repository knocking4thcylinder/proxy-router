//! Downloading and decoding subscriptions.

use std::collections::BTreeMap;
use std::io::Read;
use std::time::Duration as StdDuration;

use anyhow::{Context, Result, bail};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

use crate::share::{self, Server};

pub const DEFAULT_USER_AGENT: &str = "Happ/3.24.1";
const MAX_BODY: usize = 32 << 20;
const MAX_NAME: usize = 128;
const MAX_TEXT: usize = 1024;
const MAX_ERROR: usize = 300;

#[derive(Debug, Clone, Default)]
pub struct Request {
    pub url: String,
    pub user_agent: String,
    pub headers: BTreeMap<String, String>,
    /// Sent as `x-hwid` with device headers, for panels with device limits.
    pub hwid: String,
    /// Accept a plain `http://` URL. Off by default: anyone on the path can
    /// change the server list.
    pub allow_http: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Info {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub upload: i64,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub download: i64,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub total: i64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub expire: Option<DateTime<Utc>>,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub update_interval_hours: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub support_url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub web_page_url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub announce: String,
}

fn is_zero(v: &i64) -> bool {
    *v == 0
}

#[derive(Debug, Default)]
pub struct FetchResult {
    pub info: Info,
    pub servers: Vec<Server>,
    pub errors: Vec<anyhow::Error>,
}

/// Downloads and decodes a subscription. Errors never contain the URL's
/// path or query, which usually hold the access token.
pub fn fetch(req: &Request) -> Result<FetchResult> {
    let u = url::Url::parse(&req.url).ok();
    let Some(u) = u.filter(|u| u.host_str().is_some()) else {
        bail!("subscription URL must be https: {}", redact(&req.url));
    };
    if u.scheme() != "http" && u.scheme() != "https" {
        bail!("subscription URL must be https: {}", redact(&req.url));
    }
    if u.scheme() == "http" && !req.allow_http {
        bail!("plain http subscription URLs let anyone on the network change the server list");
    }

    let client = reqwest::blocking::Client::builder()
        .timeout(StdDuration::from_secs(30))
        .redirect(reqwest::redirect::Policy::limited(5))
        .build()
        .context("http client")?;

    let ua = if req.user_agent.is_empty() {
        DEFAULT_USER_AGENT
    } else {
        &req.user_agent
    };
    let mut builder = client
        .get(u.as_str())
        .header(reqwest::header::USER_AGENT, ua)
        .header(reqwest::header::ACCEPT, "*/*");
    if !req.hwid.is_empty() {
        builder = builder
            .header("x-hwid", &req.hwid)
            .header("x-device-os", device_os())
            .header("x-device-model", "proxy-router");
    }
    for (k, v) in &req.headers {
        builder = builder.header(k, v);
    }
    let resp = builder
        .send()
        .map_err(|e| anyhow::anyhow!("subscription request failed: {}", redact(&e.to_string())))?;
    let status = resp.status();
    if !status.is_success() {
        bail!(
            "server returned {}",
            clean(
                &format!(
                    "{} {}",
                    status.as_u16(),
                    status.canonical_reason().unwrap_or("")
                ),
                80
            )
        );
    }
    let info = parse_info(resp.headers());
    let mut body = Vec::new();
    resp.take((MAX_BODY + 1) as u64)
        .read_to_end(&mut body)
        .map_err(|e| anyhow::anyhow!("read body: {}", redact(&e.to_string())))?;
    if body.len() > MAX_BODY {
        bail!("subscription is larger than {} MiB", MAX_BODY >> 20);
    }

    let mut res = decode(&body);
    res.info = info;
    if res.servers.is_empty() {
        let mut msg = "subscription contains no usable servers".to_string();
        if let Some(e) = res.errors.first() {
            msg.push_str(&format!(" (first error: {e})"));
        } else if !body.is_empty() {
            msg.push_str(&format!(
                " ({} bytes in no format it understands)",
                body.len()
            ));
        }
        bail!("{msg}");
    }
    Ok(res)
}

/// Turns a subscription body into servers. Accepts Xray JSON (object or
/// array), base64-encoded link lists and plain link lists.
pub fn decode(body: &[u8]) -> FetchResult {
    let text = String::from_utf8_lossy(body);
    let text = text.trim().trim_start_matches('\u{feff}').trim();
    let mut res = FetchResult::default();
    if text.starts_with('{') || text.starts_with('[') {
        let (servers, errors) = share::parse_xray_json(text.as_bytes());
        res.servers = servers;
        res.errors = errors;
    } else {
        let mut links = text.to_string();
        if !text.contains("://")
            && let Ok(dec) = share::decode_base64(text)
        {
            let dec = String::from_utf8_lossy(&dec).trim().to_string();
            if dec.starts_with('{') || dec.starts_with('[') {
                let (servers, errors) = share::parse_xray_json(dec.as_bytes());
                res.servers = servers;
                res.errors = errors;
                clean_servers(&mut res.servers);
                res.errors = res
                    .errors
                    .iter()
                    .map(|e| anyhow::anyhow!("{}", clean(&e.to_string(), MAX_ERROR)))
                    .collect();
                return res;
            }
            links = dec;
        }
        let (servers, errors) = share::parse_links(&links);
        res.servers = servers;
        res.errors = errors;
    }
    clean_servers(&mut res.servers);
    res.errors = res
        .errors
        .iter()
        .map(|e| anyhow::anyhow!("{}", clean(&e.to_string(), MAX_ERROR)))
        .collect();
    res
}

/// Strips control characters and escape sequences from provider-controlled
/// names and warnings.
pub fn clean_servers(servers: &mut [Server]) {
    for s in servers {
        s.name = clean(&s.name, MAX_NAME);
        if s.name.is_empty() {
            s.name = clean(&format!("{}:{}", s.address, s.port), MAX_NAME);
        }
        for w in &mut s.warnings {
            *w = clean(w, MAX_ERROR);
        }
    }
}

fn parse_info(headers: &reqwest::header::HeaderMap) -> Info {
    let get = |name: &str| -> String {
        headers
            .get(name)
            .and_then(|v| v.to_str().ok())
            .unwrap_or("")
            .to_string()
    };
    let mut info = Info::default();
    info.title = clean(&decode_maybe_base64(&get("profile-title")), MAX_NAME);
    if info.title.is_empty()
        && let Some((_, params)) = get("content-disposition").split_once("filename=")
    {
        info.title = clean(
            params.trim_matches(|c| c == '"' || c == '\'' || c == ' '),
            MAX_NAME,
        );
    }
    for part in get("subscription-userinfo").split(';') {
        let Some((k, v)) = part.trim().split_once('=') else {
            continue;
        };
        let n: i64 = v.trim().parse().unwrap_or(0);
        match k.trim() {
            "upload" => info.upload = n,
            "download" => info.download = n,
            "total" => info.total = n,
            "expire" if n > 0 => {
                info.expire = DateTime::from_timestamp(n, 0);
            }
            _ => {}
        }
    }
    info.update_interval_hours = get("profile-update-interval").trim().parse().unwrap_or(0);
    info.support_url = clean(&get("support-url"), MAX_TEXT);
    info.web_page_url = clean(&get("profile-web-page-url"), MAX_TEXT);
    info.announce = clean(&decode_maybe_base64(&get("announce")), MAX_TEXT);
    info
}

fn decode_maybe_base64(v: &str) -> String {
    let v = v.trim();
    if let Some(rest) = v.strip_prefix("base64:")
        && let Ok(dec) = share::decode_base64(rest)
    {
        return String::from_utf8_lossy(&dec).trim().to_string();
    }
    v.to_string()
}

fn device_os() -> &'static str {
    match std::env::consts::OS {
        "macos" => "macOS",
        "windows" => "Windows",
        "linux" => "Linux",
        other => other,
    }
}

/// Removes ANSI escape sequences and control characters, then caps length.
pub fn clean(s: &str, max: usize) -> String {
    let mut out = String::with_capacity(s.len());
    let mut chars = s.chars().peekable();
    while let Some(c) = chars.next() {
        if c == '\u{1b}' {
            // CSI / OSC: skip to the final byte.
            if chars.peek() == Some(&'[') {
                chars.next();
                for c in chars.by_ref() {
                    if ('@'..='~').contains(&c) {
                        break;
                    }
                }
            } else {
                let _ = chars.next();
            }
            continue;
        }
        if c.is_control() {
            continue;
        }
        out.push(c);
        if out.chars().count() >= max {
            break;
        }
    }
    out.trim().to_string()
}

fn redact(s: &str) -> String {
    // Keep the scheme and host, drop the path and query.
    match url::Url::parse(s) {
        Ok(u) if u.host_str().is_some() => format!("{}://{}/…", u.scheme(), u.host_str().unwrap()),
        _ => s
            .split_whitespace()
            .map(|w| {
                if w.contains("://") {
                    match url::Url::parse(w) {
                        Ok(u) if u.host_str().is_some() => {
                            format!("{}://{}/…", u.scheme(), u.host_str().unwrap())
                        }
                        _ => "<url>".into(),
                    }
                } else {
                    w.to_string()
                }
            })
            .collect::<Vec<_>>()
            .join(" "),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn decodes_plain_links() {
        let r = decode(b"vless://id@example.com:443?security=tls#A\n# comment\n\nnot-a-link\n");
        assert_eq!(r.servers.len(), 1);
        assert_eq!(r.errors.len(), 1);
        assert_eq!(r.servers[0].name, "A");
    }

    #[test]
    fn decodes_base64_link_list() {
        use base64::Engine;
        let body = base64::engine::general_purpose::STANDARD
            .encode("vless://id@example.com:443?security=tls#B");
        let r = decode(body.as_bytes());
        assert_eq!(r.servers.len(), 1);
        assert_eq!(r.servers[0].name, "B");
    }

    #[test]
    fn cleans_names() {
        assert_eq!(clean("\u{1b}[31mRed\u{1b}[0m\u{7}", 100), "Red");
        assert_eq!(clean("a\nb", 100), "ab");
        assert_eq!(clean(&"x".repeat(200), 10).chars().count(), 10);
    }

    #[test]
    fn redacts_tokens() {
        let r = redact("https://panel.example.com/api/sub/SECRET?token=1");
        assert_eq!(r, "https://panel.example.com/…");
    }
}
