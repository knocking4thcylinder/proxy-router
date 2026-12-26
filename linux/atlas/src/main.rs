mod badges;
mod demo;
mod input;
mod map;
mod model;
mod picker;
mod quit_shortcut;
mod rules;
mod settings;
mod subscriptions;
mod view;

use gpui::{prelude::*, *};
use model::*;
use serde_json::Value;
use std::{
    collections::HashSet,
    io::{self, BufRead},
    thread,
};

#[derive(Clone, Copy, PartialEq)]
enum Page {
    Home,
    Servers,
    Settings,
    Add,
    Destination,
    Subscriptions,
    AddSubscription,
    RemoveSubscription,
    Files,
    Editor,
    Match,
    Delete,
    Domains,
    Groups,
    Group,
    GroupRoute,
    ConfirmGroup,
    Ungroup,
    Install,
}
struct Atlas {
    state: State,
    page: Page,
    picker: picker::Picker,
    draft: rules::Draft,
    catalog: rules::Catalog,
    icons: badges::DesktopIcons,
    settings: settings::Settings,
    quit_shortcut: Option<quit_shortcut::QuitShortcut>,
    pending_page: Page,
    collapsed: HashSet<String>,
    preview: Option<Target>,
    focus: FocusHandle,
    field_focused: bool,
    fields: [FocusHandle; 6],
    rendered: Option<Page>,
    placement: Option<(Bounds<Pixels>, Point<Pixels>)>,
    close_when_idle: bool,
    input: input::Input,
    dismiss: Option<Task<()>>,
    menu_open: bool,
    demo: bool,
    pending: bool,
    error: String,
}

impl Atlas {
    fn action(&mut self, request: Value, cx: &mut Context<Self>) {
        if self.pending
            || self.state.busy
                && matches!(
                    request["Action"].as_str(),
                    Some(
                        "power"
                            | "mode"
                            | "subAdd"
                            | "subUpdate"
                            | "subUpdateAll"
                            | "subRemove"
                            | "select"
                            | "default"
                            | "ping"
                            | "fastest"
                            | "restart"
                            | "update"
                            | "experimental"
                            | "auto"
                    )
                )
        {
            return;
        }
        self.error.clear();
        self.pending_page = self.page;
        self.preview = None;
        if self.demo {
            match self.simulate(&request) {
                Ok(value) => self.complete(request["Action"].as_str().unwrap(), value, cx),
                Err(message) => self.error = message,
            }
        } else {
            let line = request.to_string();
            // The parent reads requests with a 64 KiB line scanner.
            if line.len() >= 64 * 1024 {
                self.error = "Input is too long. Shorten it and try again.".into();
            } else {
                self.pending = true;
                println!("{line}");
            }
        }
        cx.notify();
    }

    fn complete(&mut self, action: &str, result: Value, cx: &mut Context<Self>) {
        match action {
            "catalog" | "apps" | "commands" => {
                if let Err(err) = self.catalog.load(action, result) {
                    self.error = err.to_string()
                }
            }
            "quitTray" => cx.quit(),
            "check" => self.settings.update = result.as_str().map(str::to_owned),
            _ if self.page != self.pending_page => return,
            "validate" => match serde_json::from_value(result) {
                Ok(rule) => self.validated(rule, cx),
                Err(err) => self.error = err.to_string(),
            },
            "subAdd" | "subRemove" => self.page = Page::Subscriptions,
            "update" => {
                self.page = Page::Settings;
                self.settings.update = None;
            }
            "save" | "section" | "sectionTarget" | "delete" => {
                self.collapsed.remove(self.draft.section.trim());
                self.page = Page::Home;
            }
            "power" | "select" | "default" | "fastest" => self.page = Page::Home,
            _ => {}
        }
    }

    fn receive(&mut self, line: &str, window: &mut Window, cx: &mut Context<Self>) {
        let Ok(msg) = serde_json::from_str::<Value>(line) else {
            cx.quit();
            return;
        };
        let serial = msg["Serial"]
            .as_u64()
            .filter(|_| matches!(msg["Command"].as_str(), Some("toggle" | "show")));
        match msg["Command"].as_str() {
            Some("toggle") if !self.menu_open => self.dismiss_when_idle(cx),
            Some("show" | "toggle") => {
                if self.menu_open {
                    window.set_input_region(None);
                    self.menu_open = false;
                }
                self.dismiss = None;
                self.close_when_idle = false;
                window.activate_window();
                self.focus_page(window, cx);
            }
            // Removing the Wayland surface while Plasma owns the menu
            // also dismisses the menu. Keep the surface mapped but clear
            // its contents until the root menu releases its grab.
            Some("menu-open") => {
                // A transparent surface still intercepts clicks over the menu.
                window.set_input_region(Some(&[]));
                self.menu_open = true;
                self.close_when_idle = false;
                // Recover if Plasma restarts before closing the root menu.
                self.schedule_menu_close(60_000, window, cx);
            }
            Some("menu-close") if self.menu_open => {
                // Open Panel may arrive just after the menu closes.
                self.schedule_menu_close(180, window, cx);
            }
            Some("menu-close") => return,
            Some("quit") => cx.quit(),
            Some("icons") => self.icons.load(&msg["Icons"]),
            Some("done") => {
                self.pending = false;
                if msg["Busy"].as_bool() == Some(true) {
                    self.state.busy = true;
                }
                self.error = msg["Error"].as_str().unwrap_or_default().into();
                if self.error.is_empty() {
                    self.complete(
                        msg["Action"].as_str().unwrap_or_default(),
                        msg["Result"].clone(),
                        cx,
                    );
                }
            }
            _ => match serde_json::from_value(msg) {
                Ok(s) => self.state = s,
                Err(err) => self.error = err.to_string(),
            },
        }
        if let Some(serial) = serial {
            println!("{}", serde_json::json!({"Ack":serial}));
        }
        if self.close_when_idle && !self.pending && !self.state.busy {
            cx.quit()
        }
        cx.notify();
    }
    fn dismiss_when_idle(&mut self, cx: &mut Context<Self>) {
        if self.pending || self.state.busy {
            self.close_when_idle = true;
        } else {
            cx.quit()
        }
    }
    fn dismiss_after_blur(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
        outside_click: bool,
    ) {
        self.dismiss = Some(cx.spawn_in(window, async move |this, cx| {
            cx.background_executor()
                .timer(std::time::Duration::from_millis(250))
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if !this.menu_open && (outside_click || !window.is_window_active()) {
                    this.dismiss_when_idle(cx);
                }
            });
        }));
    }

    fn schedule_menu_close(&mut self, ms: u64, window: &mut Window, cx: &mut Context<Self>) {
        self.dismiss = Some(cx.spawn_in(window, async move |this, cx| {
            cx.background_executor()
                .timer(std::time::Duration::from_millis(ms))
                .await;
            let _ = this.update_in(cx, |this, _, cx| {
                if this.menu_open {
                    this.dismiss_when_idle(cx)
                }
            });
        }));
    }
}

// StatusNotifierItem sends device coordinates. GPUI describes the X screen
// in logical pixels, even before a window exists to report its scale.
fn x11_anchor(pos: Point<Pixels>, cx: &App) -> Option<Point<Pixels>> {
    use x11rb::connection::Connection;
    let (conn, index) = x11rb::connect(None).ok()?;
    let screen = conn.setup().roots.get(index)?;
    let display = cx.displays().get(index)?.bounds();
    let scale = f32::from(display.size.width) / f32::from(screen.width_in_pixels);
    Some(point(pos.x * scale, pos.y * scale))
}

// An auto-hidden Plasma panel reserves no work area. Position relative to
// the clicked icon and leave room for the bar to slide back underneath.
// Bound the estimate for clicks near the screen edge and side-mounted trays.
fn tray_inset(distance: Pixels) -> Pixels {
    (distance * 2. + px(4.)).clamp(px(36.), px(128.))
}

// Position the complete panel again for every X11 page change. GPUI
// resizes the window around its top-left, including above a bottom bar.
fn position(screen: Bounds<Pixels>, pos: Point<Pixels>, height: Pixels) -> (Point<Pixels>, bool) {
    let left = pos.x - screen.left();
    let right = screen.right() - pos.x;
    let above = pos.y - screen.top();
    let below = screen.bottom() - pos.y;
    let side = left.min(right) < px(80.) && above.min(below) > px(80.);
    let x = if !side {
        pos.x - px(170.)
    } else if left < right {
        screen.left() + tray_inset(left)
    } else {
        screen.right() - tray_inset(right) - px(340.)
    };
    let top = above <= below;
    let y = if side {
        pos.y - height * 0.5
    } else if top {
        screen.top() + tray_inset(above)
    } else {
        screen.bottom() - tray_inset(below) - height
    };
    (
        point(
            x.clamp(
                screen.left(),
                (screen.right() - px(340.)).max(screen.left()),
            ),
            y.clamp(screen.top(), (screen.bottom() - height).max(screen.top())),
        ),
        top,
    )
}

// An override-redirect popup has no window-manager activation cycle.
// Clicking the previously active X11 client need not emit a FocusOut.
// Observe button presses only while this popup is alive, without grabbing
// the pointer or suppressing the click in the target application.
fn watch_x11_dismiss(xid: u32, outside: async_channel::Sender<()>) -> anyhow::Result<()> {
    use x11rb::{
        connection::Connection,
        protocol::{
            Event,
            xinput::{ConnectionExt as _, EventMask, XIEventMask},
            xproto::ConnectionExt as _,
        },
    };
    let (conn, index) = x11rb::connect(None)?;
    let root = conn.setup().roots[index].root;
    conn.xinput_xi_query_version(2, 1)?.reply()?;
    conn.xinput_xi_select_events(
        root,
        &[EventMask {
            deviceid: 1, // XIAllMasterDevices
            mask: vec![XIEventMask::RAW_BUTTON_PRESS],
        }],
    )?
    .check()?;
    while !outside.is_closed() {
        if let Event::XinputRawButtonPress(event) = conn.wait_for_event()?
            && event.detail <= 3
            && conn.query_pointer(root)?.reply()?.child != xid
        {
            let _ = outside.try_send(());
        }
    }
    Ok(())
}

// Use one checked request for size and position. A separate, unchecked
// connection can close before the X server processes a move.
fn place_x11(window: &Window, bounds: Bounds<Pixels>, activate: bool) -> anyhow::Result<u32> {
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use x11rb::protocol::xproto::{ConfigureWindowAux, ConnectionExt, InputFocus};
    let handle = HasWindowHandle::window_handle(window)?;
    let xid = match handle.as_raw() {
        RawWindowHandle::Xcb(h) => h.window.get(),
        RawWindowHandle::Xlib(h) => h.window as u32,
        _ => anyhow::bail!("expected an X11 window"),
    };
    let (conn, _) = x11rb::connect(None)?;
    let physical = |v: Pixels| (f32::from(v) * window.scale_factor()).round();
    conn.configure_window(
        xid,
        &ConfigureWindowAux::new()
            .x(physical(bounds.origin.x) as i32)
            .y(physical(bounds.origin.y) as i32)
            .width(physical(bounds.size.width) as u32)
            .height(physical(bounds.size.height) as u32),
    )?
    .check()?;
    if activate {
        conn.set_input_focus(InputFocus::PARENT, xid, x11rb::CURRENT_TIME)?
            .check()?;
    }
    Ok(xid)
}

#[cfg(test)]
mod tests {
    use super::tray_inset;
    use gpui::px;
    #[test]
    fn tray_bar_clearance() {
        assert_eq!(tray_inset(px(1.)), px(36.));
        assert_eq!(tray_inset(px(26.)), px(56.));
        assert_eq!(tray_inset(px(400.)), px(128.));
    }
}

fn main() {
    let arg = std::env::args().nth(1);
    let demo = arg.as_deref() == Some("--demo");
    let anchor = arg
        .as_deref()
        .and_then(|a| a.split_once(','))
        .and_then(|(x, y)| Some(point(px(x.parse().ok()?), px(y.parse().ok()?))));
    let (tx, rx) = async_channel::bounded(8);
    let state: State = if demo {
        serde_json::from_str(include_str!("demo.json")).unwrap()
    } else {
        let mut line = String::new();
        if io::stdin().read_line(&mut line).unwrap() == 0 {
            return;
        }
        thread::spawn(move || {
            for line in io::stdin().lock().lines().map_while(Result::ok) {
                if tx.send_blocking(line).is_err() {
                    break;
                }
            }
        });
        serde_json::from_str(&line).expect("Atlas snapshot")
    };
    gpui_platform::application().run(move |cx| {
        cx.on_window_closed(|cx, _| cx.quit()).detach();
        let height = Atlas::height(&state, &HashSet::new(), Page::Home, "");
        let mut bounds = Bounds::centered(None, size(px(340.), px(height)), cx);
        let wayland = std::env::var("WAYLAND_DISPLAY").is_ok_and(|s| !s.is_empty());
        let mut kind = if wayland {
            WindowKind::LayerShell(layer_shell::LayerShellOptions {
                namespace: "proxy-router-atlas".into(),
                ..Default::default()
            })
        } else {
            WindowKind::PopUp
        };
        let mut display_id = None;
        let mut placement = None;
        let anchor = anchor.map(|pos| {
            if wayland {
                pos
            } else {
                x11_anchor(pos, cx).unwrap_or(pos)
            }
        });
        if let Some(pos) = anchor
            && let Some(display) = cx
                .displays()
                .into_iter()
                .find(|d| d.bounds().contains(&pos))
        {
            let screen = display.bounds();
            display_id = Some(display.id());
            let (origin, top) = position(screen, pos, px(height));
            bounds.origin = origin;
            if !wayland {
                placement = Some((screen, pos));
            }
            if wayland {
                use gpui::layer_shell::*;
                let inset = if top {
                    origin.y - screen.top()
                } else {
                    screen.bottom() - origin.y - px(height)
                };
                kind = WindowKind::LayerShell(LayerShellOptions {
                    namespace: "proxy-router-atlas".into(),
                    layer: Layer::Top,
                    anchor: Anchor::LEFT | if top { Anchor::TOP } else { Anchor::BOTTOM },
                    // Use output coordinates even when the bar reserves space.
                    exclusive_zone: Some(px(-1.)),
                    margin: Some((inset, px(0.), inset, origin.x - screen.left())),
                    ..Default::default()
                });
            }
        }
        let options = move |kind| WindowOptions {
            kind,
            display_id,
            window_bounds: Some(WindowBounds::Windowed(bounds)),
            titlebar: None,
            is_resizable: false,
            app_id: Some("proxy-router-atlas".into()),
            window_background: WindowBackgroundAppearance::Transparent,
            ..Default::default()
        };
        let build = move |window: &mut Window, cx: &mut App| {
            window.set_window_title("Proxy Router · Atlas");
            cx.new(move |cx: &mut Context<Atlas>| {
                if let Some((screen, pos)) = placement {
                    let (outside, clicks) = async_channel::bounded(1);
                    window.on_next_frame(move |window, _| {
                        let origin = position(screen, pos, px(height)).0;
                        match place_x11(
                            window,
                            Bounds::new(origin, size(px(340.), px(height))),
                            true,
                        ) {
                            Ok(xid) => {
                                thread::spawn(move || {
                                    if let Err(e) = watch_x11_dismiss(xid, outside) {
                                        eprintln!("X11 dismissal: {e}");
                                    }
                                });
                            }
                            Err(e) => eprintln!("Positioning Atlas on X11: {e}"),
                        }
                    });
                    cx.spawn_in(window, async move |this, cx| {
                        while clicks.recv().await.is_ok() {
                            let _ = this.update_in(cx, |this, window, cx| {
                                if !this.menu_open {
                                    this.dismiss_after_blur(window, cx, true)
                                }
                            });
                        }
                    })
                    .detach();
                }
                let focus = cx.focus_handle();
                window.focus(&focus, cx);
                cx.observe_window_activation(window, |this, window, cx| {
                    // Allow the root menu event to arrive after focus loss.
                    if this.menu_open {
                        return;
                    }
                    this.dismiss = None;
                    this.close_when_idle = false;
                    if !window.is_window_active() {
                        this.dismiss_after_blur(window, cx, false);
                    }
                })
                .detach();
                if !demo {
                    cx.spawn_in(window, async move |this, cx| {
                        while let Ok(line) = rx.recv().await {
                            if this
                                .update_in(cx, |this, window, cx| this.receive(&line, window, cx))
                                .is_err()
                            {
                                return;
                            }
                        }
                        let _ = this.update_in(cx, |_, _, cx| cx.quit());
                    })
                    .detach();
                }
                // Leave the shortcut unset until desktop detection finishes.
                let shortcut = cx.background_spawn(async { quit_shortcut::detect() });
                cx.spawn(async move |this, cx| {
                    if let Some(shortcut) = shortcut.await {
                        let _ = this.update(cx, |this, cx| {
                            this.quit_shortcut = Some(shortcut);
                            cx.notify();
                        });
                    }
                })
                .detach();
                Atlas {
                    state,
                    page: Page::Home,
                    picker: Default::default(),
                    draft: Default::default(),
                    pending_page: Page::Home,
                    catalog: Default::default(),
                    icons: Default::default(),
                    settings: Default::default(),
                    quit_shortcut: None,
                    focus,
                    field_focused: false,
                    fields: std::array::from_fn(|_| cx.focus_handle().tab_stop(true)),
                    rendered: None,
                    placement,
                    close_when_idle: false,
                    input: Default::default(),
                    dismiss: None,
                    menu_open: false,
                    demo,
                    pending: false,
                    error: String::new(),
                    preview: None,
                    collapsed: HashSet::new(),
                }
            })
        };
        let task = cx.open_window(options(kind), build.clone());
        cx.spawn(async move |cx| {
            let mut result = task.await;
            if result
                .as_ref()
                .is_err_and(|e| e.is::<layer_shell::LayerShellNotSupportedError>())
            {
                // Ask the launcher for a positioned X11 popup if available.
                if !demo
                    && anchor.is_some()
                    && std::env::var("DISPLAY").is_ok_and(|s| !s.is_empty())
                {
                    println!("{}", serde_json::json!({"Action":"x11"}));
                    std::process::exit(0);
                }
                result = cx.open_window(options(WindowKind::PopUp), build).await;
            }
            if let Err(e) = result {
                eprintln!("Opening Atlas: {e:#}");
                std::process::exit(1);
            }
            if !demo {
                println!(
                    "{}",
                    serde_json::json!({"Action": "ready", "Acknowledges":true})
                );
            }
        })
        .detach();
        cx.activate(true);
    });
}

#[cfg(test)]
mod placement_tests {
    use super::*;
    #[core::prelude::v1::test]
    fn grows_up_and_keeps_side_bars_clear() {
        let screen = Bounds::new(point(px(1920.), px(0.)), size(px(1920.), px(1080.)));
        for height in [174., 426., 520.] {
            let (p, top) = position(screen, point(px(3770.), px(1055.)), px(height));
            assert!(!top);
            assert_eq!(p.y + px(height), px(1026.));
            assert_eq!(p.x, px(3500.));
            let (p, _) = position(screen, point(px(1946.), px(540.)), px(height));
            assert_eq!(p.x, px(1976.));
            let (_, from_top) = position(screen, point(px(1946.), px(900.)), px(height));
            assert!(!from_top);
            assert_eq!(p.y + px(height / 2.), px(540.));
        }
    }
}
