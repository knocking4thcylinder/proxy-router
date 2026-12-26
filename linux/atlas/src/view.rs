use super::*;
use crate::picker::Control;
use serde_json::json;

pub(super) const RELAY: u32 = 0xaba5ff;
pub(super) const MUTED: u32 = 0xacacbc;
pub(super) const DANGER: u32 = 0xff939e;

pub(super) fn row() -> Div {
    div()
        .flex()
        .items_center()
        .gap(px(8.))
        .px(px(8.))
        .h(px(48.))
        .flex_shrink_0()
        .rounded(px(10.))
}
struct Hint(String);

impl Render for Hint {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .max_w(px(280.))
            .p(px(7.))
            .rounded(px(7.))
            .bg(rgb(0x343541))
            .text_color(rgb(0xf4f4fa))
            .text_size(px(12.))
            .child(self.0.clone())
    }
}

pub(super) fn hint(text: impl Into<String>) -> impl Fn(&mut Window, &mut App) -> AnyView {
    let text = text.into();
    move |_, cx| cx.new(|_| Hint(text.clone())).into()
}

fn gradient(a: u32, b: u32) -> Background {
    linear_gradient(
        100.,
        linear_color_stop(rgb(a), 0.),
        linear_color_stop(rgb(b), 1.),
    )
}

fn connector(direct: bool, color: u32) -> Div {
    let line = canvas(
        |_, _, _| (),
        move |bounds, _, window, _| {
            let mut x = bounds.left();
            while x < bounds.right() {
                let width = if direct {
                    px(3.).min(bounds.right() - x)
                } else {
                    bounds.size.width
                };
                window.paint_quad(fill(
                    Bounds::new(point(x, bounds.top()), size(width, px(1.))),
                    rgb(color),
                ));
                x += width + px(3.);
            }
        },
    )
    .h(px(1.))
    .flex_1();
    div()
        .flex()
        .items_center()
        .min_w(px(18.))
        .flex_1()
        .child(line)
        .child(div().rounded_full().size(px(6.)).when_else(
            direct,
            |d| d.border_1().border_color(rgb(MUTED)),
            |d| d.bg(rgb(if color == DANGER { DANGER } else { RELAY })),
        ))
}

impl Atlas {
    pub fn height(s: &State, collapsed: &HashSet<String>, page: Page, error: &str) -> f32 {
        let base = match page {
            Page::Home => {
                let mut h = 0;
                for ((empty, name), rules) in s.groups() {
                    if !empty {
                        h += 34;
                    }
                    if !collapsed.contains(name) {
                        h += 48 * rules.len()
                    }
                }
                174 + h.min(260)
            }
            Page::Settings => (415
                + if s.experimental { 54 } else { 0 }
                + if s.addresses.is_empty() { 0 } else { 32 }
                + 43 * s.addresses.len()
                + if s.outdated && !s.foreground { 43 } else { 0 })
            .min(560),
            Page::Files => 260,
            Page::Subscriptions => {
                114 + s
                    .subscriptions
                    .iter()
                    .take(3)
                    .map(|sub| {
                        if sub.usage.is_empty() && sub.expires.is_empty() {
                            80
                        } else {
                            115
                        }
                    })
                    .sum::<usize>()
                    .max(110)
            }
            Page::AddSubscription => 276,
            Page::RemoveSubscription => 320,
            Page::Install => 216,
            Page::GroupRoute => 426,
            Page::Editor => 430,
            Page::Delete => 210,
            Page::Domains | Page::Groups => 340,
            Page::Group => 265,
            Page::ConfirmGroup | Page::Ungroup => 375,
            Page::Servers | Page::Destination => 426,
            Page::Add | Page::Match => 414,
        };
        (base
            + if !error.is_empty() || !s.problem.is_empty() {
                56
            } else {
                0
            }) as f32
    }
    fn home(&self, cx: &mut Context<Self>) -> Div {
        let s = &self.state;
        let on = s.icon == "on";
        let direct = s.default == "direct";
        let current = s.find(&s.current);
        let label = if s.default.is_empty() {
            "Unavailable".into()
        } else if direct {
            "Direct".into()
        } else {
            current
                .map(|s| s.label.clone())
                .unwrap_or_else(|| "Choose server".into())
        };
        let pin = if direct || s.default.is_empty() {
            None
        } else {
            s.find(self.preview.as_ref().unwrap_or(&s.current))
                .and_then(|v| map::location(&v.label, &v.flag))
        };
        let disabled = s.busy || s.foreground || self.pending;
        let power = div()
            .id("power")
            .control()
            .tab_stop(!disabled)
            .aria_label(if s.icon == "on" {
                "Disconnect"
            } else {
                "Connect"
            })
            .aria_description(s.status.clone())
            .size(px(76.))
            .flex_shrink_0()
            .rounded(px(23.))
            .shadow_md()
            .flex()
            .items_center()
            .justify_center()
            .bg(if on {
                gradient(0xc7c3ff, 0x9d97f6)
            } else {
                gradient(0x181920, 0x181920)
            })
            .text_color(rgb(if on { 0x1c1a26 } else { MUTED }))
            .when(!disabled, |d| {
                d.cursor_pointer().hover(|d| d.opacity(0.85)).on_click(
                    cx.listener(|this, _, _, cx| this.action(json!({"Action":"power"}), cx)),
                )
            })
            .when_else(
                s.icon == "waiting" || self.pending,
                |d| d.text_size(px(26.)).child("•••"),
                |d| {
                    d.child(
                        svg()
                            .data(if on {
                                include_bytes!("../../../assets/tray/on-template.svg")
                            } else {
                                include_bytes!("../../../assets/tray/off-template.svg")
                            })
                            .text_color(rgb(if on { 0x1c1a26 } else { MUTED }))
                            .size(px(48.)),
                    )
                },
            );
        let route = div()
            .id("route")
            .control()
            .aria_label(format!("Default route, {label}"))
            .flex_1()
            .min_w_0()
            .cursor_pointer()
            .hover(|d| d.text_color(rgb(RELAY)))
            .on_click(cx.listener(|this, _, _, cx| {
                this.picker = Default::default();
                this.page = Page::Servers;
                cx.notify()
            }))
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child("Default route"),
            )
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap(px(6.))
                    .text_size(px(17.))
                    .font_weight(FontWeight::BOLD)
                    .when(direct, |d| d.child(picker::icon("direct", 16., RELAY)))
                    .when_some(
                        current.filter(|_| !direct && !s.default.is_empty()),
                        |d, s| d.child(badges::country(&s.flag)),
                    )
                    .child(div().min_w_0().line_clamp(2).child(label))
                    .child(
                        div()
                            .text_color(rgb(RELAY))
                            .child(crate::picker::icon("down", 12., RELAY)),
                    ),
            )
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .line_height(px(16.))
                    .max_h(px(32.))
                    .overflow_hidden()
                    .child(s.note.clone()),
            );
        let settings = div()
            .id("settings")
            .control()
            .aria_label("Settings")
            .tooltip(hint("Settings"))
            .absolute()
            .top(px(11.))
            .right(px(9.))
            .size(px(32.))
            .rounded_full()
            .bg(rgba(0x13141caa))
            .flex()
            .items_center()
            .justify_center()
            .text_size(px(20.))
            .child(crate::picker::icon("gear", 18., 0xf4f4fa))
            .cursor_pointer()
            .hover(|d| d.bg(rgba(0xffffff20)))
            .on_click(cx.listener(|this, _, _, cx| {
                this.page = Page::Settings;
                cx.notify()
            }));
        let header = div()
            .rounded_t(px(19.))
            .relative()
            .flex_shrink_0()
            .h(px(111.))
            .overflow_hidden()
            .bg(gradient(0x22222c, 0x272644))
            .border_b_1()
            .border_color(rgba(0xffffff15))
            .child(map::map(pin, on))
            .child(
                div()
                    .relative()
                    .flex()
                    .size_full()
                    .items_center()
                    .pl(px(19.))
                    .pr(px(42.))
                    .gap(px(15.))
                    .child(power)
                    .child(route),
            )
            .child(settings);
        let mut rules = div()
            .id("rules")
            .flex_1()
            .overflow_y_scroll()
            .mx(px(12.))
            .mt(px(6.))
            .mb(px(1.));

        for ((empty, name), items) in s.groups() {
            let closed = self.collapsed.contains(name);
            if !empty {
                let key = name.to_string();
                let group = key.clone();
                rules = rules.child(
                    row()
                        .id(SharedString::from(format!("group-{name}")))
                        .control()
                        .aria_label(format!("{name}, {} rules", items.len()))
                        .aria_expanded(!closed)
                        .h(px(34.))
                        .text_color(rgb(RELAY))
                        .font_weight(FontWeight::BOLD)
                        .cursor_pointer()
                        .hover(|d| d.bg(rgba(0xffffff10)))
                        .child(picker::icon(
                            if closed { "next" } else { "down" },
                            15.,
                            RELAY,
                        ))
                        .child(div().truncate().child(key.clone()))
                        .child(
                            div()
                                .font_weight(FontWeight::NORMAL)
                                .text_size(px(12.))
                                .text_color(rgb(MUTED))
                                .child(items.len().to_string()),
                        )
                        .when(items.iter().any(|r| r.blocked), |d| {
                            d.child(div().text_color(rgb(DANGER)).child("!"))
                        })
                        .child(div().flex_1())
                        .child(
                            div()
                                .id(SharedString::from(format!("edit-{name}")))
                                .control()
                                .aria_label(format!("Edit group {name}"))
                                .tooltip(hint(format!("Edit group {name}")))
                                .cursor_pointer()
                                .flex()
                                .justify_center()
                                .items_center()
                                .w(px(32.))
                                .text_center()
                                .child(picker::icon("more", 20., RELAY))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    cx.stop_propagation();
                                    this.edit_group(&group, cx)
                                })),
                        )
                        .on_click(cx.listener(move |this, _, _, cx| {
                            if !this.collapsed.remove(&key) {
                                this.collapsed.insert(key.clone());
                            }
                            this.preview = None;
                            cx.notify()
                        })),
                );
            }
            if closed {
                continue;
            }
            for (index, rule) in items.into_iter().enumerate() {
                let id = Target {
                    group: rule.group.clone(),
                    name: rule.server.clone(),
                };
                let destination = if rule.direct {
                    "Direct".into()
                } else if rule.blocked {
                    "Blocked".into()
                } else {
                    s.find(&id)
                        .map(|s| s.label.clone())
                        .unwrap_or_else(|| rule.server.clone())
                };
                let server = s.find(&id);
                let preview = (!rule.blocked && !rule.direct).then_some(id);
                let title = if rule.alias.is_empty() {
                    &rule.title
                } else {
                    &rule.alias
                };
                let edit_key = rule.key.clone();
                let symbol = match rule.kind.as_str() {
                    "CLI" => "terminal",
                    "IP" => "number",
                    "Apps" => "app",
                    _ => "globe",
                };
                let color = if rule.blocked { DANGER } else { 0x504e63 };
                let long = title.chars().count() + destination.chars().count() > 28;
                let end = div()
                    .flex()
                    .items_center()
                    .gap(px(5.))
                    .min_w_0()
                    .when(rule.direct, |d| d.child(picker::icon("direct", 15., MUTED)))
                    .when(rule.blocked, |d| d.text_color(rgb(DANGER)))
                    .when_some(server.filter(|_| !rule.blocked && !rule.direct), |d, v| {
                        d.child(badges::country(&v.flag))
                    })
                    .child(div().truncate().min_w_0().child(destination.clone()));
                rules = rules.child(
                    row()
                        .id(SharedString::from(format!("rule-{name}-{index}")))
                        .control()
                        .aria_label(format!("{title}, {destination}"))
                        .when(long, |d| {
                            d.tooltip(hint(format!("{title} → {destination}")))
                        })
                        .hover(|d| d.bg(rgba(0xffffff10)))
                        .opacity(if on && s.tun { 1. } else { 0.65 })
                        .cursor_pointer()
                        .on_click(cx.listener(move |this, _, _, cx| {
                            if let Some(rule) =
                                this.state.rules.iter().find(|r| r.key == edit_key).cloned()
                            {
                                this.edit_rule(rule, cx)
                            }
                        }))
                        .on_hover(cx.listener(move |this, over: &bool, _, cx| {
                            this.preview = if *over { preview.clone() } else { None };
                            cx.notify()
                        }))
                        .child(self.icons.badge(&rule.value, &rule.title, symbol))
                        .child(if long {
                            div()
                                .min_w_0()
                                .flex_1()
                                .line_height(px(19.))
                                .child(div().truncate().child(title.clone()))
                                .child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .gap(px(8.))
                                        .child(connector(rule.direct, color))
                                        .child(end.text_size(px(12.)).text_color(rgb(
                                            if rule.blocked { DANGER } else { MUTED },
                                        ))),
                                )
                        } else {
                            div()
                                .min_w_0()
                                .flex_1()
                                .flex()
                                .gap(px(8.))
                                .items_center()
                                .child(div().min_w_0().truncate().child(title.clone()))
                                .child(connector(rule.direct, color))
                                .child(end)
                        }),
                );
            }
        }
        div()
            .size_full()
            .flex()
            .flex_col()
            .child(header)
            .child(rules)
            .child(
                row()
                    .id("add")
                    .control()
                    .tab_stop(!s.revision.is_empty())
                    .mx(px(12.))
                    .mb(px(12.))
                    .h(px(43.))
                    .text_size(px(14.))
                    .text_color(rgb(RELAY))
                    .child(crate::picker::icon("plus", 19., RELAY))
                    .child("Add rule")
                    .when(s.revision.is_empty(), |d| d.opacity(0.45))
                    .when(!s.revision.is_empty(), |d| {
                        d.cursor_pointer()
                            .hover(|d| d.bg(rgba(0xffffff10)))
                            .on_click(cx.listener(|this, _, _, cx| this.start_match(false, cx)))
                    }),
            )
    }

    fn subpage(&self, cx: &mut Context<Self>) -> Div {
        match self.page {
            Page::Servers | Page::Destination | Page::GroupRoute => self.server_picker(cx),
            Page::Settings | Page::Files | Page::Install => self.settings_page(cx),
            Page::Subscriptions | Page::AddSubscription | Page::RemoveSubscription => {
                self.subscriptions_page(cx)
            }
            _ => self.rules_page(cx),
        }
    }
}

impl Render for Atlas {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if self.rendered != Some(self.page) {
            if self.rendered == Some(Page::AddSubscription) {
                self.settings.add = Default::default();
            }
            self.rendered = Some(self.page);
            self.focus_page(window, cx);
        }
        self.field_focused = self.fields.iter().any(|f| f.is_focused(window));
        if self.page == Page::Editor && self.field_focused {
            self.draft.section_focus = self.fields[input::Field::Group as usize].is_focused(window)
        }
        if self.page == Page::AddSubscription && self.field_focused {
            self.settings.add.name_focus =
                self.fields[input::Field::SubscriptionName as usize].is_focused(window);
        }
        self.sync_input();
        if self.menu_open {
            return div().size_full();
        }
        let height = Self::height(&self.state, &self.collapsed, self.page, &self.error);
        let desired = size(px(340.), px(height));
        if window.viewport_size() != desired {
            if let Some((screen, pos)) = self.placement {
                let origin = position(screen, pos, desired.height).0;
                if let Err(e) = place_x11(window, Bounds::new(origin, desired), false) {
                    eprintln!("Resizing Atlas on X11: {e}");
                    window.resize(desired);
                }
            } else {
                window.resize(desired);
            }
        }
        let problem = if self.error.is_empty() {
            &self.state.problem
        } else {
            &self.error
        };
        div()
            .font_family("Noto Sans")
            .track_focus(&self.focus)
            .on_key_down(cx.listener(Self::key_down))
            .size_full()
            .flex()
            .flex_col()
            .bg(rgb(0x1c1d23))
            .rounded(px(20.))
            .border_1()
            .border_color(rgba(0xffffff18))
            .overflow_hidden()
            .text_color(rgb(0xf4f4fa))
            .text_size(px(14.))
            .child(div().flex_1().min_h_0().child(if self.page == Page::Home {
                self.home(cx)
            } else {
                self.subpage(cx)
            }))
            .when(!problem.is_empty(), |d| {
                d.child(
                    div()
                        .h(px(56.))
                        .px(px(14.))
                        .text_color(rgb(DANGER))
                        .text_size(px(12.))
                        .overflow_hidden()
                        .child(problem.clone()),
                )
            })
    }
}
