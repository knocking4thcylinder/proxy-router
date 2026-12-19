mod demo;
mod input;
mod map;
mod model;
mod picker;
mod rules;
mod settings;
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
    Mode,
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
    settings: settings::Settings,
    pending_page: Page,
    collapsed: HashSet<String>,
    preview: Option<Target>,
    focus: FocusHandle,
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
                            | "select"
                            | "default"
                            | "ping"
                            | "fastest"
                            | "restart"
                            | "update"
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
            self.pending = true;
            println!("{request}");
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
            "check" => self.settings.update = result.as_str().map(str::to_owned),
            _ if self.page != self.pending_page => return,
            "validate" => match serde_json::from_value(result) {
                Ok(rule) => self.validated(rule, cx),
                Err(err) => self.error = err.to_string(),
            },
            "mode" | "update" => {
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
        match msg["Command"].as_str() {
            Some("show") => {
                self.menu_open = false;
                self.dismiss = None;
                window.activate_window();
            }
            // Removing the Wayland surface while Plasma owns the menu
            // also dismisses the menu. Keep the surface mapped but clear
            // its contents until the root menu releases its grab.
            Some("menu-open") => {
                self.menu_open = true;
                self.dismiss = None;
            }
            Some("menu-close") if self.menu_open => {
                // Open Panel may arrive just after the menu closes.
                self.dismiss = Some(cx.spawn_in(window, async move |this, cx| {
                    cx.background_executor()
                        .timer(std::time::Duration::from_millis(180))
                        .await;
                    let _ = this.update_in(cx, |this, _, cx| {
                        if this.menu_open {
                            cx.quit()
                        }
                    });
                }));
            }
            Some("menu-close") => return,
            Some("toggle") if self.menu_open => {
                self.dismiss = None;
                self.menu_open = false;
                window.activate_window();
            }
            Some("toggle" | "quit") => cx.quit(),
            Some("done") => {
                self.pending = false;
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
        cx.notify();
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
            let left = (pos.x - px(170.)).clamp(
                screen.left(),
                (screen.right() - px(340.)).max(screen.left()),
            );
            let top = pos.y < screen.center().y;
            bounds.origin = point(
                left,
                if top {
                    pos.y + px(24.)
                } else {
                    pos.y - px(height + 24.)
                },
            );
            if wayland {
                use gpui::layer_shell::*;
                kind = WindowKind::LayerShell(LayerShellOptions {
                    namespace: "proxy-router-atlas".into(),
                    layer: Layer::Top,
                    anchor: Anchor::LEFT | if top { Anchor::TOP } else { Anchor::BOTTOM },
                    margin: Some((px(6.), px(0.), px(6.), left - screen.left())),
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
                let focus = cx.focus_handle();
                window.focus(&focus, cx);
                cx.observe_window_activation(window, |this, window, cx| {
                    // Allow the root menu event to arrive after focus loss.
                    if this.menu_open {
                        return;
                    }
                    this.dismiss = None;
                    if !window.is_window_active() && !this.pending && !this.state.busy {
                        this.dismiss = Some(cx.spawn_in(window, async move |this, cx| {
                            cx.background_executor()
                                .timer(std::time::Duration::from_millis(250))
                                .await;
                            let _ = this.update_in(cx, |this, window, cx| {
                                if !window.is_window_active() && !this.pending && !this.state.busy {
                                    cx.quit();
                                }
                            });
                        }));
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
                Atlas {
                    state,
                    page: Page::Home,
                    picker: Default::default(),
                    draft: Default::default(),
                    pending_page: Page::Home,
                    catalog: Default::default(),
                    settings: Default::default(),
                    focus,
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
                result = cx.open_window(options(WindowKind::PopUp), build).await;
            }
            if let Err(e) = result {
                eprintln!("Opening Atlas: {e:#}");
                std::process::exit(1);
            }
            if !demo {
                println!("{}", serde_json::json!({"Action": "ready"}));
            }
        })
        .detach();
        cx.activate(true);
    });
}
