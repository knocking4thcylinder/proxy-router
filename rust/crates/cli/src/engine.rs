//! The Xray sidecar: locating the binary, running it, and stopping it.
//!
//! The Go program embeds Xray-core as a library. A Rust process cannot link
//! Go, so the port runs the same Xray JSON config through the official
//! `xray` binary instead. Protocol and routing behavior stay identical; the
//! deployment trade-off is documented in `rust/PORTING.md`.

use std::fs::OpenOptions;
use std::io::{Cursor, Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::os::unix::fs::OpenOptionsExt;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use anyhow::{Context, Result, bail};
use proxy_router_core::Config;
use proxy_router_core::paths;
use proxy_router_core::status::{RunStatus, alive};
use proxy_router_core::xray;
use serde_json::Value;
use sha2::{Digest, Sha256};

#[derive(Debug, Clone, Default)]
#[allow(dead_code)]
pub struct RunOptions {
    pub rules: Option<PathBuf>,
    pub server: Option<String>,
    pub tun: bool,
    pub verbose: u8,
    pub service: bool,
}

pub struct Loaded {
    pub dir: PathBuf,
    pub cfg: Config,
    pub rules: proxy_router_core::Rules,
    pub state: proxy_router_core::State,
}

/// Loads config, rules and state, creating the default files if missing.
pub fn load(dir: Option<&Path>, rules_override: Option<&Path>) -> Result<Loaded> {
    let dir = paths::resolve_dir(dir)?;
    paths::init_files(&dir, false)?;
    let mut cfg = Config::load(&dir)?;
    for w in &cfg.warnings {
        eprintln!("note: {w}");
    }
    if let Some(r) = rules_override {
        cfg.rules = r.to_string_lossy().to_string();
    }
    let rules = if cfg.rules_path().exists() {
        proxy_router_core::Rules::load(&cfg.rules_path())?
    } else {
        proxy_router_core::Rules::default()
    };
    let state = proxy_router_core::State::load(&dir)?;
    Ok(Loaded {
        dir,
        cfg,
        rules,
        state,
    })
}

/// The Xray release used when none is installed and no version is given.
pub const DEFAULT_XRAY_VERSION: &str = "v26.10.31";

/// Downloads Xray-core for this platform, verifies the release's
/// SHA2-256, and installs it under `<config>/bin/xray`.
pub fn install_xray(dir: &Path, version: Option<&str>, force: bool) -> Result<PathBuf> {
    let version = version
        .map(str::to_string)
        .or_else(|| std::env::var("PROXY_ROUTER_XRAY_VERSION").ok())
        .filter(|v| !v.is_empty())
        .unwrap_or_else(|| DEFAULT_XRAY_VERSION.to_string());
    let target = dir.join("bin").join("xray");
    if target.is_file() && !force {
        return Ok(target);
    }
    let (os, arch) = asset_platform()?;
    let asset = format!("Xray-{os}-{arch}.zip");
    let url = format!("https://github.com/XTLS/Xray-core/releases/download/{version}/{asset}");
    eprintln!("downloading Xray {version} ({os}-{arch})…");
    let client = reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(180))
        .build()
        .context("http client")?;
    let zip_bytes = client
        .get(&url)
        .send()
        .with_context(|| format!("download {url}"))?
        .error_for_status()
        .with_context(|| format!("download {url}"))?
        .bytes()
        .context("read Xray download")?;
    let dgst = client
        .get(format!("{url}.dgst"))
        .send()
        .and_then(|r| r.error_for_status())
        .context("download Xray checksum")?
        .text()
        .context("read Xray checksum")?;
    let expected = parse_sha256(&dgst)?;
    let actual = hex::encode(Sha256::digest(&zip_bytes));
    if actual != expected {
        bail!("Xray download checksum mismatch (expected {expected}, got {actual})");
    }

    let mut archive =
        zip::ZipArchive::new(Cursor::new(zip_bytes.as_ref())).context("open Xray archive")?;
    let mut binary = Vec::new();
    for i in 0..archive.len() {
        let mut entry = archive.by_index(i)?;
        let name = entry.name().to_string();
        if name.ends_with("/xray")
            || name.ends_with("/xray.exe")
            || name == "xray"
            || name == "xray.exe"
        {
            entry.read_to_end(&mut binary)?;
            break;
        }
    }
    if binary.is_empty() {
        bail!("the Xray archive has no xray binary");
    }
    paths::write_atomic(&target, &binary, 0o700)?;
    eprintln!("installed {}", target.display());
    Ok(target)
}

/// Finds an installed Xray or downloads the pinned release.
pub fn ensure_xray(dir: &Path) -> Result<PathBuf> {
    if let Ok(path) = find_xray(dir) {
        return Ok(path);
    }
    if std::env::var_os("PROXY_ROUTER_NO_DOWNLOAD").is_some() {
        bail!(
            "xray binary not found and PROXY_ROUTER_NO_DOWNLOAD is set; run \
             `proxy-router xray install` or set PROXY_ROUTER_XRAY"
        );
    }
    install_xray(dir, None, false)
}

/// Downloads `geoip.dat` / `geosite.dat` when a rule needs them and they
/// are missing, like the Go engine did before starting Xray.
pub fn ensure_geo(loaded: &Loaded) -> Result<()> {
    let (geoip, geosite) = loaded.rules.needs_geo();
    let assets = loaded.cfg.asset_dir();
    std::fs::create_dir_all(&assets).with_context(|| format!("create {}", assets.display()))?;
    if geoip && !assets.join("geoip.dat").is_file() {
        download_asset(
            &loaded.cfg.geo.geoip,
            &assets.join("geoip.dat"),
            "geoip.dat",
        )?;
    }
    if geosite && !assets.join("geosite.dat").is_file() {
        download_asset(
            &loaded.cfg.geo.geosite,
            &assets.join("geosite.dat"),
            "geosite.dat",
        )?;
    }
    Ok(())
}

fn download_asset(url: &str, path: &Path, name: &str) -> Result<()> {
    if url.is_empty() {
        bail!("{name} is missing and config.yaml has no download URL for it");
    }
    if !url.starts_with("http://") && !url.starts_with("https://") {
        bail!("{name}: the download URL must be http(s)");
    }
    eprintln!("downloading {name}…");
    let client = reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(180))
        .build()
        .context("http client")?;
    let bytes = client
        .get(url)
        .send()
        .with_context(|| format!("download {name}"))?
        .error_for_status()
        .with_context(|| format!("download {name}"))?
        .bytes()
        .with_context(|| format!("read {name}"))?;
    if bytes.len() > 128 << 20 {
        bail!("{name} is larger than 128 MB");
    }
    paths::write_atomic(path, &bytes, 0o600)?;
    eprintln!("installed {} ({} bytes)", path.display(), bytes.len());
    Ok(())
}

fn parse_sha256(dgst: &str) -> Result<String> {
    for line in dgst.lines() {
        if let Some(v) = line.trim().strip_prefix("SHA2-256=") {
            let v = v.trim().to_ascii_lowercase();
            if v.len() == 64 && v.chars().all(|c| c.is_ascii_hexdigit()) {
                return Ok(v);
            }
        }
    }
    bail!("Xray checksum file has no SHA2-256")
}

fn asset_platform() -> Result<(&'static str, &'static str)> {
    match (std::env::consts::OS, std::env::consts::ARCH) {
        ("linux", "x86_64") => Ok(("linux", "64")),
        ("linux", "aarch64") => Ok(("linux", "arm64-v8a")),
        ("macos", "x86_64") => Ok(("macos", "64")),
        ("macos", "aarch64") => Ok(("macos", "arm64-v8")),
        ("windows", "x86_64") => Ok(("windows", "64")),
        ("windows", "aarch64") => Ok(("windows", "arm64-v8a")),
        (os, arch) => bail!("no Xray release for {os}/{arch}"),
    }
}

/// Finds the Xray binary: `$PROXY_ROUTER_XRAY`, next to this executable,
/// the config directory, then `PATH`.
pub fn find_xray(dir: &Path) -> Result<PathBuf> {
    if let Some(p) = std::env::var_os("PROXY_ROUTER_XRAY") {
        let p = PathBuf::from(p);
        if p.is_file() {
            return Ok(p);
        }
    }
    let mut candidates = Vec::new();
    if let Ok(exe) = std::env::current_exe()
        && let Some(parent) = exe.parent()
    {
        candidates.push(parent.join("xray"));
    }
    candidates.push(dir.join("bin").join("xray"));
    candidates.push(dir.join("xray"));
    if let Some(path) = std::env::var_os("PATH") {
        for p in std::env::split_paths(&path) {
            candidates.push(p.join("xray"));
        }
    }
    for c in candidates {
        if c.is_file() {
            return Ok(c);
        }
    }
    bail!(
        "xray binary not found. Run `proxy-router xray install` to download a verified release, \
         put `xray` on PATH, or set PROXY_ROUTER_XRAY."
    )
}

pub fn build_config(loaded: &Loaded, opts: &RunOptions) -> Result<(Value, Vec<String>)> {
    let server = match &opts.server {
        Some(q) => Some(
            loaded
                .state
                .find(q)
                .with_context(|| format!("--server {q:?}"))?
                .server,
        ),
        None => None,
    };
    let interface = match loaded.cfg.bind_interface.as_str() {
        "" | "auto" | "none" => String::new(),
        name => name.to_string(),
    };
    let plan = xray::Plan {
        config: &loaded.cfg,
        rules: &loaded.rules,
        state: &loaded.state,
        server: server.as_ref(),
        interface,
        tun_listen: None,
        tun_account: None,
    };
    xray::build(plan)
}

/// Writes the generated config next to state.json, private.
pub fn write_config(dir: &Path, cfg: &Value) -> Result<PathBuf> {
    let path = paths::generated_config_path(dir);
    let mut data = serde_json::to_vec_pretty(cfg)?;
    data.push(b'\n');
    paths::write_atomic(&path, &data, 0o600)?;
    Ok(path)
}

fn append_log(dir: &Path) -> Result<std::fs::File> {
    OpenOptions::new()
        .create(true)
        .append(true)
        .mode(0o600)
        .open(paths::log_path(dir))
        .with_context(|| format!("open {}", paths::log_path(dir).display()))
}

/// Runs Xray attached to the terminal until SIGINT/SIGTERM or Xray exits.
pub fn run_foreground(
    dir: Option<&Path>,
    opts: RunOptions,
    mut on_ready: impl FnMut(&RunStatus),
) -> Result<()> {
    let loaded = load(dir, opts.rules.as_deref())?;
    let (cfg, notes) = build_config(&loaded, &opts)?;
    for n in &notes {
        eprintln!("note: {n}");
    }
    let cfg_path = write_config(&loaded.dir, &cfg)?;
    ensure_geo(&loaded)?;
    let xray_bin = ensure_xray(&loaded.dir)?;

    let mut log = append_log(&loaded.dir)?;
    writeln!(
        log,
        "\n--- {} starting {} ({}) ---",
        chrono::Local::now().format("%Y-%m-%d %H:%M:%S"),
        xray_bin.display(),
        cfg_path.display()
    )?;

    let stop = Arc::new(AtomicBool::new(false));
    for sig in [signal_hook::consts::SIGINT, signal_hook::consts::SIGTERM] {
        let _ = signal_hook::flag::register(sig, stop.clone());
    }

    let mut child = Command::new(&xray_bin)
        .arg("run")
        .arg("-c")
        .arg(&cfg_path)
        .env("XRAY_LOCATION_ASSET", loaded.cfg.asset_dir())
        .stdin(Stdio::null())
        .stdout(log.try_clone()?)
        .stderr(log.try_clone()?)
        .spawn()
        .with_context(|| format!("start {}", xray_bin.display()))?;

    // Xray reads its config, loads geo files and binds before it is
    // usable. Wait for its listeners so `start` means "ready", not
    // "process spawned".
    let deadline = Instant::now() + Duration::from_secs(15);
    loop {
        if let Some(exit) = child.try_wait()? {
            let tail = tail_log(&loaded.dir, 12);
            RunStatus::remove(&loaded.dir);
            bail!("xray failed to start ({exit})\n{tail}");
        }
        if listeners_ready(&loaded.cfg) {
            break;
        }
        if Instant::now() > deadline {
            let _ = unsafe { libc::kill(child.id() as i32, libc::SIGTERM) };
            let _ = child.wait();
            let tail = tail_log(&loaded.dir, 12);
            RunStatus::remove(&loaded.dir);
            bail!("xray did not start listening within 15s\n{tail}");
        }
        std::thread::sleep(Duration::from_millis(100));
    }

    let mut status = RunStatus {
        pid: std::process::id() as i32,
        started: Some(chrono::Utc::now()),
        service: opts.service,
        state: "running".into(),
        mode: "proxy".into(),
        server: match &opts.server {
            Some(q) => q.clone(),
            None => loaded
                .state
                .current()
                .map(|e| e.to_string())
                .unwrap_or_else(|| "(none)".into()),
        },
        auto: loaded
            .state
            .selected
            .as_ref()
            .map(|s| s.auto)
            .unwrap_or(false),
        socks: loaded.cfg.listen.socks.clone(),
        http: loaded.cfg.listen.http.clone(),
        config: cfg_path.to_string_lossy().to_string(),
        ..RunStatus::default()
    };
    if let Some(sel) = &loaded.state.selected
        && sel.auto
    {
        status.server = loaded
            .state
            .current()
            .map(|e| e.to_string())
            .unwrap_or(status.server);
    }
    status.write(&loaded.dir)?;

    maybe_write_pid(&loaded.dir, status.pid)?;
    on_ready(&status);

    let result = loop {
        if stop.load(Ordering::Relaxed) {
            break Ok(());
        }
        match child.try_wait() {
            Ok(Some(exit)) => {
                if exit.success() {
                    break Ok(());
                }
                break Err(anyhow::anyhow!(
                    "xray exited with {exit}; see {}",
                    paths::log_path(&loaded.dir).display()
                ));
            }
            Ok(None) => std::thread::sleep(Duration::from_millis(200)),
            Err(e) => break Err(e).context("wait for xray"),
        }
    };

    let _ = unsafe { libc::kill(child.id() as i32, libc::SIGTERM) };
    let _ = child.wait();
    RunStatus::remove(&loaded.dir);
    let _ = std::fs::remove_file(paths::pid_path(&loaded.dir));
    result
}

/// Starts `run --foreground` in its own session and waits until it reports
/// status, so it survives the terminal that started it.
pub fn start(dir: Option<&Path>, opts: RunOptions) -> Result<RunStatus> {
    let loaded = load(dir, opts.rules.as_deref())?;
    if let Some(st) = RunStatus::read(&loaded.dir)
        && st.is_alive()
    {
        bail!("already running (pid {})", st.pid);
    }
    // Build first: fail here, not in the detached child.
    let (cfg, notes) = build_config(&loaded, &opts)?;
    write_config(&loaded.dir, &cfg)?;
    ensure_geo(&loaded)?;
    ensure_xray(&loaded.dir)?;
    for n in &notes {
        eprintln!("note: {n}");
    }

    let exe = std::env::current_exe().context("current executable")?;
    let log = append_log(&loaded.dir)?;
    let mut cmd = Command::new(exe);
    cmd.arg("run").arg("--foreground").arg("--service");
    cmd.arg("--dir").arg(&loaded.dir);
    if let Some(r) = &opts.rules {
        cmd.arg("--rules").arg(r);
    }
    if let Some(s) = &opts.server {
        cmd.arg("--server").arg(s);
    }
    cmd.stdin(Stdio::null())
        .stdout(Stdio::from(log.try_clone()?))
        .stderr(Stdio::from(log));
    unsafe {
        cmd.pre_exec(|| {
            if libc::setsid() < 0 {
                return Err(std::io::Error::last_os_error());
            }
            Ok(())
        });
    }
    let mut child = cmd.spawn().context("start background process")?;
    maybe_write_pid(&loaded.dir, child.id() as i32)?;

    let deadline = Instant::now() + Duration::from_secs(8);
    loop {
        if let Some(st) = RunStatus::read(&loaded.dir)
            && st.is_alive()
            && st.state == "running"
        {
            return Ok(st);
        }
        if let Some(exit) = child.try_wait()? {
            let tail = tail_log(&loaded.dir, 20);
            bail!("proxy-router exited during startup ({exit})\n{tail}");
        }
        if Instant::now() > deadline {
            bail!(
                "proxy-router did not report ready within 8s; see {}",
                paths::log_path(&loaded.dir).display()
            );
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

pub fn stop(dir: Option<&Path>) -> Result<bool> {
    let dir = paths::resolve_dir(dir)?;
    let Some(st) = RunStatus::read(&dir) else {
        let _ = std::fs::remove_file(paths::pid_path(&dir));
        return Ok(false);
    };
    if !st.is_alive() {
        RunStatus::remove(&dir);
        let _ = std::fs::remove_file(paths::pid_path(&dir));
        return Ok(false);
    }
    kill_group(st.pid, libc::SIGTERM);
    let deadline = Instant::now() + Duration::from_secs(6);
    while Instant::now() < deadline {
        if !alive(st.pid) {
            RunStatus::remove(&dir);
            let _ = std::fs::remove_file(paths::pid_path(&dir));
            return Ok(true);
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    kill_group(st.pid, libc::SIGKILL);
    std::thread::sleep(Duration::from_millis(200));
    RunStatus::remove(&dir);
    let _ = std::fs::remove_file(paths::pid_path(&dir));
    Ok(true)
}

fn kill_group(pid: i32, sig: i32) {
    // The background process is a session leader; killing the group also
    // takes down its Xray child.
    unsafe {
        libc::kill(-pid, sig);
        libc::kill(pid, sig);
    }
}

fn maybe_write_pid(dir: &Path, pid: i32) -> Result<()> {
    paths::write_atomic(&paths::pid_path(dir), pid.to_string().as_bytes(), 0o600)
}

fn listeners_ready(cfg: &Config) -> bool {
    for addr in [cfg.listen.socks.as_str(), cfg.listen.http.as_str()] {
        if addr.is_empty() {
            continue;
        }
        let Ok((host, port)) = xray::split_host_port(addr) else {
            return false;
        };
        let target = if host.contains(':') && !host.starts_with('[') {
            format!("[{host}]:{port}")
        } else {
            format!("{host}:{port}")
        };
        let Ok(addrs) = target.to_socket_addrs() else {
            return false;
        };
        if !addrs
            .into_iter()
            .any(|a| TcpStream::connect_timeout(&a, Duration::from_millis(150)).is_ok())
        {
            return false;
        }
    }
    true
}

pub fn tail_log(dir: &Path, lines: usize) -> String {
    let Ok(data) = std::fs::read(paths::log_path(dir)) else {
        return String::new();
    };
    let text = String::from_utf8_lossy(&data);
    let all: Vec<&str> = text.lines().collect();
    all[all.len().saturating_sub(lines)..].join("\n")
}

/// Validates a config by asking Xray itself. Returns `Ok(false)` when no
/// Xray binary is available.
pub fn validate(dir: &Path, cfg: &Value) -> Result<bool> {
    let Ok(bin) = find_xray(dir) else {
        return Ok(false);
    };
    let path = dir.join(".xray.validate.json");
    let data = serde_json::to_vec_pretty(cfg)?;
    paths::write_atomic(&path, &data, 0o600)?;
    let out = Command::new(bin)
        .arg("run")
        .arg("-test")
        .arg("-c")
        .arg(&path)
        .env("XRAY_LOCATION_ASSET", dir.join("assets"))
        .output();
    let _ = std::fs::remove_file(&path);
    let out = out.context("run xray -test")?;
    if !out.status.success() {
        let msg = String::from_utf8_lossy(&out.stderr);
        bail!("xray rejected the config: {}", msg.trim());
    }
    Ok(true)
}
