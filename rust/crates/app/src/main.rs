//! The tray popover panel.
//!
//! This is a deliberate port of `internal/cli/panel.go`: a 340px-wide,
//! borderless popover anchored 24px from the tray click, with a home page
//! (status, server, mode, auto-switch, actions) and a servers page
//! (countries, fastest card, scroll list). It closes when it loses focus,
//! on Escape, or when the tray asks the single-instance socket to quit.
//!
//! GPUI cannot move an existing window, so each tray click starts a fresh
//! panel at the new anchor; the tray toggles by asking the running panel to
//! quit first.

use std::collections::{HashMap, HashSet};
use std::io::{Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::fs::OpenOptionsExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use gpui::prelude::*;
use gpui::{
    AnyElement, App, Application, Bounds, Context, ElementId, FontWeight, ImageSource, KeyBinding,
    Point, Rgba, Subscription, Timer, Window, WindowBackgroundAppearance, WindowBounds,
    WindowDecorations, WindowKind, WindowOptions, actions, div, img, linear_color_stop,
    linear_gradient, point, px, rgb, rgba, size,
};
use include_dir::{Dir, include_dir};
use proxy_router_core::country::{Country, Group, ServerRef, by_country, clean_name, split_flag};
use proxy_router_core::status::RunStatus;
use proxy_router_core::{Config, Rules, State, paths};

const WIDTH: f32 = 340.;
const HOME_HEIGHT: f32 = 308.;
const SERVERS_HEIGHT: f32 = 520.;

static TRAY_ASSETS: Dir<'_> = include_dir!("$CARGO_MANIFEST_DIR/../tray/assets");
const TRAY_GAP: f32 = 24.;
const EDGE: f32 = 80.;
const MARGIN: f32 = 6.;

actions!(panel, [ClosePanel]);

// Ember.
fn bg() -> Rgba {
    rgb(0x17181c)
}
fn surface() -> Rgba {
    rgb(0x1f2025)
}
fn raised() -> Rgba {
    rgb(0x2c2d33)
}
fn ink() -> Rgba {
    rgb(0xecebe8)
}
fn muted() -> Rgba {
    rgb(0x8f8d88)
}
fn faint() -> Rgba {
    rgb(0x6f6d69)
}
fn ember() -> Rgba {
    rgb(0xea580c)
}
fn ember_soft() -> Rgba {
    rgba(0xea580c24)
}
fn ember_ink() -> Rgba {
    rgb(0xfdba74)
}
fn line() -> Rgba {
    rgba(0xffffff12)
}
fn good() -> Rgba {
    rgb(0x4ade80)
}
fn warn() -> Rgba {
    rgb(0xfacc15)
}
fn bad() -> Rgba {
    rgb(0xf87171)
}
fn transparent() -> Rgba {
    rgba(0x00000000)
}

fn ui_font() -> &'static str {
    "Noto Sans"
}
fn mono_font() -> &'static str {
    "DejaVu Sans Mono"
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum Page {
    Home,
    Servers,
}

impl Page {
    fn height(self) -> f32 {
        match self {
            Page::Home => HOME_HEIGHT,
            Page::Servers => SERVERS_HEIGHT,
        }
    }
}

struct Panel {
    dir: PathBuf,
    assets: PathBuf,
    cfg: Config,
    rules: Rules,
    state: State,
    status: Option<RunStatus>,
    page: Page,

    latency: HashMap<String, u128>,
    failed: HashSet<String>,
    ping_running: bool,
    tested_at: Option<Instant>,

    busy: Option<String>,
    action_err: String,
    toast: Option<(String, bool, Instant)>,

    active: Arc<AtomicBool>,
    anchor: Point<gpui::Pixels>,
    monitor: Bounds<gpui::Pixels>,
    rendered_page: Option<Page>,
    _guard: PanelGuard,
    _activation: Option<Subscription>,
}

struct PanelGuard {
    sock: PathBuf,
    _lock: std::fs::File,
}

impl Drop for PanelGuard {
    fn drop(&mut self) {
        let _ = std::fs::remove_file(&self.sock);
    }
}

impl Panel {
    fn new(
        cx: &mut Context<Self>,
        dir: PathBuf,
        active: Arc<AtomicBool>,
        quit: Arc<AtomicBool>,
        anchor: Point<gpui::Pixels>,
        monitor: Bounds<gpui::Pixels>,
        guard: PanelGuard,
    ) -> Self {
        let assets = dir.join("panel-assets");
        let _ = std::fs::create_dir_all(&assets);
        let mut panel = Self {
            dir,
            assets,
            cfg: Config::default(),
            rules: Rules::default(),
            state: State::default(),
            status: None,
            page: Page::Home,
            latency: HashMap::new(),
            failed: HashSet::new(),
            ping_running: false,
            tested_at: None,
            busy: None,
            action_err: String::new(),
            toast: None,
            active: active.clone(),
            anchor,
            monitor,
            rendered_page: None,
            _guard: guard,
            _activation: None,
        };
        panel.reload();
        panel.start_pings(cx);
        panel.start_quit_poll(quit, cx);
        panel.start_toast_poll(cx);
        panel
    }

    fn install(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._activation = Some(cx.observe_window_activation(window, {
            let active = self.active.clone();
            move |_this, window, cx| {
                let now_active = window.is_window_active();
                active.store(now_active, Ordering::Relaxed);
                if now_active {
                    return;
                }
                let active = active.clone();
                cx.spawn(async move |this, cx| {
                    Timer::after(Duration::from_millis(250)).await;
                    if !active.load(Ordering::Relaxed) {
                        let _ = this.update(cx, |_, cx| cx.quit());
                    }
                })
                .detach();
            }
        }));
    }

    fn reload(&mut self) {
        self.cfg = Config::load(&self.dir).unwrap_or_default();
        self.rules = if self.cfg.rules_path().exists() {
            Rules::load(&self.cfg.rules_path()).unwrap_or_default()
        } else {
            Rules::default()
        };
        self.state = State::load(&self.dir).unwrap_or_default();
        self.status = RunStatus::read(&self.dir).filter(|s| s.is_alive());
    }

    fn running(&self) -> bool {
        self.status.is_some()
    }

    fn selected(&self) -> Option<&proxy_router_core::Selection> {
        self.state.selected.as_ref()
    }

    fn selected_entry(&self) -> Option<proxy_router_core::state::Entry> {
        self.state.current()
    }

    fn key(group: &str, name: &str) -> String {
        format!("{group}\u{0}{name}")
    }

    fn latency(&self, group: &str, name: &str) -> Option<u128> {
        self.latency.get(&Self::key(group, name)).copied()
    }

    fn groups(&self) -> Vec<Group> {
        Group::from_state(&self.state)
    }

    fn quit_poll(quit: Arc<AtomicBool>, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            loop {
                Timer::after(Duration::from_millis(100)).await;
                if quit.load(Ordering::Relaxed) {
                    let _ = this.update(cx, |_, cx| cx.quit());
                    break;
                }
                if this
                    .update(cx, |this, cx| {
                        this.reload();
                        cx.notify();
                    })
                    .is_err()
                {
                    break;
                }
            }
        })
        .detach();
    }

    fn start_quit_poll(&self, quit: Arc<AtomicBool>, cx: &mut Context<Self>) {
        Self::quit_poll(quit, cx);
    }

    fn start_toast_poll(&self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            loop {
                Timer::after(Duration::from_secs(1)).await;
                if this
                    .update(cx, |this, cx| {
                        if let Some((_, _, at)) = &this.toast
                            && at.elapsed() > Duration::from_secs(4)
                        {
                            this.toast = None;
                            cx.notify();
                        }
                    })
                    .is_err()
                {
                    break;
                }
            }
        })
        .detach();
    }

    fn start_pings(&mut self, cx: &mut Context<Self>) {
        if self.ping_running {
            return;
        }
        let entries: Vec<(String, String, u16)> = self
            .state
            .entries()
            .into_iter()
            .map(|e| {
                (
                    Self::key(&e.group, &e.server.name),
                    e.server.address.clone(),
                    e.server.port,
                )
            })
            .collect();
        if entries.is_empty() {
            return;
        }
        self.ping_running = true;
        cx.spawn(async move |this, cx| {
            let results = cx
                .background_executor()
                .spawn(async move { ping_entries(entries) })
                .await;
            let _ = this.update(cx, |this, cx| {
                this.ping_running = false;
                this.tested_at = Some(Instant::now());
                for (key, latency) in results.ok {
                    this.failed.remove(&key);
                    this.latency.insert(key, latency);
                }
                for key in results.failed {
                    this.failed.insert(key);
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn toggle(&mut self, cx: &mut Context<Self>) {
        if self.busy.is_some() {
            return;
        }
        let running = self.running();
        self.busy = Some(if running {
            "Disconnecting…".into()
        } else {
            "Connecting…".into()
        });
        let dir = self.dir.clone();
        cx.spawn(async move |this, cx| {
            let args: Vec<&str> = if running { vec!["stop"] } else { vec!["start"] };
            let result = cx
                .background_executor()
                .spawn(async move { run_cli(&dir, &args) })
                .await;
            let _ = this.update(cx, |this, cx| {
                this.busy = None;
                match result {
                    Ok(_) => this.toast(if running { "Disconnected" } else { "Connected" }, false),
                    Err(e) => {
                        this.action_err = format!("{e:#}");
                        this.toast(format!("{e:#}"), true);
                    }
                }
                this.reload();
                cx.notify();
            });
        })
        .detach();
    }

    fn apply_selection(&mut self, group: &str, name: &str, cx: &mut Context<Self>) {
        let Some(entry) = self
            .state
            .entries()
            .into_iter()
            .find(|e| e.group == group && e.server.name == name)
        else {
            return;
        };
        self.state.select(&entry);
        if let Err(e) = self.state.save() {
            self.action_err = format!("save state: {e:#}");
            cx.notify();
            return;
        }
        self.page = Page::Home;
        if self.running() {
            self.busy = Some("Applying…".into());
            let dir = self.dir.clone();
            cx.spawn(async move |this, cx| {
                let result = cx
                    .background_executor()
                    .spawn(async move { run_cli(&dir, &["restart"]) })
                    .await;
                let _ = this.update(cx, |this, cx| {
                    this.busy = None;
                    match result {
                        Ok(_) => this.toast("Server applied", false),
                        Err(e) => {
                            this.action_err = format!("{e:#}");
                            this.toast(format!("{e:#}"), true);
                        }
                    }
                    this.reload();
                    cx.notify();
                });
            })
            .detach();
        } else {
            self.toast(format!("Selected {}", clean_name(name)), false);
        }
        cx.notify();
    }

    fn choose_fastest(&mut self, cx: &mut Context<Self>) {
        let best = self.fastest_overall();
        if let Some((group, name, _)) = best {
            self.apply_selection(&group, &name, cx);
        } else {
            self.toast("No server answered; testing again…", true);
            self.start_pings(cx);
        }
    }

    fn fastest_overall(&self) -> Option<(String, String, u128)> {
        self.state
            .entries()
            .into_iter()
            .filter_map(|e| {
                self.latency(&e.group, &e.server.name)
                    .map(|ms| (e.group, e.server.name, ms))
            })
            .min_by_key(|(_, _, ms)| *ms)
    }

    fn toast(&mut self, text: impl Into<String>, bad: bool) {
        self.toast = Some((text.into(), bad, Instant::now()));
    }

    // ---------------------------------------------------------------- UI

    fn render_home(&self, cx: &mut Context<Self>) -> AnyElement {
        let (status, sub, color) = self.status_text();
        let selection = self.selected();
        let entry = self.selected_entry();
        let flag = selection.and_then(|s| split_flag(&s.name).0);
        let (name, country) = match selection {
            Some(s) => {
                let (_, rest) = split_flag(&s.name);
                match rest.rsplit_once('|') {
                    Some((before, after))
                        if !before.trim().is_empty() && !after.trim().is_empty() =>
                    {
                        (before.trim().to_string(), after.trim().to_string())
                    }
                    _ => (rest, s.group.clone()),
                }
            }
            None => ("Choose a server".into(), String::new()),
        };
        let latency = entry
            .as_ref()
            .and_then(|e| self.latency(&e.group, &e.server.name));
        let auto = selection.map(|s| s.auto).unwrap_or(false);
        let switches = recent_switches(&self.dir);

        div()
            .id("home-scroll")
            .flex_1()
            .overflow_y_scroll()
            .flex()
            .flex_col()
            .child(self.hero(&status, &sub, color, cx))
            .child(
                div()
                    .px(px(10.))
                    .pb(px(10.))
                    .flex()
                    .flex_col()
                    .gap(px(8.))
                    .when(!self.action_err.is_empty(), |d| {
                        d.child(self.error_banner(cx))
                    })
                    .child(self.info_card(
                        flag.as_deref(),
                        &name,
                        &country,
                        latency,
                        auto,
                        &switches,
                        cx,
                    ))
                    .child(self.actions_row(cx)),
            )
            .into_any_element()
    }

    fn hero(&self, status: &str, sub: &str, color: Rgba, cx: &mut Context<Self>) -> AnyElement {
        div()
            .h(px(74.))
            .px(px(14.))
            .pt(px(8.))
            .pb(px(8.))
            .flex()
            .items_center()
            .gap(px(14.))
            .bg(linear_gradient(
                180.,
                linear_color_stop(rgba(0xea580c78), 0.),
                linear_color_stop(rgba(0x17181c00), 1.),
            ))
            .child(
                div()
                    .id("power")
                    .w(px(52.))
                    .h(px(52.))
                    .rounded_full()
                    .overflow_hidden()
                    .cursor_pointer()
                    .on_click(cx.listener(|this, _, _, cx| this.toggle(cx)))
                    .child(self.icon_image()),
            )
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap(px(2.))
                    .child(
                        div()
                            .text_size(px(17.))
                            .font_weight(FontWeight::BOLD)
                            .text_color(color)
                            .truncate()
                            .child(status.to_string()),
                    )
                    .child(
                        div()
                            .text_size(px(12.5))
                            .text_color(muted())
                            .truncate()
                            .child(sub.to_string()),
                    ),
            )
            .child(div().flex_1())
            .child(
                div()
                    .id("settings")
                    .w(px(24.))
                    .h(px(24.))
                    .rounded(px(4.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .hover(|d| d.bg(rgba(0xffffff0d)))
                    .on_click(cx.listener(|this, _, _, cx| {
                        open_folder(&this.dir);
                        cx.notify();
                    }))
                    .child(div().text_size(px(15.)).text_color(faint()).child("⚙")),
            )
            .into_any_element()
    }

    fn info_card(
        &self,
        flag: Option<&str>,
        name: &str,
        country: &str,
        latency: Option<u128>,
        auto: bool,
        switches: &[String],
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let selected = self.selected().is_some();
        let tun = self.cfg.tun.enabled;
        div()
            .rounded(px(10.))
            .bg(surface())
            .border_1()
            .border_color(line())
            .overflow_hidden()
            .flex()
            .flex_col()
            .child(
                div()
                    .id("server-card")
                    .h(px(56.))
                    .px(px(11.))
                    .flex()
                    .items_center()
                    .gap(px(11.))
                    .cursor_pointer()
                    .hover(|d| d.bg(rgba(0xffffff06)))
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.page = Page::Servers;
                        cx.notify();
                    }))
                    .child(self.flag_image(flag, 26.))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap(px(2.))
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .gap(px(6.))
                                    .child(
                                        div()
                                            .text_size(px(14.))
                                            .font_weight(FontWeight::BOLD)
                                            .text_color(if selected { ink() } else { muted() })
                                            .truncate()
                                            .child(name.to_string()),
                                    )
                                    .when(auto, |d| {
                                        d.child(
                                            div()
                                                .px(px(5.))
                                                .py(px(1.))
                                                .rounded(px(3.))
                                                .bg(rgba(0xea580c2e))
                                                .text_size(px(8.5))
                                                .font_weight(FontWeight::BOLD)
                                                .font_family(mono_font())
                                                .text_color(ember_ink())
                                                .child("AUTO"),
                                        )
                                    }),
                            )
                            .child(
                                div()
                                    .text_size(px(12.))
                                    .text_color(muted())
                                    .truncate()
                                    .child(country.to_string()),
                            ),
                    )
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap(px(6.))
                            .child(
                                div()
                                    .w(px(6.))
                                    .h(px(6.))
                                    .rounded_full()
                                    .bg(latency_color(latency)),
                            )
                            .child(
                                div()
                                    .text_size(px(11.))
                                    .font_family(mono_font())
                                    .text_color(ink())
                                    .child(match latency {
                                        Some(ms) => format!("{ms} ms"),
                                        None => "… ms".into(),
                                    }),
                            )
                            .child(div().text_size(px(13.)).text_color(faint()).child("›")),
                    ),
            )
            .child(div().h(px(1.)).w_full().bg(line()))
            .child(self.mode_row(tun))
            .child(div().h(px(1.)).w_full().bg(line()))
            .child(self.auto_row(auto, switches))
            .into_any_element()
    }

    fn mode_row(&self, tun: bool) -> AnyElement {
        let opt = |label: &str, active: bool, enabled: bool| {
            div()
                .flex_1()
                .h(px(28.))
                .rounded(px(7.))
                .bg(if active { raised() } else { transparent() })
                .flex()
                .items_center()
                .justify_center()
                .when(enabled, |d| d.cursor_pointer())
                .child(
                    div()
                        .text_size(px(12.))
                        .text_color(if active { ink() } else { muted() })
                        .child(label.to_string()),
                )
                .into_any_element()
        };
        div()
            .h(px(40.))
            .px(px(8.))
            .flex()
            .items_center()
            .gap(px(4.))
            .child(opt("Proxy", !tun, true))
            .child(opt("All Traffic", tun, false))
            .into_any_element()
    }

    fn auto_row(&self, auto: bool, switches: &[String]) -> AnyElement {
        let note = switches
            .first()
            .cloned()
            .unwrap_or_else(|| "None yet: the server hasn't stopped working".into());
        div()
            .px(px(11.))
            .py(px(6.))
            .flex()
            .flex_col()
            .gap(px(2.))
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(
                        div()
                            .text_size(px(9.5))
                            .font_weight(FontWeight::BOLD)
                            .text_color(muted())
                            .child("AUTO-SWITCH"),
                    )
                    .child(
                        div()
                            .w(px(32.))
                            .h(px(18.))
                            .rounded_full()
                            .bg(if auto { ember() } else { raised() })
                            .flex()
                            .items_center()
                            .child(
                                div()
                                    .ml(if auto { px(16.) } else { px(2.) })
                                    .w(px(14.))
                                    .h(px(14.))
                                    .rounded_full()
                                    .bg(if auto { rgb(0xffffff) } else { faint() }),
                            ),
                    ),
            )
            .child(
                div()
                    .text_size(px(11.5))
                    .text_color(muted())
                    .truncate()
                    .child(note),
            )
            .into_any_element()
    }

    fn actions_row(&self, cx: &mut Context<Self>) -> AnyElement {
        let addr = self
            .status
            .as_ref()
            .map(|s| s.socks.clone())
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| self.cfg.listen.socks.clone());
        let port = addr
            .rsplit_once(':')
            .map(|(_, p)| p.to_string())
            .unwrap_or_default();
        div()
            .h(px(36.))
            .flex()
            .items_center()
            .gap(px(6.))
            .child(
                div()
                    .id("fastest")
                    .flex_1()
                    .h_full()
                    .rounded(px(8.))
                    .border_1()
                    .border_color(rgba(0xffffff1a))
                    .flex()
                    .items_center()
                    .justify_center()
                    .gap(px(5.))
                    .cursor_pointer()
                    .hover(|d| d.bg(rgba(0xea580c18)))
                    .on_click(cx.listener(|this, _, _, cx| this.choose_fastest(cx)))
                    .child(div().text_size(px(12.)).text_color(ember_ink()).child("⚡"))
                    .child(
                        div()
                            .text_size(px(12.))
                            .text_color(ember_ink())
                            .child("Fastest Available"),
                    ),
            )
            .child(
                div()
                    .id("copy")
                    .w(px(82.))
                    .h_full()
                    .rounded(px(8.))
                    .border_1()
                    .border_color(rgba(0xffffff1a))
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .hover(|d| d.bg(rgba(0xffffff0a)))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        if let Err(e) = copy_text(&addr) {
                            this.action_err = format!("{e:#}");
                            this.toast("Couldn't copy", true);
                        } else {
                            this.toast(format!("Copied {addr}"), false);
                        }
                        cx.notify();
                    }))
                    .child(
                        div()
                            .text_size(px(11.))
                            .font_family(mono_font())
                            .text_color(ink())
                            .child(format!(":{port} ⧉")),
                    ),
            )
            .child(
                div()
                    .id("log")
                    .w(px(56.))
                    .h_full()
                    .rounded(px(8.))
                    .border_1()
                    .border_color(rgba(0xffffff1a))
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .hover(|d| d.bg(rgba(0xffffff0a)))
                    .on_click(cx.listener(|this, _, _, cx| {
                        open_text(&paths::log_path(&this.dir));
                        cx.notify();
                    }))
                    .child(div().text_size(px(12.)).text_color(ink()).child("Log")),
            )
            .into_any_element()
    }

    fn icon_image(&self) -> AnyElement {
        let state = if self.busy.is_some() {
            "waiting"
        } else if self.running() {
            "on"
        } else {
            "off"
        };
        if let Some(path) = ensure_asset(&self.assets, &format!("icons/{state}.png")) {
            img(ImageSource::from(path.as_path()))
                .size(px(52.))
                .into_any_element()
        } else {
            div()
                .w(px(52.))
                .h(px(52.))
                .rounded_full()
                .bg(ember())
                .into_any_element()
        }
    }

    fn flag_image(&self, flag: Option<&str>, size: f32) -> AnyElement {
        let name = flag
            .map(|f| f.to_ascii_lowercase())
            .unwrap_or_else(|| "globe".into());
        if let Some(path) = ensure_asset(&self.assets, &format!("flags/{name}.png")) {
            img(ImageSource::from(path.as_path()))
                .size(px(size))
                .rounded_full()
                .into_any_element()
        } else {
            flag_badge(flag, size)
        }
    }

    fn error_banner(&self, cx: &mut Context<Self>) -> AnyElement {
        div()
            .id("error")
            .rounded(px(7.))
            .border_1()
            .border_color(rgba(0xe0574f55))
            .bg(rgba(0xe0574f18))
            .px(px(10.))
            .py(px(8.))
            .flex()
            .items_center()
            .gap(px(8.))
            .cursor_pointer()
            .on_click(cx.listener(|this, _, _, cx| {
                open_text(&this.dir.join("tray.log"));
                cx.notify();
            }))
            .child(div().text_size(px(13.)).text_color(warn()).child("⚠"))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap(px(1.))
                    .child(
                        div()
                            .text_size(px(11.))
                            .text_color(warn())
                            .font_weight(FontWeight::MEDIUM)
                            .child("Last action failed"),
                    )
                    .child(
                        div()
                            .text_size(px(10.))
                            .text_color(muted())
                            .truncate()
                            .child(first_line(&self.action_err)),
                    ),
            )
            .child(div().text_size(px(10.)).text_color(ember()).child("Log ›"))
            .into_any_element()
    }

    fn render_servers(&self, cx: &mut Context<Self>) -> AnyElement {
        let (countries, dead, fastest) = self.country_rows();
        let testing = self.ping_running;
        let tested = self
            .tested_at
            .map(|at| format!("tested {} · ↻", ago(at)))
            .unwrap_or_else(|| "not tested · ↻".into());
        div()
            .flex_1()
            .flex()
            .flex_col()
            .child(
                div()
                    .px(px(14.))
                    .pt(px(8.))
                    .pb(px(6.))
                    .flex()
                    .items_center()
                    .gap(px(8.))
                    .child(
                        div()
                            .id("back")
                            .w(px(26.))
                            .h(px(26.))
                            .rounded(px(4.))
                            .flex()
                            .items_center()
                            .justify_center()
                            .cursor_pointer()
                            .hover(|d| d.bg(raised()))
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.page = Page::Home;
                                cx.notify();
                            }))
                            .child(div().text_size(px(16.)).text_color(muted()).child("‹")),
                    )
                    .child(
                        div()
                            .flex_1()
                            .text_size(px(13.5))
                            .font_weight(FontWeight::SEMIBOLD)
                            .child("Choose a Server"),
                    )
                    .child(
                        div()
                            .id("rescan")
                            .px(px(7.))
                            .py(px(3.))
                            .rounded(px(4.))
                            .cursor_pointer()
                            .hover(|d| d.bg(raised()))
                            .on_click(cx.listener(|this, _, _, cx| {
                                if !this.ping_running {
                                    this.start_pings(cx);
                                }
                                cx.notify();
                            }))
                            .child(div().text_size(px(11.)).text_color(ember()).child("↻")),
                    ),
            )
            .child(
                div()
                    .px(px(14.))
                    .pb(px(8.))
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(
                        div()
                            .text_size(px(10.))
                            .text_color(faint())
                            .child("Fastest first · working only"),
                    )
                    .child(
                        div()
                            .text_size(px(10.))
                            .text_color(if testing { warn() } else { muted() })
                            .child(if testing { "testing…".into() } else { tested }),
                    ),
            )
            .child(
                div()
                    .id("servers-scroll")
                    .flex_1()
                    .overflow_y_scroll()
                    .px(px(10.))
                    .pb(px(10.))
                    .flex()
                    .flex_col()
                    .gap(px(4.))
                    .when_some(fastest, |d, f| d.child(self.fastest_card(&f, cx)))
                    .children(countries.into_iter().map(|c| self.country_row(c, cx)))
                    .when(!dead.is_empty(), |d| {
                        d.child(
                            div()
                                .px(px(6.))
                                .pt(px(6.))
                                .text_size(px(10.))
                                .text_color(faint())
                                .child(format!("Not responding: {}", dead.join(", "))),
                        )
                    }),
            )
            .into_any_element()
    }

    fn fastest_card(&self, f: &CountryRow, cx: &mut Context<Self>) -> AnyElement {
        let group = f.best_group.clone().unwrap_or_default();
        let name = f.best_name.clone().unwrap_or_default();
        div()
            .id("fastest-card")
            .rounded(px(9.))
            .bg(ember())
            .px(px(11.))
            .py(px(9.))
            .flex()
            .items_center()
            .gap(px(9.))
            .cursor_pointer()
            .on_click(cx.listener(move |this, _, _, cx| this.apply_selection(&group, &name, cx)))
            .child(
                div()
                    .w(px(26.))
                    .h(px(26.))
                    .rounded_full()
                    .border_1()
                    .border_color(rgba(0xffffff55))
                    .flex()
                    .items_center()
                    .justify_center()
                    .child(
                        div()
                            .text_size(px(13.))
                            .text_color(rgb(0x1b0d05))
                            .child("⚡"),
                    ),
            )
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap(px(1.))
                    .child(
                        div()
                            .text_size(px(12.5))
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(rgb(0x1b0d05))
                            .truncate()
                            .child(format!(
                                "{}{}",
                                if f.flag.is_empty() {
                                    String::new()
                                } else {
                                    format!("{} · ", f.name)
                                },
                                f.best_label
                            )),
                    )
                    .child(
                        div()
                            .text_size(px(10.))
                            .text_color(rgba(0x1b0d05aa))
                            .child("Fastest Available"),
                    ),
            )
            .child(self.flag_image(
                if f.flag.is_empty() {
                    None
                } else {
                    Some(&f.flag)
                },
                15.,
            ))
            .child(
                div()
                    .text_size(px(11.))
                    .font_family(mono_font())
                    .text_color(rgb(0x1b0d05))
                    .child(
                        f.best_ms
                            .map(|ms| format!("{ms} ms"))
                            .unwrap_or_else(|| "—".into()),
                    ),
            )
            .into_any_element()
    }

    fn country_row(&self, c: CountryRow, cx: &mut Context<Self>) -> AnyElement {
        let flag = c.flag.clone();
        let name = c.name.clone();
        let group = c
            .best_group
            .clone()
            .or_else(|| c.servers.first().map(|s| s.group.clone()))
            .unwrap_or_default();
        let server = c
            .best_name
            .clone()
            .or_else(|| c.servers.first().map(|s| s.name.clone()))
            .unwrap_or_default();
        let selected = c.selected;
        let avail = if c.working > 0 {
            format!("{}/{}", c.working, c.servers.len())
        } else if c.tested == c.servers.len() {
            "0/".to_string() + &c.servers.len().to_string()
        } else {
            c.servers.len().to_string()
        };
        div()
            .id(ElementId::Name(format!("country-{name}").into()))
            .rounded(px(8.))
            .bg(if selected {
                ember_soft()
            } else {
                transparent()
            })
            .px(px(8.))
            .py(px(7.))
            .flex()
            .items_center()
            .gap(px(9.))
            .cursor_pointer()
            .hover(|d| d.bg(raised()))
            .on_click(cx.listener(move |this, _, _, cx| this.apply_selection(&group, &server, cx)))
            .child(self.flag_image(if flag.is_empty() { None } else { Some(&flag) }, 22.))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .text_size(px(12.))
                    .text_color(if selected { ember() } else { ink() })
                    .truncate()
                    .child(name),
            )
            .child(
                div()
                    .text_size(px(9.5))
                    .text_color(faint())
                    .font_family(mono_font())
                    .child(avail),
            )
            .child(
                div()
                    .w(px(64.))
                    .flex()
                    .justify_end()
                    .text_size(px(10.5))
                    .font_family(mono_font())
                    .text_color(latency_color(c.best_ms))
                    .child(match c.best_ms {
                        Some(ms) => format!("{ms} ms"),
                        None => "—".into(),
                    }),
            )
            .into_any_element()
    }

    fn reposition(&self, window: &Window) {
        let origin = panel_origin(self.monitor, self.anchor, self.page.height());
        let scale = window.scale_factor();
        let x = (f32::from(origin.x) * scale).round() as i32;
        let y = (f32::from(origin.y) * scale).round() as i32;
        let pid = std::process::id();
        std::thread::spawn(move || {
            for _ in 0..20 {
                if move_panel_window(pid, x, y) {
                    std::thread::sleep(Duration::from_millis(160));
                    move_panel_window(pid, x, y);
                    return;
                }
                std::thread::sleep(Duration::from_millis(80));
            }
        });
    }

    fn status_text(&self) -> (String, String, Rgba) {
        if let Some(busy) = &self.busy {
            return (busy.clone(), String::new(), warn());
        }
        match &self.status {
            Some(st) if st.state == "waiting" => ("Waiting".into(), st.waiting.clone(), warn()),
            Some(st) => (
                "Connected".into(),
                format!("for {}", since(st.started)),
                ember_ink(),
            ),
            None => (
                "Disconnected".into(),
                "Not protecting any traffic".into(),
                ink(),
            ),
        }
    }

    fn country_rows(&self) -> (Vec<CountryRow>, Vec<String>, Option<CountryRow>) {
        let groups = self.groups();
        let countries: Vec<Country> = match by_country(&groups) {
            Some((mut cs, other)) => {
                if !other.is_empty() {
                    cs.push(Country {
                        flag: String::new(),
                        name: "Other".into(),
                        servers: other,
                    });
                }
                cs
            }
            None => groups
                .iter()
                .map(|g| Country {
                    flag: String::new(),
                    name: g.name.clone(),
                    servers: g
                        .servers
                        .iter()
                        .map(|name| ServerRef {
                            group: g.name.clone(),
                            name: name.clone(),
                            label: clean_name(name),
                        })
                        .collect(),
                })
                .collect(),
        };
        let sel = self.selected();
        let mut ok = Vec::new();
        let mut dead = Vec::new();
        for c in countries {
            let mut row = CountryRow {
                flag: c.flag.clone(),
                name: c.name.clone(),
                servers: c.servers.clone(),
                selected: false,
                tested: 0,
                working: 0,
                best_ms: None,
                best_group: None,
                best_name: None,
                best_label: String::new(),
            };
            for s in &c.servers {
                if sel
                    .map(|x| x.group == s.group && x.name == s.name)
                    .unwrap_or(false)
                {
                    row.selected = true;
                }
                if let Some(ms) = self.latency(&s.group, &s.name) {
                    row.tested += 1;
                    row.working += 1;
                    if row.best_ms.map(|b| ms < b).unwrap_or(true) {
                        row.best_ms = Some(ms);
                        row.best_group = Some(s.group.clone());
                        row.best_name = Some(s.name.clone());
                        row.best_label = s.label.clone();
                    }
                } else if self.failed.contains(&Self::key(&s.group, &s.name)) {
                    row.tested += 1;
                }
            }
            if row.tested == row.servers.len() && row.working == 0 {
                dead.push(row.name.clone());
            } else {
                ok.push(row);
            }
        }
        ok.sort_by(|a, b| match (a.best_ms, b.best_ms) {
            (Some(x), Some(y)) => x.cmp(&y),
            (Some(_), None) => std::cmp::Ordering::Less,
            (None, Some(_)) => std::cmp::Ordering::Greater,
            (None, None) => a.name.cmp(&b.name),
        });
        let fastest = ok
            .iter()
            .find(|c| c.best_ms.is_some() && c.working > 0)
            .cloned();
        (ok, dead, fastest)
    }
}

#[derive(Clone)]
struct CountryRow {
    flag: String,
    name: String,
    servers: Vec<ServerRef>,
    selected: bool,
    tested: usize,
    working: usize,
    best_ms: Option<u128>,
    best_group: Option<String>,
    best_name: Option<String>,
    best_label: String,
}

impl Render for Panel {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if self.rendered_page != Some(self.page) {
            self.rendered_page = Some(self.page);
            window.resize(size(px(WIDTH), px(self.page.height())));
            self.reposition(window);
        }
        let body = match self.page {
            Page::Home => self.render_home(cx),
            Page::Servers => self.render_servers(cx),
        };
        div()
            .relative()
            .size_full()
            .rounded(px(10.))
            .overflow_hidden()
            .bg(bg())
            .border_1()
            .border_color(rgba(0xffffff16))
            .text_color(ink())
            .font_family(ui_font())
            .flex()
            .flex_col()
            .child(
                div()
                    .h(px(2.))
                    .w_full()
                    .bg(if self.running() { ember() } else { line() }),
            )
            .child(body)
    }
}

// ---------------------------------------------------------------- helpers

fn ensure_asset(dir: &Path, rel: &str) -> Option<PathBuf> {
    let file = TRAY_ASSETS.get_file(rel)?;
    let out = dir.join(rel);
    if !out.is_file() {
        if let Some(parent) = out.parent() {
            std::fs::create_dir_all(parent).ok()?;
        }
        paths::write_atomic(&out, file.contents(), 0o644).ok()?;
    }
    Some(out)
}

fn flag_badge(flag: Option<&str>, size: f32) -> AnyElement {
    div()
        .w(px(size))
        .h(px(size))
        .rounded_full()
        .bg(raised())
        .border_1()
        .border_color(line())
        .flex()
        .items_center()
        .justify_center()
        .child(
            div()
                .text_size(px(size - 12.))
                .font_family(mono_font())
                .text_color(muted())
                .child(flag.unwrap_or("··").to_string()),
        )
        .into_any_element()
}

fn latency_color(ms: Option<u128>) -> Rgba {
    match ms {
        Some(0..=80) => good(),
        Some(81..=200) => warn(),
        Some(_) => bad(),
        None => faint(),
    }
}

fn since(started: Option<chrono::DateTime<chrono::Utc>>) -> String {
    let Some(t) = started else {
        return "a moment".into();
    };
    let secs = (chrono::Utc::now() - t).num_seconds().max(0);
    if secs < 60 {
        format!("{secs} s")
    } else if secs < 3600 {
        format!("{} min", secs / 60)
    } else {
        format!("{} h {} min", secs / 3600, (secs % 3600) / 60)
    }
}

fn ago(at: Instant) -> String {
    let d = at.elapsed();
    if d < Duration::from_secs(60) {
        "just now".into()
    } else {
        format!("{} min ago", d.as_secs() / 60)
    }
}

fn first_line(s: &str) -> String {
    s.trim().lines().next().unwrap_or("").to_string()
}

fn recent_switches(dir: &Path) -> Vec<String> {
    let Ok(text) = std::fs::read_to_string(paths::log_path(dir)) else {
        return Vec::new();
    };
    text.lines()
        .filter(|l| l.contains("auto-switch:"))
        .rev()
        .take(2)
        .map(|l| {
            let l = l.trim();
            if l.len() > 110 {
                format!("{}…", &l[..110])
            } else {
                l.to_string()
            }
        })
        .collect()
}

struct PingResults {
    ok: Vec<(String, u128)>,
    failed: Vec<String>,
}

fn ping_entries(entries: Vec<(String, String, u16)>) -> PingResults {
    let mut ok = Vec::new();
    let mut failed = Vec::new();
    std::thread::scope(|scope| {
        let handles: Vec<_> = entries
            .into_iter()
            .map(|(key, host, port)| {
                scope.spawn(move || {
                    let target = if host.contains(':') && !host.starts_with('[') {
                        format!("[{host}]:{port}")
                    } else {
                        format!("{host}:{port}")
                    };
                    let addrs: Vec<_> = std::net::ToSocketAddrs::to_socket_addrs(&target)
                        .ok()
                        .into_iter()
                        .flatten()
                        .collect();
                    let mut best: Option<u128> = None;
                    for addr in addrs {
                        let t = Instant::now();
                        if std::net::TcpStream::connect_timeout(&addr, Duration::from_millis(1600))
                            .is_ok()
                        {
                            let ms = t.elapsed().as_millis();
                            best = Some(best.map_or(ms, |b| b.min(ms)));
                        }
                    }
                    (key, best)
                })
            })
            .collect();
        for handle in handles {
            match handle.join() {
                Ok((key, Some(ms))) => ok.push((key, ms)),
                Ok((key, None)) => failed.push(key),
                Err(_) => {}
            }
        }
    });
    PingResults { ok, failed }
}

fn run_cli(dir: &Path, args: &[&str]) -> anyhow::Result<String> {
    let bin = cli_bin();
    let out = Command::new(bin)
        .arg("--dir")
        .arg(dir)
        .args(args)
        .output()
        .map_err(|e| anyhow::anyhow!("run proxy-router {}: {e}", args.join(" ")))?;
    let stdout = String::from_utf8_lossy(&out.stdout).to_string();
    let stderr = String::from_utf8_lossy(&out.stderr).to_string();
    if !out.status.success() {
        let msg = if stderr.trim().is_empty() {
            stdout
        } else {
            stderr
        };
        anyhow::bail!("{}", msg.trim());
    }
    Ok(format!("{stdout}{stderr}"))
}

fn cli_bin() -> PathBuf {
    if let Some(p) = std::env::var_os("PROXY_ROUTER_BIN") {
        return PathBuf::from(p);
    }
    if let Ok(exe) = std::env::current_exe()
        && let Some(dir) = exe.parent()
    {
        let sibling = dir.join("proxy-router");
        if sibling.is_file() {
            return sibling;
        }
    }
    PathBuf::from("proxy-router")
}

fn copy_text(s: &str) -> anyhow::Result<()> {
    let mut candidates: Vec<(&str, Vec<&str>)> = Vec::new();
    if std::env::var_os("WAYLAND_DISPLAY").is_some() {
        candidates.push(("wl-copy", vec![]));
    }
    if std::env::var_os("DISPLAY").is_some() {
        candidates.push(("xclip", vec!["-selection", "clipboard"]));
        candidates.push(("xsel", vec!["--clipboard", "--input"]));
    }
    for (prog, args) in candidates {
        if !on_path(prog) {
            continue;
        }
        let mut child = Command::new(prog)
            .args(&args)
            .stdin(std::process::Stdio::piped())
            .stdout(std::process::Stdio::null())
            .stderr(std::process::Stdio::null())
            .spawn()?;
        if let Some(stdin) = child.stdin.as_mut() {
            stdin.write_all(s.as_bytes())?;
        }
        if child.wait()?.success() {
            return Ok(());
        }
    }
    for q in ["qdbus6", "qdbus"] {
        if !on_path(q) {
            continue;
        }
        if Command::new(q)
            .args([
                "org.kde.klipper",
                "/klipper",
                "org.kde.klipper.klipper.setClipboardContents",
                s,
            ])
            .status()
            .map(|s| s.success())
            .unwrap_or(false)
        {
            return Ok(());
        }
    }
    anyhow::bail!("no clipboard tool: install wl-clipboard or xclip")
}

fn on_path(prog: &str) -> bool {
    std::env::var_os("PATH")
        .map(|p| std::env::split_paths(&p).any(|d| d.join(prog).is_file()))
        .unwrap_or(false)
}

fn open_text(path: &Path) {
    let _ = Command::new("xdg-open").arg(path).spawn();
}

fn open_folder(dir: &Path) {
    let _ = Command::new("xdg-open").arg(dir).spawn();
}

// ---------------------------------------------------------------- startup

struct Args {
    dir: Option<PathBuf>,
    anchor: Option<Point<gpui::Pixels>>,
}

fn parse_args() -> Args {
    let mut dir = None;
    let mut anchor = None;
    let mut it = std::env::args().skip(1);
    while let Some(arg) = it.next() {
        match arg.as_str() {
            "--dir" => dir = it.next().map(PathBuf::from),
            "--anchor" => {
                if let Some(v) = it.next()
                    && let Some((x, y)) = v.split_once(',')
                    && let (Ok(x), Ok(y)) = (x.parse::<f32>(), y.parse::<f32>())
                {
                    anchor = Some(point(px(x), px(y)));
                }
            }
            _ => {}
        }
    }
    Args { dir, anchor }
}

fn panel_origin(
    monitor: Bounds<gpui::Pixels>,
    anchor: Point<gpui::Pixels>,
    height: f32,
) -> Point<gpui::Pixels> {
    let mx = f32::from(monitor.origin.x);
    let my = f32::from(monitor.origin.y);
    let mw = f32::from(monitor.size.width);
    let mh = f32::from(monitor.size.height);
    let ax = f32::from(anchor.x);
    let ay = f32::from(anchor.y);
    let mut x = ax - WIDTH / 2.;
    let mut y = ay - TRAY_GAP - height;
    if ay <= my + EDGE {
        y = ay + TRAY_GAP;
    } else if ax <= mx + EDGE {
        x = ax + TRAY_GAP;
        y = ay - height / 2.;
    } else if ax >= mx + mw - EDGE {
        x = ax - TRAY_GAP - WIDTH;
        y = ay - height / 2.;
    }
    let x = x.clamp(mx + MARGIN, (mx + mw - WIDTH - MARGIN).max(mx + MARGIN));
    let y = y.clamp(my + MARGIN, (my + mh - height - MARGIN).max(my + MARGIN));
    point(px(x), px(y))
}

fn panel_geometry(
    cx: &App,
    anchor: Option<Point<gpui::Pixels>>,
    height: f32,
) -> (
    Bounds<gpui::Pixels>,
    Point<gpui::Pixels>,
    Bounds<gpui::Pixels>,
) {
    let displays = cx.displays();
    let anchor = anchor.unwrap_or_else(|| {
        cx.primary_display()
            .map(|d| d.bounds().center())
            .unwrap_or_else(|| point(px(600.), px(400.)))
    });
    let primary = cx.primary_display();
    let monitor = displays
        .iter()
        .find(|d| d.bounds().contains(&anchor))
        .or_else(|| primary.as_ref())
        .map(|d| d.bounds())
        .unwrap_or_else(|| Bounds::new(point(px(0.), px(0.)), size(px(1920.), px(1080.))));
    let origin = panel_origin(monitor, anchor, height);
    (
        Bounds::new(origin, size(px(WIDTH), px(height))),
        anchor,
        monitor,
    )
}

fn panel_socket(dir: &Path) -> PathBuf {
    dir.join("panel.sock")
}

fn send_quit(dir: &Path) {
    if let Ok(mut s) = UnixStream::connect(panel_socket(dir)) {
        let _ = s.write_all(b"quit");
    }
}

fn acquire(dir: &Path) -> anyhow::Result<(PanelGuard, UnixListener)> {
    let lock_path = dir.join("panel.sock.lock");
    let lock = std::fs::OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .mode(0o600)
        .open(&lock_path)?;
    let rc = unsafe { libc::flock(lock.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
    if rc != 0 {
        send_quit(dir);
        for _ in 0..30 {
            std::thread::sleep(Duration::from_millis(50));
            let rc = unsafe { libc::flock(lock.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
            if rc == 0 {
                break;
            }
        }
        let rc = unsafe { libc::flock(lock.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
        if rc != 0 {
            anyhow::bail!("another panel is running but isn't answering");
        }
    }
    let sock = panel_socket(dir);
    let _ = std::fs::remove_file(&sock);
    let listener = UnixListener::bind(&sock)?;
    use std::os::unix::fs::PermissionsExt;
    let _ = std::fs::set_permissions(&sock, std::fs::Permissions::from_mode(0o600));
    Ok((PanelGuard { sock, _lock: lock }, listener))
}

/// Moves this process's X11 popover after the WM has mapped it. KWin
/// ignores the requested position for notification windows, while the Go
/// panel explicitly repositions after Show for the same reason.
fn move_panel_window(pid: u32, x: i32, y: i32) -> bool {
    use x11rb::connection::Connection;
    use x11rb::protocol::xproto::{AtomEnum, ConfigureWindowAux, ConnectionExt};

    let Ok((conn, screen_num)) = x11rb::connect(None) else {
        return false;
    };
    let root = conn.setup().roots[screen_num].root;
    let Ok(pid_atom) = conn.intern_atom(false, b"_NET_WM_PID") else {
        return false;
    };
    let Ok(pid_atom) = pid_atom.reply() else {
        return false;
    };
    let Ok(cookie) = conn.query_tree(root) else {
        return false;
    };
    let Ok(tree) = cookie.reply() else {
        return false;
    };
    let mut moved = false;
    for win in tree.children {
        let Ok(cookie) = conn.get_property(false, win, pid_atom.atom, AtomEnum::CARDINAL, 0, 1)
        else {
            continue;
        };
        let Ok(prop) = cookie.reply() else {
            continue;
        };
        let Some(mut values) = prop.value32() else {
            continue;
        };
        if values.next() != Some(pid) {
            continue;
        }
        if conn
            .configure_window(win, &ConfigureWindowAux::new().x(x).y(y))
            .is_ok()
        {
            let _ = conn.flush();
            moved = true;
        }
    }
    moved
}

fn main() {
    // A Wayland window cannot be positioned by the application; use
    // XWayland when it is available, like the Go panel does.
    if std::env::var_os("DISPLAY").is_some() {
        unsafe {
            std::env::remove_var("WAYLAND_DISPLAY");
        }
    }
    let args = parse_args();
    let dir = paths::resolve_dir(args.dir.as_deref()).expect("config directory");
    let _ = paths::init_files(&dir, false);
    let (guard, listener) = acquire(&dir).unwrap_or_else(|e| {
        eprintln!("panel: {e:#}");
        std::process::exit(1);
    });
    let quit = Arc::new(AtomicBool::new(false));
    let active = Arc::new(AtomicBool::new(true));
    let q = quit.clone();
    std::thread::spawn(move || {
        for stream in listener.incoming().flatten() {
            let mut buf = String::new();
            let mut s = stream;
            let _ = s.read_to_string(&mut buf);
            if buf.trim() == "quit" {
                q.store(true, Ordering::Relaxed);
                break;
            }
        }
    });

    let bounds = {
        // Open after the app exists so displays are known; compute in the
        // closure and store for WindowOptions.
        let anchor = args.anchor;
        let dir = dir.clone();
        let quit = quit.clone();
        let active = active.clone();
        move |cx: &mut App| {
            let (bounds, point_anchor, monitor) = panel_geometry(cx, anchor, HOME_HEIGHT);
            let panel_dir = dir.clone();
            let panel_active = active.clone();
            let panel_quit = quit.clone();
            let handle = cx
                .open_window(
                    WindowOptions {
                        window_bounds: Some(WindowBounds::Windowed(bounds)),
                        titlebar: None,
                        kind: WindowKind::Floating,
                        focus: true,
                        show: true,
                        is_resizable: false,
                        is_movable: false,
                        is_minimizable: false,
                        window_background: WindowBackgroundAppearance::Transparent,
                        window_decorations: Some(WindowDecorations::Client),
                        app_id: Some("io.github.knocking4thcylinder.proxy-router.panel".into()),
                        ..Default::default()
                    },
                    move |window, cx| {
                        let panel = cx.new(|cx| {
                            Panel::new(
                                cx,
                                panel_dir,
                                panel_active,
                                panel_quit,
                                point_anchor,
                                monitor,
                                guard,
                            )
                        });
                        panel.update(cx, |panel, cx| panel.install(window, cx));
                        let scale = window.scale_factor();
                        let x = (f32::from(bounds.origin.x) * scale).round() as i32;
                        let y = (f32::from(bounds.origin.y) * scale).round() as i32;
                        let pid = std::process::id();
                        std::thread::spawn(move || {
                            for _ in 0..20 {
                                if move_panel_window(pid, x, y) {
                                    // The WM may place it again after the
                                    // first configure; repeat when settled.
                                    std::thread::sleep(Duration::from_millis(200));
                                    move_panel_window(pid, x, y);
                                    return;
                                }
                                std::thread::sleep(Duration::from_millis(100));
                            }
                        });
                        panel
                    },
                )
                .expect("open panel window");
            handle
        }
    };

    Application::new().run(|cx: &mut App| {
        cx.bind_keys([KeyBinding::new("escape", ClosePanel, None)]);
        cx.on_action(|_: &ClosePanel, cx| cx.quit());
        bounds(cx);
        cx.activate(true);
    });
}
