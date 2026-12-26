use super::*;
use crate::model::Subscription;
use crate::{
    input::Field,
    picker::{button, icon},
    settings::commit,
    view::{DANGER, MUTED, RELAY, hint},
};
use serde_json::json;

#[derive(Default)]
pub struct Draft {
    pub url: String,
    pub name: String,
    pub name_focus: bool,
}

impl Atlas {
    pub fn subscriptions_option(&self, cx: &mut Context<Self>) -> Stateful<Div> {
        let count = self.state.subscriptions.len();
        let failed = self
            .state
            .subscriptions
            .iter()
            .filter(|sub| sub.failed)
            .count();
        let detail = if count == 0 {
            "Add".to_owned()
        } else {
            count.to_string()
        };
        button("subscriptions")
            .child(icon("layers", 17., MUTED))
            .child(div().flex_1().child("Subscriptions"))
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child(detail),
            )
            .when(failed > 0, |d| {
                d.child(
                    div()
                        .text_size(px(12.))
                        .text_color(rgb(DANGER))
                        .child(format!("· {failed} failed")),
                )
            })
            .child(icon("next", 14., MUTED))
            .when_else(
                !self.pending,
                |d| {
                    d.on_click(cx.listener(|this, _, _, cx| {
                        this.error.clear();
                        this.page = Page::Subscriptions;
                        cx.notify()
                    }))
                },
                |d| d.tab_stop(false).opacity(0.5),
            )
    }

    pub fn submit_subscription(&mut self, cx: &mut Context<Self>) {
        let draft = &self.settings.add;
        if !draft.url.trim().is_empty() {
            self.action(
                json!({"Action":"subAdd","Value":draft.url.trim(),"Name":draft.name.trim()}),
                cx,
            )
        }
    }

    pub fn subscriptions_page(&self, cx: &mut Context<Self>) -> Div {
        let ready = !self.pending && !self.state.busy;
        match self.page {
            Page::AddSubscription => {
                let enabled = ready && !self.settings.add.url.trim().is_empty();
                let mut page = self.sheet("Add subscription", cx);
                for (field, label, placeholder) in [
                    (Field::SubscriptionUrl, "Subscription URL", "https://…"),
                    (
                        Field::SubscriptionName,
                        "Name (optional)",
                        "Use provider name",
                    ),
                ] {
                    page = page
                        .child(div().mt(px(8.)).pl(px(4.)).text_size(px(13.)).child(label))
                        .child(div().flex().h(px(36.)).child(self.text_field(
                            field,
                            placeholder,
                            cx,
                        )));
                }
                page.child(div().flex_1()).child(
                    commit(
                        if self.pending {
                            "Adding…"
                        } else {
                            "Add subscription"
                        },
                        enabled,
                    )
                    .when(enabled, |d| {
                        d.on_click(cx.listener(|this, _, _, cx| this.submit_subscription(cx)))
                    }),
                )
            }
            Page::RemoveSubscription => {
                let page = self.sheet("Remove subscription", cx);
                let Some(sub) = self
                    .state
                    .subscriptions
                    .iter()
                    .find(|s| s.name == self.settings.removing)
                else {
                    return page.child("This subscription is no longer in your list.");
                };
                let name = sub.name.clone();
                page.child(
                    div()
                        .id("remove-details")
                        .flex_1()
                        .overflow_y_scroll()
                        .p(px(7.))
                        .child(
                            div()
                                .font_weight(FontWeight::BOLD)
                                .child(format!("Remove {}?", sub.name)),
                        )
                        .child(div().mt(px(10.)).text_color(rgb(MUTED)).child(format!(
                            "This removes {} from Atlas. Your plan with the provider stays active.",
                            sub.count()
                        )))
                        .child(
                            div()
                                .mt(px(10.))
                                .text_color(rgb(DANGER))
                                .child(sub.warning.clone()),
                        ),
                )
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap(px(8.))
                        .child(
                            button("cancel")
                                .child("Cancel")
                                .on_click(cx.listener(|this, _, _, cx| this.back(cx))),
                        )
                        .child(
                            commit("Remove subscription", ready)
                                .flex_1()
                                .when(ready, |d| {
                                    d.bg(rgb(DANGER)).on_click(cx.listener(
                                        move |this, _, _, cx| {
                                            this.action(
                                                json!({"Action":"subRemove","Name":name}),
                                                cx,
                                            )
                                        },
                                    ))
                                }),
                        ),
                )
            }
            _ => {
                let subs = &self.state.subscriptions;
                let page = self.sheet("Subscriptions", cx);
                let mut list = div().id("subscriptions-list").flex_1().overflow_y_scroll();
                if subs.is_empty() {
                    list = list.child(
                        div()
                            .pt(px(35.))
                            .text_center()
                            .text_color(rgb(MUTED))
                            .child("Add a subscription to load servers."),
                    );
                }
                for (i, sub) in subs.iter().enumerate() {
                    list = list.child(self.subscription_row(sub, i, ready, cx))
                }
                page.child(list)
                    .child(commit("Add subscription", ready).when(ready, |d| {
                        d.on_click(cx.listener(|this, _, _, cx| {
                            this.error.clear();
                            this.page = Page::AddSubscription;
                            cx.notify()
                        }))
                    }))
            }
        }
    }

    fn subscription_row(
        &self,
        sub: &Subscription,
        i: usize,
        ready: bool,
        cx: &mut Context<Self>,
    ) -> Div {
        let tint = [RELAY, 0x89d8ce, 0xf1bb81][i % 3];
        let status = if sub.failed {
            "Update failed"
        } else {
            &sub.updated
        };
        let mut row = div()
            .flex()
            .items_center()
            .gap(px(4.))
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded(px(10.))
                    .size(px(34.))
                    .mr(px(5.))
                    .bg(rgba((tint << 8) | 0x20))
                    .child(icon("layers", 20., tint)),
            )
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .child(
                        div()
                            .font_weight(FontWeight::BOLD)
                            .truncate()
                            .child(sub.name.clone()),
                    )
                    .child(
                        div()
                            .text_size(px(11.))
                            .text_color(rgb(if sub.failed { DANGER } else { MUTED }))
                            .child(format!("{} · {status}", sub.count())),
                    ),
            );
        for (glyph, action) in [("refresh", "Update"), ("trash", "Remove")] {
            let name = sub.name.clone();
            let label = format!("{action} {name}");
            row = row.child(
                button((glyph, i))
                    .size(px(32.))
                    .justify_center()
                    .px_0()
                    .child(icon(glyph, 17., MUTED))
                    .aria_label(label.clone())
                    .tooltip(hint(label))
                    .when_else(
                        ready,
                        |d| {
                            d.on_click(cx.listener(move |this, _, _, cx| {
                                if glyph == "refresh" {
                                    this.action(json!({"Action":"subUpdate","Name":name}), cx)
                                } else {
                                    this.error.clear();
                                    this.settings.removing = name.clone();
                                    this.page = Page::RemoveSubscription;
                                    cx.notify();
                                }
                            }))
                        },
                        |d| d.tab_stop(false).opacity(0.5),
                    ),
            );
        }
        let mut item = div()
            .px(px(6.))
            .py(px(15.))
            .border_b_1()
            .border_color(rgba(0xffffff19))
            .child(row);
        if !sub.usage.is_empty() || !sub.expires.is_empty() {
            item = item.child(
                div()
                    .mt(px(10.))
                    .flex()
                    .justify_between()
                    .text_color(rgb(MUTED))
                    .text_size(px(11.))
                    .child(sub.usage.clone())
                    .when(!sub.expires.is_empty(), |d| {
                        d.child(format!("Expires {}", sub.expires))
                    }),
            );
        }
        if sub.limited {
            item = item.child(
                div()
                    .mt(px(8.))
                    .rounded_full()
                    .h(px(4.))
                    .bg(rgba(0xffffff14))
                    .child(
                        div()
                            .h_full()
                            .rounded_full()
                            .w(relative(sub.fraction))
                            .bg(rgb(tint)),
                    ),
            );
        }
        item
    }
}

impl Subscription {
    fn count(&self) -> String {
        format!(
            "{} server{}",
            self.servers,
            if self.servers == 1 { "" } else { "s" }
        )
    }
}
