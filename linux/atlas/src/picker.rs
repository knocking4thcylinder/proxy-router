use super::*;
use crate::view::{MUTED, RELAY, row};
use serde_json::json;

pub fn icon(name: &str, width: f32, color: u32) -> Svg {
    let path = match name {
        "next" => "M9 4l8 8-8 8",
        "quit" => "M10 4H4v16h6M10 12h11m-5-5 5 5-5 5",
        "copy" => "M9 8h12v14H9ZM5 16H3V2h12v2",
        "check" => "M4 12l5 5L20 6",
        "clear" => "M6 6l12 12M18 6 6 18",
        "more" => "M4 12h1m6.5 0h1m6.5 0h1",
        "ungroup" => "M9 3H3v6M3 3l7 7M15 21h6v-6m0 6-7-7",
        "route" => "M3 17h3c5 0 6-10 11-10h4l-4-4m4 4-4 4M3 7h3m12 10h3l-3-3m3 3-3 3",
        "star" | "saved" => "M12 2l3 6.4 7 1-5 5 1.2 7-6.2-3.3-6.2 3.3 1.2-7-5-5 7-1Z",
        "gear" => {
            "M10 2h4l.6 2.4 2 .9 2.2-1.2 2.9 3-1.3 2.1.9 2.1 2.2.7v3l-2.6.6-1 2 1.1 2-2.8 2.9-2.3-1.2-2 .8-.5 2.4h-4L9 21l-2-.9-2.1 1.1-2.8-2.9 1.2-2.2-.8-2L.5 13v-3L3 9.5l.8-2-1-2 2.7-2.6L8 4l1.5-.5Z M15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0"
        }
        "globe" => {
            "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M2 12h20M12 2c-6 4-6 16 0 20 6-4 6-16 0-20"
        }
        "terminal" => "M2 4h20v16H2ZM6 9l3 3-3 3m6 0h5",
        "app" => "M3 3h7v7H3ZM14 3h7v7h-7ZM3 14h7v7H3ZM14 14h7v7h-7Z",
        "number" => "M10 3 6 21M18 3l-4 18M4 9h17M3 15h17",
        "folder" => "M2 5h8l2 3h10v12H2Z",
        "document" => "M5 2h10l4 4v16H5ZM9 11h6M9 15h6",
        "switch" => "M3 8h17l-4-4M21 16H4l4 4",
        "flask" => "M9 3h6M10 3v5l-5 9a2 2 0 0 0 1.7 3h10.6a2 2 0 0 0 1.7-3l-5-9V3",
        "power" => "M12 2v10M6 5a9 9 0 1 0 12 0",
        "refresh" => "M21 10a9 9 0 1 0 0 5M21 4v6h-6",
        "layers" => "M12 3 2 8l10 5 10-5ZM2 12l10 5 10-5M2 16l10 5 10-5",
        "trash" => "M3 6h18M9 6V3h6v3m-10 0 1 14q0 1 2 1h8q2 0 2-1l1-14M10 10v7m4-7v7",
        "plus" => "M12 4v16M4 12h16",
        "down" => "M4 8l8 8 8-8",
        "back" => "M15 4l-8 8 8 8",
        "direct" => "M2 12h15m-6-6 6 6-6 6M21 4v16",
        "search" => "M16 9a7 7 0 1 1-14 0 7 7 0 1 1 14 0m-2 5 7 7",
        "ping" => "M1 12h5l3-9 5 18 3-13 2 4h4",
        "bolt" => "M14 2 4 14h7l-1 8 10-13h-7Z",
        _ => unreachable!(),
    };
    let fill = if name == "saved" { "black" } else { "none" };
    svg().size(px(width)).text_color(rgb(color)).data(format!(r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="-1 -1 26 26"><path d="{path}" fill="{fill}" stroke="black" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>"#).as_bytes())
}

#[derive(Default)]
pub struct Picker {
    pub(super) query: String,
    scope: usize,
}
impl Picker {
    fn matches<'a>(&self, state: &'a State) -> Vec<&'a Server> {
        let query = self.query.to_lowercase();
        let mut matches: Vec<_> = state
            .servers
            .iter()
            .filter(|s| {
                if self.scope == 1 && !s.saved || self.scope == 2 && s.recent < 0 {
                    return false;
                }
                let text = format!("{} {} {} {}", s.id.name, s.label, s.country, s.id.group)
                    .to_lowercase();
                query.split_whitespace().all(|w| text.contains(w))
            })
            .collect();
        if self.scope == 2 {
            matches.sort_by_key(|s| s.recent)
        }
        matches
    }
}

pub(super) trait Control: Sized {
    fn control(self) -> Self;
}
impl Control for Stateful<Div> {
    fn control(self) -> Self {
        self.role(Role::Button)
            .tab_index(0)
            .focus_visible(|s| s.border_1().border_color(rgb(RELAY)))
    }
}

pub(super) fn button(id: impl Into<ElementId>) -> Stateful<Div> {
    row()
        .id(id)
        .control()
        .h(px(43.))
        .cursor_pointer()
        .hover(|d| d.bg(rgba(0xffffff10)))
}
impl Atlas {
    pub(super) fn back(&mut self, cx: &mut Context<Self>) {
        self.error.clear();
        self.page = match self.page {
            Page::Destination | Page::Match | Page::Groups | Page::Domains | Page::Delete => {
                Page::Editor
            }
            Page::Editor if self.draft.original.is_empty() => Page::Add,
            Page::GroupRoute | Page::Ungroup => Page::Group,
            Page::ConfirmGroup => Page::GroupRoute,
            Page::Subscriptions | Page::Files | Page::Install => Page::Settings,
            Page::AddSubscription | Page::RemoveSubscription => Page::Subscriptions,
            Page::Home => {
                self.dismiss_when_idle(cx);
                return;
            }
            _ => Page::Home,
        };
        cx.notify()
    }
    fn choose(&mut self, target: Option<Target>, cx: &mut Context<Self>) {
        if matches!(self.page, Page::Destination | Page::GroupRoute) {
            self.draft.direct = target.is_none();
            self.draft.target = target;
            self.page = if self.page == Page::GroupRoute {
                Page::ConfirmGroup
            } else {
                Page::Editor
            };
            cx.notify();
            return;
        }
        let request = if let Some(id) = target {
            json!({"Action":"select","Name":id.name,"Group":id.group})
        } else {
            json!({"Action":"default","Direct":true})
        };
        self.action(request, cx)
    }
    pub fn key_down(&mut self, event: &KeyDownEvent, window: &mut Window, cx: &mut Context<Self>) {
        let k = &event.keystroke;
        if let Some(shortcut) = &self.quit_shortcut {
            if shortcut.matches_quit(k) {
                cx.stop_propagation();
                self.quit_tray(cx);
                return;
            }
            if shortcut.matches_open(k) {
                cx.stop_propagation();
                self.page = Page::Home;
                self.preview = None;
                self.focus_page(window, cx);
                cx.notify();
                return;
            }
        }
        if k.key == "escape" {
            self.back(cx);
            return;
        }
        let typing = self.fields.iter().any(|f| f.is_focused(window));
        if k.key == "tab" || !typing && matches!(k.key.as_str(), "up" | "down" | "left" | "right") {
            if k.modifiers.shift || matches!(k.key.as_str(), "up" | "left") {
                window.focus_prev(cx)
            } else {
                window.focus_next(cx)
            }
            cx.stop_propagation();
            cx.notify();
            return;
        }
        if !typing {
            return;
        }
        let selecting = matches!(
            self.page,
            Page::Servers | Page::Destination | Page::GroupRoute
        );
        if k.key == "enter" {
            if selecting {
                if let [server] = self.picker.matches(&self.state).as_slice() {
                    self.choose(Some(server.id.clone()), cx)
                }
            } else if matches!(self.page, Page::Add | Page::Match) {
                self.submit_match(cx)
            } else if self.page == Page::AddSubscription {
                self.submit_subscription(cx)
            }
            return;
        }
        self.input_key(k, window, cx);
    }
    pub(super) fn sheet(&self, title: &'static str, cx: &mut Context<Self>) -> Div {
        div()
            .size_full()
            .flex()
            .flex_col()
            .p(px(12.))
            .gap(px(5.))
            .child(
                div()
                    .flex()
                    .items_center()
                    .flex_shrink_0()
                    .child(
                        button("back")
                            .aria_label(format!("Back from {title}"))
                            .flex_1()
                            .h(px(32.))
                            .gap(px(14.))
                            .child(icon("back", 18., 0xf4f4fa))
                            .text_size(px(18.))
                            .font_weight(FontWeight::BOLD)
                            .child(title)
                            .on_click(cx.listener(|this, _, _, cx| this.back(cx))),
                    )
                    .when(
                        self.page == Page::Subscriptions && !self.state.subscriptions.is_empty(),
                        |d| {
                            let ready = !self.pending && !self.state.busy;
                            d.child(
                                button("update-all")
                                    .h(px(32.))
                                    .gap(px(5.))
                                    .text_size(px(12.))
                                    .text_color(rgb(RELAY))
                                    .child(icon("refresh", 15., RELAY))
                                    .child(if self.pending {
                                        "Updating…"
                                    } else {
                                        "Update all"
                                    })
                                    .when_else(
                                        ready,
                                        |d| {
                                            d.on_click(cx.listener(|this, _, _, cx| {
                                                this.action(json!({"Action":"subUpdateAll"}), cx)
                                            }))
                                        },
                                        |d| d.tab_stop(false).opacity(0.55),
                                    ),
                            )
                        },
                    )
                    .when(
                        self.page == Page::Editor
                            && self.catalog.domains.contains_key(&self.draft.matched.key),
                        |d| {
                            d.child(
                                button("domains")
                                    .h(px(32.))
                                    .text_size(px(12.))
                                    .text_color(rgb(RELAY))
                                    .child("Domains")
                                    .on_click(cx.listener(|this, _, _, cx| {
                                        this.page = Page::Domains;
                                        cx.notify()
                                    })),
                            )
                        },
                    ),
            )
    }
    pub fn server_picker(&self, cx: &mut Context<Self>) -> Div {
        let global = self.page == Page::Servers;
        let current = if global {
            (self.state.default != "direct").then_some(&self.state.current)
        } else {
            self.draft.target.as_ref()
        };
        let mut page = self.sheet(
            if global {
                "Default route"
            } else {
                "Destination"
            },
            cx,
        );
        if global {
            page = page.child(
                div()
                    .pl(px(7.))
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child("Applies to traffic without a matching rule."),
            )
        }
        page = page
            .child(
                button("direct")
                    .aria_selected(current.is_none() && (global || self.draft.direct))
                    .when(current.is_none() && (global || self.draft.direct), |d| {
                        d.bg(rgb(0x302e45))
                    })
                    .child(icon("direct", 17., 0xf4f4fa))
                    .child("Direct")
                    .child(
                        div()
                            .flex_1()
                            .text_right()
                            .text_size(px(11.))
                            .text_color(rgb(MUTED))
                            .child(if current.is_none() && (global || self.draft.direct) {
                                "✓"
                            } else {
                                "Bypass the proxy"
                            }),
                    )
                    .on_click(cx.listener(|this, _, _, cx| this.choose(None, cx))),
            )
            .child(self.text_field(input::Field::Server, "Search servers", cx));
        let mut tabs = div().flex().gap(px(3.)).flex_shrink_0().items_center();
        for (i, label) in ["All", "Saved", "Recent"].into_iter().enumerate() {
            tabs = tabs.child(
                button(label)
                    .role(Role::Tab)
                    .aria_selected(self.picker.scope == i)
                    .h(px(30.))
                    .flex_1()
                    .justify_center()
                    .text_size(px(12.))
                    .when(self.picker.scope == i, |d| d.bg(rgb(0x353351)))
                    .child(label)
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.picker.scope = i;
                        this.focus_page(window, cx);
                        cx.notify()
                    })),
            );
        }
        tabs = tabs.child(
            button("ping")
                .aria_label("Measure latency")
                .tooltip(view::hint("Measure latency"))
                .size(px(32.))
                .child(icon("ping", 16., 0xf4f4fa))
                .when_else(
                    self.state.busy || self.pending || self.state.servers.is_empty(),
                    |d| d.opacity(0.4).tab_stop(false),
                    |d| {
                        d.on_click(
                            cx.listener(|this, _, _, cx| this.action(json!({"Action":"ping"}), cx)),
                        )
                    },
                ),
        );
        let mut list = div()
            .id(SharedString::from(format!(
                "servers-{}-{}",
                self.picker.scope, self.picker.query
            )))
            .flex_1()
            .overflow_y_scroll();
        if global && self.picker.scope == 0 && self.picker.query.is_empty() {
            list = list.child(
                button("fastest")
                    .child(icon("bolt", 16., 0xf4f4fa))
                    .child("Fastest available")
                    .when_else(
                        self.state.servers.is_empty() || self.state.busy || self.pending,
                        |d| d.opacity(0.55),
                        |d| {
                            d.on_click(cx.listener(|this, _, _, cx| {
                                this.action(json!({"Action":"fastest"}), cx)
                            }))
                        },
                    ),
            );
        }
        let matches = self.picker.matches(&self.state);
        if matches.is_empty() {
            list = list.child(
                row()
                    .justify_center()
                    .text_color(rgb(MUTED))
                    .child("No matching servers"),
            )
        }
        for (i, server) in matches.into_iter().enumerate() {
            let id = server.id.clone();
            let selected = current == Some(&id);
            let favorite = json!({"Action":"favorite","Name":id.name,"Group":id.group,"Enabled":!server.saved});
            list =
                list.child(
                    div()
                        .flex()
                        .items_center()
                        .child(
                            button(("server", i))
                                .aria_label(format!(
                                    "{} {} {} {}",
                                    server.label, server.country, server.id.group, server.latency
                                ))
                                .aria_selected(selected)
                                .tooltip(view::hint(format!(
                                    "{} · {}",
                                    server.label, server.id.group
                                )))
                                .child(badges::country(&server.flag))
                                .min_w_0()
                                .flex_1()
                                .when(selected, |d| d.bg(rgb(0x302e45)))
                                .child(
                                    div()
                                        .flex_1()
                                        .min_w_0()
                                        .flex()
                                        .items_center()
                                        .gap(px(6.))
                                        .child(
                                            div().min_w_0().truncate().child(server.label.clone()),
                                        )
                                        .child(
                                            div()
                                                .min_w_0()
                                                .text_size(px(11.))
                                                .text_color(rgb(MUTED))
                                                .truncate()
                                                .child(server.id.group.clone()),
                                        ),
                                )
                                .child(
                                    div()
                                        .text_size(px(11.))
                                        .text_color(rgb(MUTED))
                                        .child(server.latency.clone()),
                                )
                                .when(selected, |d| d.child(icon("check", 15., RELAY)))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.choose(Some(id.clone()), cx)
                                })),
                        )
                        .child(
                            button(("star", i))
                                .aria_label(format!(
                                    "{} {}",
                                    if server.saved { "Unsave" } else { "Save" },
                                    server.label
                                ))
                                .tooltip(view::hint(if server.saved {
                                    "Remove from Saved"
                                } else {
                                    "Save server"
                                }))
                                .aria_toggled(if server.saved {
                                    Toggled::True
                                } else {
                                    Toggled::False
                                })
                                .w(px(28.))
                                .px_0()
                                .justify_center()
                                .text_size(px(18.))
                                .text_color(rgb(if server.saved { RELAY } else { MUTED }))
                                .child(icon(
                                    if server.saved { "saved" } else { "star" },
                                    17.,
                                    if server.saved { RELAY } else { MUTED },
                                ))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.action(favorite.clone(), cx)
                                })),
                        ),
                );
        }
        page.child(tabs).child(list)
    }
}

#[cfg(test)]
mod tests {
    use super::{Atlas, Page, Picker, State};
    use std::collections::HashSet;
    #[test]
    fn search_scopes_and_order() {
        let mut s: State = serde_json::from_str(include_str!("demo.json")).unwrap();
        let mut p = Picker {
            scope: 0,
            query: "GERMANY eur".into(),
        };
        assert_eq!(p.matches(&s)[0].label, "Frankfurt");
        p.scope = 1;
        assert!(p.matches(&s).is_empty());
        p.query.clear();
        assert_eq!(p.matches(&s)[0].label, "Amsterdam");
        s.servers.reverse();
        p.scope = 2;
        assert_eq!(
            p.matches(&s)
                .iter()
                .map(|v| v.label.as_str())
                .collect::<Vec<_>>(),
            ["Frankfurt", "Amsterdam"]
        );
    }
    #[test]
    fn empty_panel_matches_native_size() {
        let s = State::default();
        assert_eq!(Atlas::height(&s, &HashSet::new(), Page::Home, ""), 174.);
        assert_eq!(Atlas::height(&s, &HashSet::new(), Page::Servers, ""), 426.);
    }
}
