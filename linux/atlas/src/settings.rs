use super::*;
use crate::{
    picker::{Control, button, icon},
    view::{MUTED, RELAY, row},
};
use serde_json::json;

#[derive(Default)]
pub struct Settings {
    pub update: Option<String>,
    copied: String,
    reset: Option<Task<()>>,
}

pub fn option(label: &'static str, detail: impl Into<SharedString>) -> Stateful<Div> {
    let glyph = match label {
        "Files and logs" | "Config folder" => "folder",
        "Traffic mode" | "Match" => "globe",
        "Config file" | "Routing rules" | "Service log" | "Domains" => "document",
        "Check for updates" | "Up to date" | "Update service" | "Install update" => "refresh",
        "Change destination for all" => "route",
        "Ungroup rules…" => "ungroup",
        _ => "direct",
    };
    button(label)
        .child(icon(glyph, 17., MUTED))
        .child(label)
        .child(
            div()
                .min_w_0()
                .flex_1()
                .text_right()
                .truncate()
                .text_size(px(12.))
                .text_color(rgb(MUTED))
                .child(detail.into()),
        )
        .child(icon("next", 14., MUTED))
}
pub fn commit(label: &'static str, enabled: bool) -> Stateful<Div> {
    row()
        .id(label)
        .control()
        .tab_stop(enabled)
        .child(label)
        .when(enabled, |d| d.cursor_pointer().hover(|d| d.opacity(0.9)))
        .h(px(38.))
        .bg(rgb(RELAY))
        .text_color(rgb(0x1c1a26))
        .justify_center()
        .font_weight(FontWeight::BOLD)
        .when(!enabled, |d| {
            d.bg(rgb(0x36344e)).text_color(rgb(MUTED)).cursor_default()
        })
}

impl Atlas {
    pub(super) fn quit_tray(&mut self, cx: &mut Context<Self>) {
        if self.demo {
            cx.quit();
        } else if !self.pending && !self.state.busy {
            self.action(json!({"Action":"quitTray"}), cx)
        }
    }

    fn setting(
        &self,
        title: &'static str,
        detail: &str,
        action: &'static str,
        enabled: bool,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        option(title, detail.to_owned()).when_else(
            enabled,
            |d| {
                d.on_click(cx.listener(move |this, _, _, cx| {
                    this.error.clear();
                    match action {
                        "modes" => this.page = Page::Mode,
                        "files" => this.page = Page::Files,
                        "install" => this.page = Page::Install,
                        _ => this.action(json!({"Action":action}), cx),
                    }
                    cx.notify()
                }))
            },
            |d| d.tab_stop(false).opacity(0.4).cursor_default(),
        )
    }
    fn switch(
        &self,
        title: &'static str,
        action: &'static str,
        on: bool,
        enabled: bool,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        button(title)
            .role(Role::Switch)
            .aria_label(title)
            .aria_toggled(if on { Toggled::True } else { Toggled::False })
            .tab_stop(enabled)
            .child(icon(
                match action {
                    "auto" => "switch",
                    "experimental" => "flask",
                    _ => "power",
                },
                18.,
                MUTED,
            ))
            .h(px(if action == "auto" { 54. } else { 43. }))
            .child(div().flex_1().child(title).when(action == "auto", |d| {
                d.child(
                    div()
                        .text_color(rgb(MUTED))
                        .text_size(px(11.))
                        .child("Switch if the server stalls."),
                )
            }))
            .child(
                div()
                    .flex()
                    .items_center()
                    .w(px(32.))
                    .h(px(19.))
                    .p(px(2.))
                    .rounded_full()
                    .bg(rgb(if on { RELAY } else { 0x50515c }))
                    .when(on, |d| d.justify_end())
                    .child(div().size(px(15.)).rounded_full().bg(white())),
            )
            .when_else(
                enabled,
                |d| {
                    d.on_click(cx.listener(move |this, _, _, cx| {
                        this.action(json!({"Action":action,"Enabled":!on}), cx)
                    }))
                },
                |d| d.tab_stop(false).opacity(0.4).cursor_default(),
            )
    }
    pub fn settings_page(&self, cx: &mut Context<Self>) -> Div {
        let s = &self.state;
        let ready = !s.busy && !self.pending;
        let mode = if s.tun { "All traffic" } else { "Proxy only" };
        match self.page {
            Page::Files => {
                let mut page = self.sheet("Files and logs", cx);
                for (title, detail, action) in [
                    ("Routing rules", "Domain and IP", "rules"),
                    ("Config file", "config.yaml", "config"),
                    ("Service log", "proxy-router.log", "log"),
                    ("Config folder", "", "folder"),
                ] {
                    page = page.child(self.setting(title, detail, action, !self.pending, cx))
                }
                page
            }
            Page::Mode => {
                let mut page = self.sheet("Traffic mode", cx);
                for (title, tun, hint) in [
                    (
                        "All traffic",
                        true,
                        "Use the tunnel for all apps. Rules take priority over the default server.",
                    ),
                    (
                        "Proxy only",
                        false,
                        "Only apps configured to use the local proxy are routed. App rules pause.",
                    ),
                ] {
                    page = page.child(
                        button(title)
                            .aria_selected(tun == s.tun)
                            .tab_stop(ready && !s.foreground)
                            .h(px(86.))
                            .when(tun == s.tun, |d| d.bg(rgb(0x302e45)))
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .child(div().font_weight(FontWeight::BOLD).child(title))
                                    .child(
                                        div()
                                            .mt(px(4.))
                                            .text_size(px(12.))
                                            .text_color(rgb(MUTED))
                                            .child(hint),
                                    ),
                            )
                            .when(tun == s.tun, |d| d.child(icon("check", 17., RELAY)))
                            .when(ready && !s.foreground, |d| {
                                d.on_click(cx.listener(move |this, _, _, cx| {
                                    this.action(json!({"Action":"mode","Enabled":tun}), cx)
                                }))
                            }),
                    );
                }
                page
            }
            Page::Install => {
                let warning = "The tray will reopen. Routing continues with the current version until the service starts again.";
                self.sheet("Install update", cx)
                    .child(div().p(px(8.)).child(warning))
                    .child(commit("Install update", ready).when(ready, |d| {
                        d.on_click(
                            cx.listener(|this, _, _, cx| {
                                this.action(json!({"Action":"update"}), cx)
                            }),
                        )
                    }))
            }
            _ => {
                let mut list = div()
                    .id("settings-scroll")
                    .flex_1()
                    .overflow_y_scroll()
                    .child(self.setting("Traffic mode", mode, "modes", ready && !s.foreground, cx))
                    .child(div().h(px(1.)).my(px(6.)).bg(rgba(0xffffff19)))
                    .child(self.switch("Start tray at login", "login", s.login, !self.pending, cx))
                    .child(self.setting("Files and logs", "", "files", true, cx));
                if s.outdated && !s.foreground {
                    list = list.child(self.setting(
                        "Update service",
                        "Next start",
                        "restart",
                        ready,
                        cx,
                    ))
                }
                list = list.child(match self.settings.update.as_deref() {
                    Some(version) if !version.is_empty() => {
                        self.setting("Install update", version, "install", ready, cx)
                    }
                    value => self.setting(
                        if value.is_some() {
                            "Up to date"
                        } else {
                            "Check for updates"
                        },
                        "",
                        "check",
                        ready,
                        cx,
                    ),
                });
                list = list
                    .child(div().h(px(1.)).my(px(6.)).bg(rgba(0xffffff19)))
                    .child(self.switch("Experimental", "experimental", s.experimental, ready, cx));
                if s.experimental {
                    list = list.child(self.switch(
                        "Auto-switch",
                        "auto",
                        s.auto,
                        ready && !s.current.name.is_empty(),
                        cx,
                    ));
                }
                if !s.addresses.is_empty() {
                    list = list.child(
                        row()
                            .h(px(32.))
                            .text_color(rgb(MUTED))
                            .text_size(px(12.))
                            .child("Local proxies"),
                    );
                    for (name, addr) in &s.addresses {
                        let copied = self.settings.copied == *name;
                        let (name, addr) = (name.clone(), addr.clone());
                        list = list.child(
                            button(SharedString::from(format!("copy-{name}")))
                                .child(name.clone())
                                .child(div().flex_1().truncate().text_right().child(addr.clone()))
                                .aria_label(format!("Copy {name} {addr}"))
                                .child(icon(if copied { "check" } else { "copy" }, 16., MUTED))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(addr.clone()));
                                    this.settings.copied = name.clone();
                                    this.settings.reset = Some(cx.spawn(async move |this, cx| {
                                        cx.background_executor()
                                            .timer(std::time::Duration::from_millis(1500))
                                            .await;
                                        let _ = this.update(cx, |this, cx| {
                                            this.settings.copied.clear();
                                            cx.notify()
                                        });
                                    }));
                                    cx.notify()
                                })),
                        );
                    }
                }
                let quit = button("quit-tray")
                    .aria_label("Quit tray")
                    .child(icon("quit", 17., MUTED))
                    .child(
                        div().flex_1().child("Quit tray").child(
                            div()
                                .text_size(px(11.))
                                .text_color(rgb(MUTED))
                                .child("Leaves the service running"),
                        ),
                    )
                    .when_some(self.quit_shortcut.as_ref(), |button, shortcut| {
                        button
                            .aria_label(format!("Quit tray, {}", shortcut.label()))
                            .child(
                                div()
                                    .text_size(px(12.))
                                    .text_color(rgb(MUTED))
                                    .child(shortcut.label()),
                            )
                    })
                    .on_click(cx.listener(|this, _, _, cx| this.quit_tray(cx)));
                let footer = if ready {
                    quit.into_any_element()
                } else {
                    row()
                        .h(px(43.))
                        .text_color(rgb(MUTED))
                        .text_size(px(11.))
                        .child(icon("ping", 15., RELAY))
                        .child(if s.busy {
                            s.status.clone()
                        } else {
                            "Working…".into()
                        })
                        .into_any_element()
                };
                self.sheet("Settings", cx)
                    .child(list)
                    .child(div().h(px(1.)).bg(rgba(0xffffff19)))
                    .child(footer)
            }
        }
    }
}
