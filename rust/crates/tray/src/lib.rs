//! A StatusNotifierItem tray, ported from `internal/cli/tray*.go`.
//!
//! GPUI has no tray API, so the tray is its own layer over the same CLI:
//! it reads `state.json`/`status.json`, rebuilds a DBus menu, and shells
//! out to `proxy-router` for start/stop/ping/update.

mod model;
mod platform;

use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::mpsc::{self, Receiver, Sender};
use std::thread;
use std::time::Duration;

use anyhow::{Context, Result, bail};
use ksni::blocking::TrayMethods;
use ksni::menu::{CheckmarkItem, StandardItem, SubMenu};
use ksni::{Icon, MenuItem, ToolTip, Tray};
use proxy_router_core::status::RunStatus;
use proxy_router_core::{Config, Rules, State, paths};

use model::{Group, by_country, clean_display, clean_name, first_line, last_lines, menu_label};
use platform::server_icon;

#[derive(Clone, Debug)]
enum Action {
    Start,
    Stop,
    Fastest,
    FastestGroup(String),
    Update(String),
    UpdateAll,
}

impl Action {
    fn command(&self) -> Vec<String> {
        match self {
            Action::Start => vec!["start".into()],
            Action::Stop => vec!["stop".into()],
            Action::Fastest => vec!["use".into(), "--fastest".into()],
            Action::FastestGroup(g) => {
                vec![
                    "use".into(),
                    "--fastest".into(),
                    "--group".into(),
                    g.clone(),
                ]
            }
            Action::Update(g) => vec!["sub".into(), "update".into(), "--".into(), g.clone()],
            Action::UpdateAll => vec!["sub".into(), "update".into()],
        }
    }
}

struct TrayApp {
    dir: PathBuf,
    exe: PathBuf,
    tx: Sender<Action>,

    icon: &'static str,
    status: String,
    details: Vec<String>,
    addrs: Vec<(String, String)>,
    connected: bool,
    foreground: bool,
    tun: bool,
    groups: Vec<Group>,
    sel_group: String,
    sel_name: String,
    auto: bool,
    auto_set: bool,
    autostart: bool,
    panel: bool,

    busy: Option<String>,
    config_err: String,
    action_err: String,
    want_tun: Option<bool>,
    last_anchor: Option<(i32, i32)>,
}

impl TrayApp {
    fn new(dir: PathBuf, tx: Sender<Action>) -> Self {
        let mut app = Self {
            dir,
            exe: std::env::current_exe().unwrap_or_else(|_| PathBuf::from("proxy-router")),
            tx,
            icon: "off",
            status: String::new(),
            details: Vec::new(),
            addrs: Vec::new(),
            connected: false,
            foreground: false,
            tun: false,
            groups: Vec::new(),
            sel_group: String::new(),
            sel_name: String::new(),
            auto: false,
            auto_set: false,
            autostart: false,
            panel: false,
            busy: None,
            config_err: String::new(),
            action_err: String::new(),
            want_tun: None,
            last_anchor: None,
        };
        app.reload();
        app
    }

    /// Re-reads config, state and status. Cheap enough to run every two
    /// seconds; ksni only publishes what changed.
    fn reload(&mut self) {
        self.panel = platform::panel_binary().is_some();
        self.autostart = platform::autostart_enabled();

        let cfg = Config::load(&self.dir);
        let mut config_err = String::new();
        let cfg = match cfg {
            Ok(c) => Some(c),
            Err(e) => {
                config_err = format!("{e:#}");
                None
            }
        };
        if let Some(c) = &cfg {
            let p = c.rules_path();
            if p.exists()
                && let Err(e) = Rules::load(&p)
            {
                config_err = format!("{e:#}");
            }
        }
        self.config_err = config_err;

        let state = State::load(&self.dir).unwrap_or_default();
        self.groups = Group::from_state(&state);
        self.sel_group.clear();
        self.sel_name.clear();
        self.auto_set = false;
        if let Some(sel) = &state.selected {
            self.auto_set = sel.auto;
            if let Some(e) = state.current() {
                self.sel_group = e.group;
                self.sel_name = e.server.name;
            }
        }

        self.tun = self
            .want_tun
            .unwrap_or_else(|| cfg.as_ref().map(|c| c.tun.enabled).unwrap_or(false));

        let live = RunStatus::read(&self.dir).filter(|s| s.is_alive());
        self.foreground = live.as_ref().map(|s| !s.service).unwrap_or(false);
        self.connected = live.as_ref().map(|s| s.service).unwrap_or(false);
        self.auto = live.as_ref().map(|s| s.auto).unwrap_or(self.auto_set);
        self.details.clear();
        self.addrs.clear();

        let mode = if self.tun { "All Traffic" } else { "Proxy" };
        if let Some(st) = &live {
            if st.mode == "tun" {
                self.tun = true;
            }
            let server = if st.server.starts_with('#') {
                st.server
                    .split_once(' ')
                    .map(|(_, s)| s)
                    .unwrap_or(&st.server)
            } else {
                &st.server
            };
            self.details.push(format!(
                "Server: {}{}",
                clean_display(server),
                if st.auto { " (auto)" } else { "" }
            ));
            if !st.socks.is_empty() {
                self.addrs.push(("SOCKS5".into(), st.socks.clone()));
            }
            if !st.http.is_empty() {
                self.addrs.push(("HTTP".into(), st.http.clone()));
            }
            self.icon = if st.state == "waiting" {
                "waiting"
            } else {
                "on"
            };
            self.status = if st.state == "waiting" {
                format!("Waiting: {}", st.waiting)
            } else if self.foreground {
                format!("Running in a Terminal · {mode} (pid {})", st.pid)
            } else {
                format!("Connected · {mode}")
            };
        } else if !self.config_err.is_empty() {
            self.icon = "alert";
            self.status = "Can't Connect".into();
        } else {
            self.icon = "off";
            self.status = "Disconnected".into();
        }
        if let Some(busy) = &self.busy {
            self.status = busy.clone();
        }
    }

    fn selected_server(&self) -> Option<&str> {
        (!self.sel_name.is_empty()).then_some(self.sel_name.as_str())
    }

    fn is_selected(&self, group: &str, name: &str) -> bool {
        self.sel_group == group && self.sel_name == name
    }

    // ------------------------------------------------------------- menu

    fn build_menu(&self) -> Vec<MenuItem<Self>> {
        let busy = self.busy.is_some();
        let mut items = Vec::new();
        items.push(Self::disabled(self.status.clone()));
        self.warnings(&mut items);
        if !self.foreground {
            if self.connected {
                items.push(self.action_item(
                    "Disconnect",
                    !busy,
                    Vec::new(),
                    "Disconnecting…",
                    Action::Stop,
                ));
            } else {
                items.push(self.action_item(
                    "Connect",
                    !busy && self.config_err.is_empty(),
                    Vec::new(),
                    "Connecting…",
                    Action::Start,
                ));
            }
        }
        if self.panel {
            let dir = self.dir.clone();
            let anchor = self.last_anchor;
            items.push(Self::direct_item(
                "Open Panel",
                true,
                Vec::new(),
                move |_| platform::open_panel(&dir, anchor),
            ));
        }
        items.push(MenuItem::Separator);
        items.push(self.server_menu(busy));
        if !self.foreground {
            items.push(self.mode_menu(busy));
        }
        if !self.addrs.is_empty() {
            items.push(self.copy_menu());
        }
        items.push(MenuItem::Separator);
        items.push(self.more_menu());
        items
    }

    fn warnings(&self, items: &mut Vec<MenuItem<Self>>) {
        if !self.config_err.is_empty() {
            let dir = self.dir.clone();
            items.push(Self::direct_item(
                &format!("⚠ Config error: {}", first_line(&self.config_err)),
                true,
                Vec::new(),
                move |_| platform::open_text(&dir.join("config.yaml")),
            ));
        }
        if !self.action_err.is_empty() {
            let dir = self.dir.clone();
            items.push(Self::direct_item(
                &format!("⚠ {}", last_lines(&self.action_err, 1)),
                true,
                Vec::new(),
                move |_| platform::open_text(&dir.join("tray.log")),
            ));
        }
    }

    fn server_menu(&self, busy: bool) -> MenuItem<Self> {
        let mut items = Vec::new();
        items.push(self.action_item(
            "⚡ Fastest Available",
            !busy,
            Vec::new(),
            "Testing servers…",
            Action::Fastest,
        ));
        items.push(MenuItem::Separator);

        if self.groups.is_empty() {
            items.push(Self::disabled(
                "No servers yet (\"proxy-router sub add <url>\")",
            ));
        } else if let Some((countries, other)) = by_country(&self.groups) {
            for c in countries {
                items.push(self.country_menu(&c));
            }
            if !other.is_empty() {
                let mut children = Vec::new();
                for s in &other {
                    children.push(self.server_entry(&s.group, &s.name, &s.label));
                }
                items.push(
                    SubMenu {
                        label: format!("Other ({})", other.len()),
                        submenu: children,
                        ..Default::default()
                    }
                    .into(),
                );
            }
            items.push(MenuItem::Separator);
            let mut subs = Vec::new();
            for g in &self.groups {
                subs.push(self.group_menu(g, busy));
            }
            items.push(
                SubMenu {
                    label: "Subscriptions".into(),
                    submenu: subs,
                    ..Default::default()
                }
                .into(),
            );
        } else {
            for g in &self.groups {
                items.push(self.group_menu(g, busy));
            }
        }

        if self.groups.iter().any(|g| g.subscription) {
            items.push(MenuItem::Separator);
            items.push(self.action_item(
                "Update All Subscriptions",
                !busy,
                Vec::new(),
                "Updating subscriptions…",
                Action::UpdateAll,
            ));
        }

        let title = match self.selected_server() {
            Some(name) => format!(
                "Server: {}{}",
                clean_name(name),
                if self.auto || self.auto_set {
                    " (auto)"
                } else {
                    ""
                }
            ),
            None => "Server: Choose…".into(),
        };
        let icon = self
            .selected_server()
            .map(server_icon)
            .unwrap_or_else(|| platform::flag_png(None));
        SubMenu {
            label: menu_label(&title),
            icon_data: icon,
            submenu: items,
            ..Default::default()
        }
        .into()
    }

    fn country_menu(&self, c: &model::Country) -> MenuItem<Self> {
        let selected = c
            .servers
            .iter()
            .any(|s| self.is_selected(&s.group, &s.name));
        let mut children = Vec::new();
        for s in &c.servers {
            children.push(self.server_entry(&s.group, &s.name, &s.label));
        }
        SubMenu {
            label: format!(
                "{}{} ({})",
                if selected { "● " } else { "" },
                clean_display(&c.name),
                c.servers.len()
            ),
            icon_data: platform::flag_png(Some(&c.flag)),
            submenu: children,
            ..Default::default()
        }
        .into()
    }

    fn group_menu(&self, g: &Group, busy: bool) -> MenuItem<Self> {
        let mut children = Vec::new();
        children.push(self.action_item(
            "⚡ Fastest Available in This Group",
            !busy,
            Vec::new(),
            format!("Testing {}…", clean_display(&g.name)),
            Action::FastestGroup(g.name.clone()),
        ));
        if g.subscription {
            children.push(self.action_item(
                "Update Subscription",
                !busy,
                Vec::new(),
                format!("Updating {}…", clean_display(&g.name)),
                Action::Update(g.name.clone()),
            ));
        }
        children.push(MenuItem::Separator);
        if g.servers.is_empty() {
            children.push(Self::disabled("No servers"));
        } else {
            for name in &g.servers {
                children.push(self.server_entry(&g.name, name, &clean_name(name)));
            }
        }
        SubMenu {
            label: format!(
                "{}{} ({})",
                if self.sel_group == g.name { "● " } else { "" },
                clean_display(&g.name),
                g.servers.len()
            ),
            submenu: children,
            ..Default::default()
        }
        .into()
    }

    fn server_entry(&self, group: &str, name: &str, label: &str) -> MenuItem<Self> {
        let icon = server_icon(name);
        if self.is_selected(group, name) {
            Self::check_item(label, true, icon, |_| {})
        } else {
            let g = group.to_string();
            let n = name.to_string();
            Self::direct_item(label, true, icon, move |tray| {
                if let Ok(mut state) = State::load(&tray.dir)
                    && let Some(e) = state
                        .entries()
                        .into_iter()
                        .find(|e| e.group == g && e.server.name == n)
                {
                    state.select(&e);
                    if let Err(err) = state.save() {
                        tray.action_err = format!("save state: {err:#}");
                    }
                }
                tray.reload();
            })
        }
    }

    fn mode_menu(&self, busy: bool) -> MenuItem<Self> {
        let proxy = Self::check_item("Proxy (SOCKS5 and HTTP)", !self.tun, Vec::new(), |tray| {
            tray.want_tun = Some(false);
            tray.reload();
        });
        let tun = CheckmarkItem {
            label: menu_label("All Traffic (TUN) — not ported yet"),
            checked: self.tun,
            enabled: false,
            ..Default::default()
        };
        SubMenu {
            label: format!("Mode: {}", if self.tun { "All Traffic" } else { "Proxy" }),
            enabled: !busy,
            submenu: vec![proxy, tun.into()],
            ..Default::default()
        }
        .into()
    }

    fn copy_menu(&self) -> MenuItem<Self> {
        let mut children = Vec::new();
        for (label, addr) in &self.addrs {
            let addr = addr.clone();
            children.push(Self::direct_item(
                &format!("{label}  {addr}"),
                true,
                Vec::new(),
                move |tray| {
                    if let Err(e) = platform::copy_text(&addr) {
                        tray.action_err = format!("{e:#}");
                        platform::notify("Couldn't copy the address", &format!("{e:#}"));
                    }
                    tray.reload();
                },
            ));
        }
        SubMenu {
            label: "Copy Proxy Address".into(),
            submenu: children,
            ..Default::default()
        }
        .into()
    }

    fn more_menu(&self) -> MenuItem<Self> {
        let rules_dir = self.dir.clone();
        let cfg = Config::load(&rules_dir)
            .map(|c| c.rules_path())
            .unwrap_or_else(|_| rules_dir.join("routing.yaml"));

        let log_dir = self.dir.clone();
        let folder = self.dir.clone();
        let exe = self.exe.clone();
        let dir = self.dir.clone();
        let autostart = self.autostart;

        SubMenu {
            label: "More".into(),
            submenu: vec![
                Self::direct_item("Edit Routing Rules", true, Vec::new(), move |_| {
                    platform::open_text(&cfg)
                }),
                Self::direct_item("Show Log", true, Vec::new(), move |_| {
                    platform::open_text(&log_dir.join("proxy-router.log"))
                }),
                Self::direct_item("Open Config Folder", true, Vec::new(), move |_| {
                    platform::open_folder(&folder)
                }),
                MenuItem::Separator,
                Self::check_item("Start Tray at Login", autostart, Vec::new(), move |tray| {
                    match platform::set_autostart(!autostart, &exe, &dir) {
                        Ok(()) => {
                            tray.autostart = !autostart;
                            tray.action_err.clear();
                        }
                        Err(e) => {
                            tray.action_err = format!("{e:#}");
                            platform::notify("Couldn't change login item", &format!("{e:#}"));
                        }
                    }
                    tray.reload();
                }),
                MenuItem::Separator,
                Self::direct_item("Quit Tray", true, Vec::new(), |_| std::process::exit(0)),
            ],
            ..Default::default()
        }
        .into()
    }

    fn action_item(
        &self,
        label: &str,
        enabled: bool,
        icon: Vec<u8>,
        busy: impl Into<String>,
        action: Action,
    ) -> MenuItem<Self> {
        let tx = self.tx.clone();
        let busy = busy.into();
        StandardItem {
            label: menu_label(label),
            enabled,
            icon_data: icon,
            activate: Box::new(move |tray: &mut TrayApp| {
                tray.busy = Some(busy.clone());
                let _ = tx.send(action.clone());
            }),
            ..Default::default()
        }
        .into()
    }

    fn disabled(label: impl Into<String>) -> MenuItem<Self> {
        StandardItem {
            label: menu_label(&label.into()),
            enabled: false,
            ..Default::default()
        }
        .into()
    }

    fn direct_item(
        label: &str,
        enabled: bool,
        icon: Vec<u8>,
        f: impl Fn(&mut Self) + Send + 'static,
    ) -> MenuItem<Self> {
        StandardItem {
            label: menu_label(label),
            enabled,
            icon_data: icon,
            activate: Box::new(f),
            ..Default::default()
        }
        .into()
    }

    fn check_item(
        label: &str,
        checked: bool,
        icon: Vec<u8>,
        f: impl Fn(&mut Self) + Send + 'static,
    ) -> MenuItem<Self> {
        CheckmarkItem {
            label: menu_label(label),
            checked,
            icon_data: icon,
            activate: Box::new(f),
            ..Default::default()
        }
        .into()
    }
}

impl Tray for TrayApp {
    const MENU_ON_ACTIVATE: bool = false;

    fn id(&self) -> String {
        "proxy-router-tray".into()
    }

    fn title(&self) -> String {
        "proxy-router".into()
    }

    fn activate(&mut self, x: i32, y: i32) {
        self.last_anchor = Some((x, y));
        platform::toggle_panel(&self.dir, x, y);
    }

    fn icon_pixmap(&self) -> Vec<Icon> {
        platform::state_icon(self.icon)
    }

    fn tool_tip(&self) -> ToolTip {
        ToolTip {
            title: format!("proxy-router {}", proxy_router_core::VERSION),
            description: std::iter::once(self.status.clone())
                .chain(self.details.iter().cloned())
                .collect::<Vec<_>>()
                .join("\n"),
            ..Default::default()
        }
    }

    fn menu(&self) -> Vec<MenuItem<Self>> {
        self.build_menu()
    }
}

fn worker_loop(handle: ksni::blocking::Handle<TrayApp>, rx: Receiver<Action>) {
    while let Ok(action) = rx.recv() {
        let Some((dir, exe)) = handle.update(|t| (t.dir.clone(), t.exe.clone())) else {
            return;
        };
        let args = action.command();
        let out = Command::new(&exe)
            .arg("--dir")
            .arg(&dir)
            .args(&args)
            .output();
        let Some(()) = handle.update(|tray| {
            tray.busy = None;
            match &out {
                Ok(o) if o.status.success() => tray.action_err.clear(),
                Ok(o) => {
                    tray.action_err = last_lines(&String::from_utf8_lossy(&o.stderr), 1);
                }
                Err(e) => tray.action_err = format!("{e}"),
            }
            tray.reload();
        }) else {
            return;
        };
    }
}

fn hint() -> &'static str {
    "no tray to show the icon in: needs a desktop with tray (StatusNotifierItem) support; GNOME needs the AppIndicator extension"
}

/// `proxy-router tray`: run in the background unless `foreground`.
pub fn run(dir: Option<PathBuf>, foreground: bool) -> Result<()> {
    let dir = paths::resolve_dir(dir.as_deref())?;
    if !foreground {
        return detach(&dir);
    }
    let _lock = platform::try_lock(&dir)?;
    paths::init_files(&dir, false)?;

    let (tx, rx) = mpsc::channel();
    let app = TrayApp::new(dir.clone(), tx);
    let handle = app
        .spawn()
        .map_err(|e| anyhow::anyhow!("{e}\n{}", hint()))?;

    let worker = handle.clone();
    thread::spawn(move || worker_loop(worker, rx));

    let poll = handle.clone();
    thread::spawn(move || {
        loop {
            thread::sleep(Duration::from_secs(2));
            if poll.update(|tray| tray.reload()).is_none() {
                break;
            }
        }
    });

    println!("tray running (pid {})", std::process::id());
    loop {
        thread::park();
    }
}

fn detach(dir: &Path) -> Result<()> {
    // Check first so a second `tray` reports the existing one, then let
    // the child take the lock.
    {
        let _lock = platform::try_lock(dir)?;
    }
    let log = platform::log_file(dir)?;
    let exe = std::env::current_exe().context("current executable")?;
    let mut cmd = Command::new(exe);
    cmd.arg("--dir")
        .arg(dir)
        .arg("tray")
        .arg("--foreground")
        .stdin(Stdio::null())
        .stdout(Stdio::from(log.try_clone()?))
        .stderr(Stdio::from(log));
    unsafe {
        use std::os::unix::process::CommandExt;
        cmd.pre_exec(|| {
            if libc::setsid() < 0 {
                return Err(std::io::Error::last_os_error());
            }
            Ok(())
        });
    }
    let mut child = cmd.spawn().context("start tray")?;
    thread::sleep(Duration::from_millis(900));
    if let Some(status) = child.try_wait()? {
        let log = std::fs::read_to_string(dir.join("tray.log")).unwrap_or_default();
        bail!(
            "the tray exited right away ({status})\n{}",
            last_lines(&log, 5)
        );
    }
    println!("tray started (pid {}); quit it from its menu", child.id());
    Ok(())
}

/// Used by `proxy-router tray` before detaching, to fail with a useful
/// message instead of a silent icon-less process.
pub fn check_available() -> Result<()> {
    if std::env::var_os("DBUS_SESSION_BUS_ADDRESS").is_none() {
        bail!("{}", hint());
    }
    Ok(())
}
