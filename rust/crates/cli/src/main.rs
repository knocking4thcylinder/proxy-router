//! `proxy-router` — the Rust port of the CLI.

mod engine;

use std::collections::BTreeMap;
use std::io::{Read, Write};
use std::net::ToSocketAddrs;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use anyhow::{Context, Result, bail};
use clap::{Args, Parser, Subcommand};
use proxy_router_core::paths;
use proxy_router_core::share;
use proxy_router_core::state::MANUAL_GROUP;
use proxy_router_core::status::RunStatus;
use proxy_router_core::{Subscription, VERSION};
use serde_json::json;

#[derive(Parser)]
#[command(
    name = "proxy-router",
    version = VERSION,
    about = "A proxy client with subscriptions and file-based routing (Xray)",
    long_about = "Runs a local SOCKS5/HTTP proxy backed by Xray.\n\n\
        Servers come from subscriptions (`sub add <url>`) or share links (`add <link>`).\n\
        Traffic is routed with rules from a YAML file (routing.yaml by default).\n\n\
        The Rust port runs the official `xray` binary as a sidecar; the GPUI app is\n\
        `proxy-router-gui`."
)]
struct Cli {
    /// Config directory (default ~/.config/proxy-router, or $PROXY_ROUTER_HOME)
    #[arg(long, global = true)]
    dir: Option<PathBuf>,
    #[command(subcommand)]
    cmd: Cmd,
}

#[derive(Subcommand)]
enum Cmd {
    /// Create default config.yaml and routing.yaml
    Init {
        #[arg(long)]
        force: bool,
    },
    /// List servers in subscription sections
    List {
        #[arg(short = 'g', long)]
        group: Option<String>,
        #[arg(short = 'v', long)]
        verbose: bool,
        /// Machine-readable output for the GPUI app
        #[arg(long)]
        json: bool,
    },
    /// Add servers from share links (or stdin)
    Add {
        /// Links, or `-` for stdin
        links: Vec<String>,
    },
    /// Remove a manually added server
    Remove { server: String },
    /// Select the server for `proxy`
    Use {
        /// Number, name, group/name, or part of a name
        server: Option<String>,
        #[arg(short = 'g', long)]
        group: Option<String>,
        /// Pick the lowest TCP handshake latency
        #[arg(long)]
        fastest: bool,
    },
    /// Measure TCP handshake latency to each server
    Ping {
        servers: Vec<String>,
        #[arg(short = 'g', long)]
        group: Option<String>,
        #[arg(long)]
        exit: bool,
        #[arg(short = 'q', long)]
        quiet: bool,
    },
    /// Subscriptions
    Sub {
        #[command(subcommand)]
        cmd: SubCmd,
    },
    /// Validate and print the generated Xray config
    Config {
        #[arg(short = 'r', long)]
        rules: Option<PathBuf>,
        #[arg(short = 'q', long)]
        quiet: bool,
    },
    /// Start in the background (like `start`)
    Run(RunArgs),
    /// Start the background service
    Start(RunArgs),
    /// Stop the background service
    Stop,
    /// Restart the background service
    Restart(RunArgs),
    /// Is it running, which mode, server, listen addresses
    Status {
        #[arg(long)]
        json: bool,
    },
    /// The service's log
    Logs {
        #[arg(short = 'f', long)]
        follow: bool,
        #[arg(short = 'n', long, default_value_t = 40)]
        lines: usize,
    },
    /// Remove the service files (config and servers are kept)
    Uninstall,
    /// Show the tray icon (StatusNotifierItem)
    Tray {
        #[arg(long)]
        foreground: bool,
    },
    /// Launch the GPUI panel
    Gui,
    /// Download geoip.dat / geosite.dat
    Geo {
        #[command(subcommand)]
        cmd: GeoCmd,
    },
    /// Manage the Xray sidecar
    Xray {
        #[command(subcommand)]
        cmd: XrayCmd,
    },
}

#[derive(Subcommand)]
enum SubCmd {
    /// Add a subscription
    Add(SubAdd),
    /// List subscriptions
    List {
        #[arg(long)]
        show_url: bool,
    },
    /// Re-fetch subscriptions (all by default)
    Update { names: Vec<String> },
    /// Remove a subscription
    Remove { name: String },
}

#[derive(Args)]
struct SubAdd {
    url: String,
    #[arg(short = 'n', long)]
    name: Option<String>,
    #[arg(long)]
    user_agent: Option<String>,
    /// Extra header, `K: V` (repeatable)
    #[arg(short = 'H', long = "header")]
    headers: Vec<String>,
    /// Send a stable device id (panels with device limits)
    #[arg(long)]
    hwid: bool,
    /// Accept a plain http:// URL
    #[arg(long)]
    allow_http: bool,
}

#[derive(Args, Clone, Default)]
struct RunArgs {
    #[arg(long)]
    foreground: bool,
    #[arg(short = 'r', long)]
    rules: Option<PathBuf>,
    #[arg(short = 's', long)]
    server: Option<String>,
    /// Capture all traffic (not ported yet)
    #[arg(long)]
    tun: bool,
    #[arg(long)]
    no_tun: bool,
    #[arg(long)]
    force: bool,
    #[arg(short = 'v', long, action = clap::ArgAction::Count)]
    verbose: u8,
    /// Internal: set when started detached
    #[arg(long, hide = true)]
    service: bool,
}

#[derive(Subcommand)]
enum GeoCmd {
    /// Download fresh geoip.dat / geosite.dat
    Update,
}

#[derive(Subcommand)]
enum XrayCmd {
    /// Download a verified Xray release into the config directory
    Install {
        /// Release tag, e.g. v25.12.2
        #[arg(long)]
        version: Option<String>,
        #[arg(long)]
        force: bool,
    },
    /// Show the installed Xray binary
    Status,
}

fn main() {
    let cli = Cli::parse();
    let level = match std::env::var("RUST_LOG") {
        Ok(_) => tracing_subscriber::EnvFilter::from_default_env(),
        Err(_) => tracing_subscriber::EnvFilter::new("warn"),
    };
    tracing_subscriber::fmt()
        .with_env_filter(level)
        .with_writer(std::io::stderr)
        .without_time()
        .init();
    if let Err(e) = run(cli) {
        eprintln!("error: {e:#}");
        std::process::exit(1);
    }
}

fn run(cli: Cli) -> Result<()> {
    let dir = cli.dir.as_deref();
    match cli.cmd {
        Cmd::Init { force } => {
            let d = paths::resolve_dir(dir)?;
            let created = paths::init_files(&d, force)?;
            for p in created {
                println!("wrote {}", p.display());
            }
            Ok(())
        }
        Cmd::List {
            group,
            verbose,
            json,
        } => cmd_list(dir, group.as_deref(), verbose, json),
        Cmd::Add { links } => cmd_add(dir, links),
        Cmd::Remove { server } => cmd_remove(dir, &server),
        Cmd::Use {
            server,
            group,
            fastest,
        } => cmd_use(dir, server.as_deref(), group.as_deref(), fastest),
        Cmd::Ping {
            servers,
            group,
            exit,
            quiet,
        } => cmd_ping(dir, &servers, group.as_deref(), exit, quiet),
        Cmd::Sub { cmd } => cmd_sub(dir, cmd),
        Cmd::Config { rules, quiet } => cmd_config(dir, rules.as_deref(), quiet),
        Cmd::Run(args) | Cmd::Start(args) => {
            if args.tun {
                bail!("TUN mode is not ported yet; the Rust engine currently runs proxy mode only");
            }
            let opts = run_options(&args);
            if args.foreground {
                engine::run_foreground(dir, opts, |st| {
                    println!(
                        "running (pid {}): {} on {}, {} on {}",
                        st.pid, st.server, st.socks, st.http, st.http
                    );
                })
            } else {
                let st = engine::start(dir, opts)?;
                println!(
                    "started (pid {}): socks {} http {}",
                    st.pid, st.socks, st.http
                );
                Ok(())
            }
        }
        Cmd::Stop => {
            let stopped = engine::stop(dir)?;
            println!("{}", if stopped { "stopped" } else { "not running" });
            Ok(())
        }
        Cmd::Restart(args) => {
            if args.tun {
                bail!("TUN mode is not ported yet; the Rust engine currently runs proxy mode only");
            }
            engine::stop(dir)?;
            let st = engine::start(dir, run_options(&args))?;
            println!("restarted (pid {}): {}", st.pid, st.server);
            Ok(())
        }
        Cmd::Status { json } => cmd_status(dir, json),
        Cmd::Logs { follow, lines } => cmd_logs(dir, follow, lines),
        Cmd::Uninstall => cmd_uninstall(dir),
        Cmd::Tray { foreground } => {
            proxy_router_tray::check_available()?;
            proxy_router_tray::run(dir.map(Path::to_path_buf), foreground)
        }
        Cmd::Gui => cmd_gui(),
        Cmd::Geo {
            cmd: GeoCmd::Update,
        } => cmd_geo_update(dir),
        Cmd::Xray { cmd } => cmd_xray(dir, cmd),
    }
}

fn run_options(args: &RunArgs) -> engine::RunOptions {
    engine::RunOptions {
        rules: args.rules.clone(),
        server: args.server.clone(),
        tun: false,
        verbose: args.verbose,
        service: args.service,
    }
}

fn cmd_list(dir: Option<&Path>, group: Option<&str>, verbose: bool, json: bool) -> Result<()> {
    let loaded = engine::load(dir, None)?;
    let entries = match group {
        Some(g) => loaded.state.group_entries(g)?,
        None => loaded.state.entries(),
    };
    let selected = loaded.state.selected.as_ref();
    if json {
        let servers: Vec<_> = entries
            .iter()
            .map(|e| {
                json!({
                    "index": e.index,
                    "group": e.group,
                    "name": e.server.name,
                    "protocol": e.server.protocol,
                    "address": e.server.address,
                    "port": e.server.port,
                    "selected": selected.map(|s| s.group == e.group && s.name == e.server.name).unwrap_or(false),
                    "auto": selected.map(|s| s.auto).unwrap_or(false),
                    "pool": e.server.pool.as_ref().map(|p| p.members.len()),
                    "warnings": e.server.warnings,
                })
            })
            .collect();
        let out = json!({
            "dir": loaded.dir,
            "running": RunStatus::read(&loaded.dir).map(|s| s.is_alive()).unwrap_or(false),
            "selected": loaded.state.selected,
            "servers": servers,
        });
        println!("{}", serde_json::to_string_pretty(&out)?);
        return Ok(());
    }
    if entries.is_empty() {
        println!("no servers yet; add a subscription with `proxy-router sub add <url>`");
        return Ok(());
    }
    let mut current_group = String::new();
    for e in &entries {
        if e.group != current_group {
            if !current_group.is_empty() {
                println!();
            }
            println!("{}", e.group);
            current_group = e.group.clone();
        }
        let star = if selected
            .map(|s| s.group == e.group && s.name == e.server.name)
            .unwrap_or(false)
        {
            "*"
        } else {
            " "
        };
        let auto = if selected
            .map(|s| s.auto && s.group == e.group && s.name == e.server.name)
            .unwrap_or(false)
        {
            " (auto)"
        } else {
            ""
        };
        let endpoint = if e.server.pool.is_some() {
            format!(
                "pool of {}",
                e.server.pool.as_ref().map(|p| p.members.len()).unwrap_or(0)
            )
        } else {
            format!("{}:{}", e.server.address, e.server.port)
        };
        println!(
            "{star} {:>3}. {:<32} {:<10} {}{}",
            e.index, e.server.name, e.server.protocol, endpoint, auto
        );
        if verbose {
            for w in &e.server.warnings {
                println!("       note: {w}");
            }
        }
    }
    Ok(())
}

fn cmd_add(dir: Option<&Path>, links: Vec<String>) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let text = if links.is_empty() || links == ["-"] {
        let mut buf = String::new();
        std::io::stdin().read_to_string(&mut buf)?;
        buf
    } else {
        links.join("\n")
    };
    let (servers, errs) = share::parse_links(&text);
    for e in &errs {
        eprintln!("skipped: {e}");
    }
    if servers.is_empty() {
        bail!("no servers found in the input");
    }
    let n = servers.len();
    loaded.state.manual.extend(servers);
    loaded.state.save()?;
    println!("added {n} server(s)");
    Ok(())
}

fn cmd_remove(dir: Option<&Path>, query: &str) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let e = loaded.state.find(query)?;
    if e.group != MANUAL_GROUP {
        bail!(
            "{query:?} is in subscription {:?}; remove the subscription instead",
            e.group
        );
    }
    let before = loaded.state.manual.len();
    loaded
        .state
        .manual
        .retain(|s| !(s.name == e.server.name && s.address == e.server.address));
    if loaded.state.manual.len() == before {
        bail!("no manual server matches {query:?}");
    }
    if loaded
        .state
        .selected
        .as_ref()
        .map(|s| s.group == MANUAL_GROUP && s.name == e.server.name)
        .unwrap_or(false)
    {
        loaded.state.selected = None;
    }
    loaded.state.save()?;
    println!("removed {}", e.server.name);
    Ok(())
}

fn cmd_use(
    dir: Option<&Path>,
    server: Option<&str>,
    group: Option<&str>,
    fastest: bool,
) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let entry = if fastest {
        let entries = match group {
            Some(g) => loaded.state.group_entries(g)?,
            None => loaded.state.entries(),
        };
        if entries.is_empty() {
            bail!("no servers to test");
        }
        let results = latency_all(&entries, Duration::from_millis(1500));
        let Some((e, ms)) = results.first() else {
            bail!("none of the servers answered a TCP connection");
        };
        println!("fastest by TCP handshake: {} ({ms} ms)", e.server.name);
        e.clone()
    } else {
        let Some(q) = server else {
            bail!("pick a server (`use <server>`) or pass --fastest");
        };
        loaded.state.find_in_group(q, group.unwrap_or(""))?
    };
    loaded.state.select(&entry);
    loaded.state.save()?;
    println!(
        "using {} ({}, {}:{})",
        entry.server.name, entry.group, entry.server.address, entry.server.port
    );
    Ok(())
}

fn cmd_ping(
    dir: Option<&Path>,
    servers: &[String],
    group: Option<&str>,
    exit: bool,
    quiet: bool,
) -> Result<()> {
    let loaded = engine::load(dir, None)?;
    let entries = if servers.is_empty() {
        match group {
            Some(g) => loaded.state.group_entries(g)?,
            None => loaded.state.entries(),
        }
    } else {
        let mut out = Vec::new();
        for q in servers {
            out.push(loaded.state.find_in_group(q, group.unwrap_or(""))?);
        }
        out
    };
    if entries.is_empty() {
        bail!("no servers to test");
    }
    if exit {
        eprintln!("note: --exit is not implemented in the Rust port yet");
    }
    if !quiet {
        eprintln!("testing {} server(s) with a TCP handshake…", entries.len());
    }
    let start = Instant::now();
    let mut results = latency_all(&entries, Duration::from_millis(2000));
    results.sort_by_key(|(_, ms)| *ms);
    println!(
        "{:<3} {:<32} {:<10} {:>8}  {}",
        "#", "SERVER", "PROTO", "LATENCY", "GROUP"
    );
    for (e, ms) in &results {
        println!(
            "{:<3} {:<32} {:<10} {:>6}ms  {}",
            e.index, e.server.name, e.server.protocol, ms, e.group
        );
    }
    let failed = entries.len() - results.len();
    if failed > 0 {
        println!("{failed} server(s) did not answer");
    }
    if !quiet {
        eprintln!("done in {:.1}s", start.elapsed().as_secs_f64());
    }
    Ok(())
}

fn latency_all(
    entries: &[proxy_router_core::state::Entry],
    timeout: Duration,
) -> Vec<(proxy_router_core::state::Entry, u128)> {
    let mut out = Vec::new();
    std::thread::scope(|scope| {
        let handles: Vec<_> = entries
            .iter()
            .map(|e| {
                let e = e.clone();
                scope.spawn(move || {
                    let ms = tcp_latency(&e.server.address, e.server.port, timeout)?;
                    Some((e, ms))
                })
            })
            .collect();
        for h in handles {
            if let Ok(Some(v)) = h.join() {
                out.push(v);
            }
        }
    });
    out
}

fn tcp_latency(host: &str, port: u16, timeout: Duration) -> Option<u128> {
    let target = if host.contains(':') && !host.starts_with('[') {
        format!("[{host}]:{port}")
    } else {
        format!("{host}:{port}")
    };
    let addrs = target.to_socket_addrs().ok()?;
    let mut best: Option<u128> = None;
    for addr in addrs {
        let t = Instant::now();
        if std::net::TcpStream::connect_timeout(&addr, timeout).is_ok() {
            let ms = t.elapsed().as_millis();
            best = Some(best.map_or(ms, |b| b.min(ms)));
        }
    }
    best
}

fn cmd_sub(dir: Option<&Path>, cmd: SubCmd) -> Result<()> {
    match cmd {
        SubCmd::Add(args) => sub_add(dir, args),
        SubCmd::List { show_url } => sub_list(dir, show_url),
        SubCmd::Update { names } => sub_update(dir, &names),
        SubCmd::Remove { name } => sub_remove(dir, &name),
    }
}

fn sub_add(dir: Option<&Path>, args: SubAdd) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let mut headers = BTreeMap::new();
    for h in &args.headers {
        let (k, v) = h
            .split_once(':')
            .ok_or_else(|| anyhow::anyhow!("header {h:?} must be `Key: Value`"))?;
        headers.insert(k.trim().to_string(), v.trim().to_string());
    }
    let req = proxy_router_core::subscription::Request {
        url: args.url.clone(),
        user_agent: args.user_agent.clone().unwrap_or_default(),
        headers,
        hwid: if args.hwid {
            loaded.state.device_id()
        } else {
            String::new()
        },
        allow_http: args.allow_http,
    };
    let fetched = proxy_router_core::subscription::fetch(&req)?;
    for e in &fetched.errors {
        eprintln!("note: {e}");
    }
    let mut name = args
        .name
        .clone()
        .or_else(|| Some(fetched.info.title.clone()).filter(|s| !s.is_empty()))
        .or_else(|| {
            url::Url::parse(&args.url)
                .ok()
                .and_then(|u| u.host_str().map(str::to_string))
        })
        .unwrap_or_else(|| "subscription".into());
    let base = name.clone();
    let mut n = 2;
    while loaded.state.subscription(&name).is_some() {
        name = format!("{base} {n}");
        n += 1;
    }
    let count = fetched.servers.len();
    loaded.state.subscriptions.push(Subscription {
        name: name.clone(),
        url: args.url,
        user_agent: args.user_agent.unwrap_or_default(),
        headers: req.headers,
        send_hwid: args.hwid,
        allow_http: args.allow_http,
        updated_at: Some(chrono::Utc::now()),
        last_error: String::new(),
        info: fetched.info,
        servers: fetched.servers,
    });
    loaded.state.save()?;
    println!("added {name:?} ({count} servers)");
    Ok(())
}

fn sub_list(dir: Option<&Path>, show_url: bool) -> Result<()> {
    let loaded = engine::load(dir, None)?;
    if loaded.state.subscriptions.is_empty() {
        println!("no subscriptions");
        return Ok(());
    }
    println!(
        "{:<24} {:>7}  {:<16} {:>16}  {}",
        "NAME", "SERVERS", "UPDATED", "TRAFFIC", "EXPIRES"
    );
    for s in &loaded.state.subscriptions {
        let updated = s
            .updated_at
            .map(|t| t.format("%Y-%m-%d %H:%M").to_string())
            .unwrap_or_else(|| "-".into());
        let traffic = if s.info.total > 0 {
            format!(
                "{}/{}",
                format_bytes(s.info.upload + s.info.download),
                format_bytes(s.info.total)
            )
        } else {
            "-".into()
        };
        let expires = s
            .info
            .expire
            .map(|t| t.format("%Y-%m-%d").to_string())
            .unwrap_or_else(|| "-".into());
        println!(
            "{:<24} {:>7}  {:<16} {:>16}  {}",
            s.name,
            s.servers.len(),
            updated,
            traffic,
            expires
        );
        if !s.last_error.is_empty() {
            println!("  last error: {}", s.last_error);
        }
        if show_url {
            println!("  {}", s.url);
        }
    }
    Ok(())
}

fn sub_update(dir: Option<&Path>, names: &[String]) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let indexes: Vec<usize> = if names.is_empty() {
        (0..loaded.state.subscriptions.len()).collect()
    } else {
        let mut v = Vec::new();
        for n in names {
            let i = loaded
                .state
                .subscriptions
                .iter()
                .position(|s| &s.name == n)
                .ok_or_else(|| anyhow::anyhow!("no subscription named {n:?}"))?;
            v.push(i);
        }
        v
    };
    let mut failures = Vec::new();
    for i in indexes {
        let sub = loaded.state.subscriptions[i].clone();
        let hwid = if sub.send_hwid {
            loaded.state.device_id()
        } else {
            String::new()
        };
        let req = proxy_router_core::subscription::Request {
            url: sub.url.clone(),
            user_agent: sub.user_agent.clone(),
            headers: sub.headers.clone(),
            hwid,
            allow_http: sub.allow_http,
        };
        match proxy_router_core::subscription::fetch(&req) {
            Ok(fetched) => {
                let n = fetched.servers.len();
                let sub = &mut loaded.state.subscriptions[i];
                sub.servers = fetched.servers;
                sub.info = fetched.info;
                sub.updated_at = Some(chrono::Utc::now());
                sub.last_error.clear();
                println!(
                    "updated {:?} ({n} servers)",
                    loaded.state.subscriptions[i].name
                );
            }
            Err(e) => {
                let msg = format!("{e:#}");
                loaded.state.subscriptions[i].last_error = msg.clone();
                println!("failed {:?}: {msg}", loaded.state.subscriptions[i].name);
                failures.push(msg);
            }
        }
    }
    loaded.state.save()?;
    if failures.is_empty() {
        Ok(())
    } else {
        bail!("{} subscription(s) failed to update", failures.len());
    }
}

fn sub_remove(dir: Option<&Path>, name: &str) -> Result<()> {
    let mut loaded = engine::load(dir, None)?;
    let before = loaded.state.subscriptions.len();
    loaded.state.subscriptions.retain(|s| s.name != name);
    if loaded.state.subscriptions.len() == before {
        bail!("no subscription named {name:?}");
    }
    if loaded
        .state
        .selected
        .as_ref()
        .map(|s| s.group == name)
        .unwrap_or(false)
    {
        loaded.state.selected = None;
    }
    loaded.state.save()?;
    println!("removed {name:?}");
    Ok(())
}

fn cmd_config(dir: Option<&Path>, rules: Option<&Path>, quiet: bool) -> Result<()> {
    let loaded = engine::load(dir, rules)?;
    let (cfg, notes) = engine::build_config(&loaded, &engine::RunOptions::default())?;
    for n in &notes {
        eprintln!("note: {n}");
    }
    if quiet {
        match engine::validate(&loaded.dir, &cfg)? {
            true => {
                println!("ok");
                return Ok(());
            }
            false => {
                eprintln!("note: xray binary not found; only structural checks ran");
                println!("ok");
                return Ok(());
            }
        }
    }
    println!("{}", serde_json::to_string_pretty(&cfg)?);
    Ok(())
}

fn cmd_status(dir: Option<&Path>, json: bool) -> Result<()> {
    let d = paths::resolve_dir(dir)?;
    let st = RunStatus::read(&d).filter(|s| s.is_alive());
    if json {
        let out = match &st {
            Some(s) => json!({
                "running": true,
                "pid": s.pid,
                "mode": s.mode,
                "state": s.state,
                "server": s.server,
                "auto": s.auto,
                "socks": s.socks,
                "http": s.http,
                "started": s.started,
            }),
            None => json!({"running": false}),
        };
        println!("{}", serde_json::to_string_pretty(&out)?);
        return Ok(());
    }
    match st {
        Some(s) => {
            println!("running (pid {})", s.pid);
            println!("mode:   {}", s.mode);
            println!(
                "server: {}{}",
                s.server,
                if s.auto { " (auto)" } else { "" }
            );
            println!("socks:  {}", s.socks);
            println!("http:   {}", s.http);
            if let Some(t) = s.started {
                println!("since:  {}", t.format("%Y-%m-%d %H:%M:%S UTC"));
            }
            Ok(())
        }
        None => {
            println!("not running");
            Ok(())
        }
    }
}

fn cmd_logs(dir: Option<&Path>, follow: bool, lines: usize) -> Result<()> {
    let d = paths::resolve_dir(dir)?;
    let path = paths::log_path(&d);
    if !path.exists() {
        println!("no log yet ({})", path.display());
        return Ok(());
    }
    let text = engine::tail_log(&d, lines);
    println!("{text}");
    if !follow {
        return Ok(());
    }
    let stop = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
    for sig in [signal_hook::consts::SIGINT, signal_hook::consts::SIGTERM] {
        let _ = signal_hook::flag::register(sig, stop.clone());
    }
    let mut offset = std::fs::metadata(&path)?.len();
    while !stop.load(std::sync::atomic::Ordering::Relaxed) {
        std::thread::sleep(Duration::from_millis(300));
        let Ok(meta) = std::fs::metadata(&path) else {
            continue;
        };
        if meta.len() < offset {
            offset = 0;
        }
        if meta.len() > offset {
            use std::io::{Seek, SeekFrom};
            let mut f = std::fs::File::open(&path)?;
            f.seek(SeekFrom::Start(offset))?;
            let mut buf = String::new();
            f.read_to_string(&mut buf)?;
            print!("{buf}");
            let _ = std::io::stdout().flush();
            offset = meta.len();
        }
    }
    Ok(())
}

fn cmd_uninstall(dir: Option<&Path>) -> Result<()> {
    let d = paths::resolve_dir(dir)?;
    engine::stop(Some(&d))?;
    let _ = std::fs::remove_file(paths::status_path(&d));
    let _ = std::fs::remove_file(paths::pid_path(&d));
    let _ = std::fs::remove_file(paths::generated_config_path(&d));
    println!(
        "removed the service files; config and servers are kept in {}",
        d.display()
    );
    Ok(())
}

fn cmd_gui() -> Result<()> {
    let exe = std::env::current_exe().context("current executable")?;
    let gui = exe
        .parent()
        .map(|p| p.join("proxy-router-gui"))
        .filter(|p| p.is_file())
        .unwrap_or_else(|| PathBuf::from("proxy-router-gui"));
    let err = std::process::Command::new(&gui).exec();
    Err(err).with_context(|| format!("launch {}", gui.display()))
}

fn cmd_geo_update(dir: Option<&Path>) -> Result<()> {
    let loaded = engine::load(dir, None)?;
    let assets = loaded.cfg.asset_dir();
    std::fs::create_dir_all(&assets)?;
    let client = reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(120))
        .build()?;
    for (name, url) in [
        ("geoip.dat", loaded.cfg.geo.geoip.as_str()),
        ("geosite.dat", loaded.cfg.geo.geosite.as_str()),
    ] {
        if url.is_empty() {
            continue;
        }
        eprint!("downloading {name}… ");
        let resp = client.get(url).send()?.error_for_status()?;
        let bytes = resp.bytes()?;
        paths::write_atomic(&assets.join(name), &bytes, 0o600)?;
        eprintln!("{}", format_bytes(bytes.len() as i64));
    }
    Ok(())
}

fn cmd_xray(dir: Option<&Path>, cmd: XrayCmd) -> Result<()> {
    let d = paths::resolve_dir(dir)?;
    match cmd {
        XrayCmd::Install { version, force } => {
            let path = engine::install_xray(&d, version.as_deref(), force)?;
            println!("{}", path.display());
        }
        XrayCmd::Status => match engine::find_xray(&d) {
            Ok(path) => {
                println!("{}", path.display());
                let out = std::process::Command::new(&path).arg("version").output();
                if let Ok(out) = out {
                    print!("{}", String::from_utf8_lossy(&out.stdout));
                }
            }
            Err(_) => println!("not installed (run `proxy-router xray install`)"),
        },
    }
    Ok(())
}

fn format_bytes(n: i64) -> String {
    const UNITS: [&str; 5] = ["B", "KB", "MB", "GB", "TB"];
    let mut v = n as f64;
    let mut i = 0;
    while v >= 1000.0 && i + 1 < UNITS.len() {
        v /= 1000.0;
        i += 1;
    }
    if i == 0 {
        format!("{n} B")
    } else {
        format!("{v:.1} {}", UNITS[i])
    }
}
