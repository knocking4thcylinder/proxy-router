//! Where proxy-router keeps its files, and safe atomic writes for them.

use std::fs;
use std::io::{ErrorKind, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};

use anyhow::{Context, Result, bail};

/// `$PROXY_ROUTER_HOME`, else `$XDG_CONFIG_HOME/proxy-router`, else
/// `~/.config/proxy-router`. Root works on the invoking user's directory
/// (the TUN service never writes there).
pub fn dir() -> Result<PathBuf> {
    if unsafe { libc::geteuid() } == 0 {
        let home = std::env::var_os("HOME")
            .map(PathBuf::from)
            .context("cannot find the home directory")?;
        return Ok(home.join(".config/proxy-router"));
    }
    if let Some(d) = std::env::var_os("PROXY_ROUTER_HOME") {
        return Ok(PathBuf::from(d));
    }
    if let Some(x) = std::env::var_os("XDG_CONFIG_HOME") {
        return Ok(PathBuf::from(x).join("proxy-router"));
    }
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .context("cannot find the home directory")?;
    Ok(home.join(".config/proxy-router"))
}

/// `dir`, overridden by `--dir`, and created with private permissions.
pub fn resolve_dir(explicit: Option<&Path>) -> Result<PathBuf> {
    let dir = match explicit {
        Some(p) => {
            if p.is_absolute() {
                p.to_path_buf()
            } else {
                std::env::current_dir()?.join(p)
            }
        }
        None => dir()?,
    };
    ensure_dir(&dir)?;
    Ok(dir)
}

pub fn ensure_dir(dir: &Path) -> Result<()> {
    if !dir.exists() {
        fs::create_dir_all(dir).with_context(|| format!("create {}", dir.display()))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(dir, fs::Permissions::from_mode(0o700));
        }
    }
    Ok(())
}

/// Reads a file inside `dir`, returning `None` when it does not exist.
pub fn read_optional(dir: &Path, name: &str, max: u64) -> Result<Option<Vec<u8>>> {
    let path = dir.join(name);
    let meta = match fs::metadata(&path) {
        Ok(m) => m,
        Err(e) if e.kind() == ErrorKind::NotFound => return Ok(None),
        Err(e) => return Err(e).with_context(|| format!("stat {}", path.display())),
    };
    if !meta.is_file() {
        bail!("{} isn't a regular file", path.display());
    }
    if meta.len() > max {
        bail!("{} is larger than {} MB", path.display(), max >> 20);
    }
    let data = fs::read(&path).with_context(|| format!("read {}", path.display()))?;
    Ok(Some(data))
}

/// Writes through a temporary file in the same directory, then renames.
/// The mode is always private: the files can contain credentials.
pub fn write_atomic(path: &Path, data: &[u8], mode: u32) -> Result<()> {
    let dir = path.parent().unwrap_or_else(|| Path::new("."));
    fs::create_dir_all(dir).with_context(|| format!("create {}", dir.display()))?;
    let mut suffix = [0u8; 6];
    use rand::RngCore;
    rand::thread_rng().fill_bytes(&mut suffix);
    let tmp = dir.join(format!(
        ".{}.{}",
        path.file_name().and_then(|n| n.to_str()).unwrap_or("tmp"),
        hex::encode(suffix)
    ));
    let result = (|| -> Result<()> {
        let mut f = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(mode)
            .open(&tmp)
            .with_context(|| format!("create {}", tmp.display()))?;
        f.write_all(data)?;
        f.sync_all()?;
        drop(f);
        fs::rename(&tmp, path).with_context(|| format!("rename to {}", path.display()))?;
        Ok(())
    })();
    if result.is_err() {
        let _ = fs::remove_file(&tmp);
    }
    result
}

pub fn ensure_file(dir: &Path, name: &str, contents: &str) -> Result<()> {
    let path = dir.join(name);
    if !path.exists() {
        write_atomic(&path, contents.as_bytes(), 0o600)?;
    }
    Ok(())
}

pub fn config_template() -> &'static str {
    r#"# proxy-router configuration.
#
# Durations use Go syntax: 30s, 10m, 12h.

listen:
  socks: 127.0.0.1:10808
  http: 127.0.0.1:10809
  # Set a login before listening beyond loopback, or allow_open: true.
  user: ""
  password: ""
  allow_open: false

rules: routing.yaml
log_level: warning
access_log: false
update_interval: 12h
bind_interface: auto
user_agent: Happ/3.24.1

geo:
  geoip: https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat
  geosite: https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat

ping:
  url: https://www.gstatic.com/generate_204
  timeout: 5s
  per_endpoint: 2
  download_url: https://speed.cloudflare.com/__down?bytes=262144

auto_switch:
  enabled: true
  stall: 10s
  failures: 2
  timeout: 15s
  interval: 1m

system_route:
  - 100.64.0.0/10
  - fd7a:115c:a1e0::/48
  - domain:ts.net

resolve_locally: true
system_dns_fallback: true
preferred_ip: ipv4

fragment:
  enabled: false
  packets: tlshello
  length: 50-100
  delay: 10-20
  max_split: 3-6

noises:
  enabled: false
  items: []

mux:
  enabled: false
  concurrency: 8
  xudp_concurrency: 16
  xudp_proxy_udp443: reject

tun:
  enabled: false
  mtu: 1500
  ipv6: false
  kill_switch: true
"#
}

pub fn routing_template() -> &'static str {
    r#"# Routing rules. The first matching rule wins.
default: proxy                  # proxy | direct | block
domain_strategy: IPIfNonMatch   # AsIs | IPIfNonMatch | IPOnDemand

rules:
  - name: local network
    outbound: direct
    ip: [geoip:private]

  - name: ads
    outbound: block
    domain: geosite:category-ads-all

  - name: russian sites direct
    outbound: direct
    domain: [geosite:category-ru, domain:ru, domain:xn--p1ai]
    ip: [geoip:ru, geoip:private]

  - name: torrents direct
    outbound: direct
    protocol: bittorrent

# Optional: pools balance traffic across several servers.
# pools:
#   youtube:
#     servers: "*"
#     strategy: leastPing
# pool_probe:
#   url: https://www.youtube.com/
#   interval: 30s
"#
}

/// Creates `config.yaml` and `routing.yaml` if missing. Returns the paths
/// created, for the CLI to report.
pub fn init_files(dir: &Path, force: bool) -> Result<Vec<PathBuf>> {
    ensure_dir(dir)?;
    let mut created = Vec::new();
    for (name, body) in [
        ("config.yaml", config_template()),
        ("routing.yaml", routing_template()),
    ] {
        let path = dir.join(name);
        if force || !path.exists() {
            write_atomic(&path, body.as_bytes(), 0o600)?;
            created.push(path);
        }
    }
    Ok(created)
}

pub fn assets_dir(dir: &Path) -> PathBuf {
    dir.join("assets")
}

pub fn log_path(dir: &Path) -> PathBuf {
    dir.join("proxy-router.log")
}

pub fn status_path(dir: &Path) -> PathBuf {
    dir.join("status.json")
}

pub fn pid_path(dir: &Path) -> PathBuf {
    dir.join("proxy-router.pid")
}

pub fn generated_config_path(dir: &Path) -> PathBuf {
    dir.join("xray.generated.json")
}
