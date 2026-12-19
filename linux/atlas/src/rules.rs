use super::*;
use crate::{
    picker::button,
    settings::{commit, option},
    view::{DANGER, MUTED, RELAY, row},
};
use serde::Deserialize;
use serde_json::json;
use std::collections::BTreeMap;

const KINDS: [&str; 4] = ["Services", "Apps", "CLI", "IP"];

#[derive(Default)]
pub struct Draft {
    pub revision: String,
    pub original: String,
    pub alias: String,
    pub section: String,
    pub section_focus: bool,
    pub direct: bool,
    pub target: Option<Target>,
    pub query: String,
    pub matched: Rule,
    pub kind: String,
    pub value: String,
    pub category: usize,
    original_section: String,
    candidate: Option<(String, String)>,
}
impl Draft {
    fn request(&self, action: &str) -> Value {
        let target = self.target.as_ref().cloned().unwrap_or_default();
        json!({
            "Action":action, "Key":self.original, "Revision":self.revision,
            "Kind":self.kind, "Value":self.value, "Alias":self.alias,
            "Section":self.section.trim(), "PreviousSection":self.original_section,
            "Direct":self.direct, "Group":target.group, "Name":target.name
        })
    }
    fn chosen(&self, state: &State) -> String {
        if self.direct {
            return "Direct".into();
        }
        self.target
            .as_ref()
            .map(|id| {
                state
                    .find(id)
                    .map(Server::display)
                    .unwrap_or_else(|| id.name.clone())
            })
            .unwrap_or("Choose…".into())
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Program {
    name: String,
    process: String,
}
#[derive(Default)]
pub struct Catalog {
    pub domains: BTreeMap<String, Option<Vec<String>>>,
    programs: BTreeMap<String, Vec<Program>>,
}
impl Catalog {
    pub fn load(&mut self, action: &str, value: Value) -> serde_json::Result<()> {
        if action == "catalog" {
            self.domains = serde_json::from_value(value)?
        } else {
            let mut list: Vec<Program> = serde_json::from_value(value)?;
            list.sort_by_cached_key(|p| p.name.to_lowercase());
            self.programs.insert(action.into(), list);
        }
        Ok(())
    }
}
impl Atlas {
    pub fn edit_rule(&mut self, rule: Rule, cx: &mut Context<Self>) {
        self.draft = Draft {
            revision: self.state.revision.clone(),
            original: rule.key.clone(),
            alias: rule.alias.clone(),
            section: rule.section.clone(),
            direct: rule.direct,
            target: (!rule.server.is_empty()).then(|| Target {
                group: rule.group.clone(),
                name: rule.server.clone(),
            }),
            matched: rule,
            ..Default::default()
        };
        self.page = Page::Editor;
        self.preview = None;
        self.error.clear();
        if self.draft.matched.kind == "Services" && self.catalog.domains.is_empty() {
            self.action(json!({"Action":"catalog"}), cx)
        }
        cx.notify()
    }
    pub fn edit_group(&mut self, name: &str, cx: &mut Context<Self>) {
        self.draft = Draft {
            revision: self.state.revision.clone(),
            original_section: name.into(),
            section: name.into(),
            section_focus: true,
            ..Default::default()
        };
        self.page = Page::Group;
        self.error.clear();
        self.preview = None;
        cx.notify()
    }
    pub fn start_match(&mut self, change: bool, cx: &mut Context<Self>) {
        if change {
            self.page = Page::Match;
            let rule = &self.draft.matched;
            let tab = KINDS.iter().position(|k| *k == rule.kind).unwrap_or(0);
            let initial = if rule.kind == "IP" || rule.key.starts_with("domain:") {
                rule.value.clone()
            } else {
                String::new()
            };
            self.category(tab, cx);
            self.draft.query = initial;
        } else {
            self.draft = Draft {
                revision: self.state.revision.clone(),
                ..Default::default()
            };
            self.page = Page::Add;
            self.category(0, cx)
        }
    }
    fn category(&mut self, index: usize, cx: &mut Context<Self>) {
        self.draft.category = index;
        self.draft.query.clear();
        self.input = Default::default();
        self.error.clear();
        let action = ["catalog", "apps", "commands", ""][index];
        if index == 0 && self.catalog.domains.is_empty()
            || (index == 1 || index == 2) && !self.catalog.programs.contains_key(action)
        {
            self.action(json!({"Action":action}), cx);
        }
        cx.notify()
    }
    fn validate(&mut self, kind: &str, value: &str, cx: &mut Context<Self>) {
        if self.pending || value.is_empty() {
            return;
        }
        self.draft.candidate = Some((kind.into(), value.into()));
        self.action(json!({"Action":"validate","Kind":kind,"Value":value}), cx)
    }
    pub fn validated(&mut self, rule: Rule, cx: &mut Context<Self>) {
        let Some((kind, value)) = self.draft.candidate.take() else {
            return;
        };
        if let Some(old) = self.state.rules.iter().find(|r| r.key == rule.key) {
            if self.page == Page::Add {
                self.edit_rule(old.clone(), cx);
                return;
            }
            if rule.key != self.draft.original {
                self.error = "This match already has a rule.".into();
                return;
            }
        }
        if self.page == Page::Add {
            // Backing out of an unsaved rule keeps the search, not its destination.
            self.draft = Draft {
                revision: self.state.revision.clone(),
                query: std::mem::take(&mut self.draft.query),
                category: self.draft.category,
                ..Default::default()
            };
        }
        // Preserve the original storage key until Go commits the replacement.
        self.draft.kind = kind;
        self.draft.value = value;
        self.draft.matched = rule;
        self.page = Page::Editor;
        self.draft.section_focus = false;
    }
    fn matches(&self) -> Vec<(String, String)> {
        let query = self.draft.query.trim().to_lowercase();
        match self.draft.category {
            0 => self
                .catalog
                .domains
                .iter()
                .filter(|(name, domains)| {
                    name.to_lowercase().contains(&query)
                        || domains
                            .iter()
                            .flatten()
                            .any(|d| d.to_lowercase().contains(&query))
                })
                .map(|(n, _)| (n.clone(), n.clone()))
                .collect(),
            1 | 2 => self
                .catalog
                .programs
                .get(if self.draft.category == 1 {
                    "apps"
                } else {
                    "commands"
                })
                .into_iter()
                .flatten()
                .filter(|p| {
                    let text = format!("{} {}", p.name, p.process).to_lowercase();
                    query
                        .split(|c: char| c.is_whitespace() || c == '-')
                        .all(|word| text.contains(word))
                })
                .map(|p| (p.name.clone(), p.process.clone()))
                .collect(),
            _ => vec![],
        }
    }
    pub fn submit_match(&mut self, cx: &mut Context<Self>) {
        let q = self.draft.query.trim().to_owned();
        let kind = KINDS[self.draft.category];
        let matches = self.matches();
        if kind == "IP" || kind == "Services" && q.contains('.') {
            self.validate(kind, &q, cx)
        } else if let Some((_, value)) = matches
            .iter()
            .find(|(name, val)| name.eq_ignore_ascii_case(&q) || val.eq_ignore_ascii_case(&q))
            .or_else(|| {
                if matches.len() == 1 {
                    matches.first()
                } else {
                    None
                }
            })
        {
            self.validate(if kind == "Services" { "Preset" } else { kind }, value, cx)
        } else if kind != "Services" && q.starts_with('/') {
            self.validate(kind, &q, cx)
        }
    }
    fn match_page(&self, cx: &mut Context<Self>) -> Div {
        let index = self.draft.category;
        let mut tabs = div().flex().gap(px(3.)).flex_shrink_0();
        for (i, name) in KINDS.iter().enumerate() {
            tabs = tabs.child(
                button(*name)
                    .role(Role::Tab)
                    .aria_label(*name)
                    .aria_selected(index == i)
                    .child(*name)
                    .h(px(32.))
                    .px(px(2.))
                    .flex_1()
                    .justify_center()
                    .text_size(px(12.))
                    .when(i == index, |d| d.bg(rgb(0x36344e)))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        if !this.pending {
                            this.category(i, cx);
                            this.focus_page(window, cx)
                        }
                    })),
            );
        }
        let hint = [
            "Search services or paste a URL",
            "Search installed apps",
            "Search commands or paths",
            "IP address or subnet",
        ][index];
        let page = self
            .sheet(
                if self.page == Page::Add {
                    "Add rule"
                } else {
                    "Change match"
                },
                cx,
            )
            .child(tabs)
            .child(self.text_field(input::Field::Match, hint, cx));
        let query = self.draft.query.trim().to_owned();
        if index == 3 {
            return page
                .child(
                    div()
                        .p(px(8.))
                        .text_color(rgb(MUTED))
                        .child("Use an IPv4 or IPv6 address, or a subnet such as 203.0.113.0/24."),
                )
                .child(
                    commit("Use address", !query.is_empty())
                        .on_click(cx.listener(|this, _, _, cx| this.submit_match(cx))),
                );
        }
        let list_id = SharedString::from(format!("matches-{index}-{query}"));
        let mut list = div().flex().flex_col().flex_1().min_h_0();
        if index == 0 && query.contains('.') || index != 0 && !query.is_empty() {
            let label = if index == 0 {
                format!("Route “{query}”")
            } else {
                format!("Use literal process “{query}”")
            };
            list = list.child(
                button("literal")
                    .text_color(rgb(RELAY))
                    .child(div().truncate().child(label))
                    .on_click(
                        cx.listener(move |this, _, _, cx| this.validate(KINDS[index], &query, cx)),
                    ),
            );
        }
        let items = self.matches();
        if items.is_empty() {
            list = list.child(row().justify_center().text_color(rgb(MUTED)).child(
                if self.pending {
                    "Loading…"
                } else {
                    "No matches"
                },
            ))
        }
        // The command inventory can contain thousands of executables.
        let results = uniform_list(
            list_id,
            items.len(),
            cx.processor(move |this, range: std::ops::Range<usize>, _, cx| {
                range
                    .map(|i| {
                        let (title, value) = items[i].clone();
                        let key = if index == 0 {
                            value.clone()
                        } else {
                            format!("process:{value}")
                        };
                        let assigned = this.state.rules.iter().find(|r| r.key == key);
                        button(("match", i))
                            .aria_label(format!("{title}, {value}"))
                            .child(this.icons.badge(
                                &value,
                                &title,
                                ["globe", "app", "terminal"][index],
                            ))
                            .w_full()
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .child(div().truncate().child(title))
                                    .when(index != 0, |d| {
                                        d.child(
                                            div()
                                                .text_size(px(10.))
                                                .text_color(rgb(MUTED))
                                                .truncate()
                                                .text_ellipsis_start()
                                                .child(value.clone()),
                                        )
                                    }),
                            )
                            .when_some(assigned, |d, r| {
                                d.child(
                                    div()
                                        .max_w(px(112.))
                                        .truncate()
                                        .text_color(rgb(MUTED))
                                        .child(if r.direct {
                                            "Direct".into()
                                        } else {
                                            r.server.clone()
                                        }),
                                )
                            })
                            .child(picker::icon("next", 14., MUTED))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.validate(
                                    if index == 0 { "Preset" } else { KINDS[index] },
                                    &value,
                                    cx,
                                )
                            }))
                    })
                    .collect::<Vec<_>>()
            }),
        )
        .flex_1();
        page.child(list.child(results))
    }
    fn navigate(
        &self,
        label: &'static str,
        detail: String,
        page: Page,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        option(label, detail).on_click(cx.listener(move |this, _, _, cx| {
            this.error.clear();
            this.picker = Default::default();
            this.page = page;
            cx.notify()
        }))
    }
    fn save_button(
        &self,
        title: &'static str,
        action: &'static str,
        enabled: bool,
        cx: &mut Context<Self>,
    ) -> Stateful<Div> {
        let ok = enabled && !self.pending && !self.state.revision.is_empty();
        commit(title, ok)
            .when(action == "delete", |d| d.bg(rgb(DANGER)))
            .when(ok, |d| {
                d.on_click(cx.listener(move |this, _, _, cx| {
                    let mut request = this.draft.request(action);
                    if this.page == Page::Ungroup {
                        request["Section"] = json!("")
                    }
                    this.action(request, cx)
                }))
            })
    }
    fn editor(&self, cx: &mut Context<Self>) -> Div {
        let d = &self.draft;
        let new = d.original.is_empty();
        let unavailable = d
            .target
            .as_ref()
            .is_some_and(|id| self.state.find(id).is_none());
        let label = |s: &'static str| {
            div()
                .pl(px(4.))
                .text_size(px(12.))
                .text_color(rgb(MUTED))
                .child(s)
        };
        self.sheet(if new { "New rule" } else { "Edit rule" }, cx)
            .child(label("Rule name"))
            .child(div().flex().h(px(36.)).child(self.text_field(
                input::Field::Name,
                &d.matched.title,
                cx,
            )))
            .child(label("Group"))
            .child(
                div()
                    .flex()
                    .gap(px(5.))
                    .h(px(36.))
                    .child(self.text_field(input::Field::Group, "Ungrouped", cx))
                    .child(
                        button("groups")
                            .aria_label("Choose existing group")
                            .h(px(36.))
                            .text_color(rgb(RELAY))
                            .child(picker::icon("folder", 18., RELAY))
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.page = Page::Groups;
                                cx.notify()
                            })),
                    ),
            )
            .child(
                option("Match", d.matched.title.clone())
                    .on_click(cx.listener(|this, _, _, cx| this.start_match(true, cx))),
            )
            .child(self.navigate("Destination", d.chosen(&self.state), Page::Destination, cx))
            .when(unavailable, |d| {
                d.child(
                    div()
                        .text_size(px(11.))
                        .text_color(rgb(DANGER))
                        .child("Server unavailable. Matching traffic is blocked."),
                )
            })
            .child(self.save_button(
                if new { "Add rule" } else { "Save changes" },
                "save",
                d.direct
                    || d.target.as_ref().is_some_and(|target| {
                        !unavailable
                            || self.state.rules.iter().any(|r| {
                                r.key == d.original
                                    && r.server == target.name
                                    && r.group == target.group
                            })
                    }),
                cx,
            ))
            .when(!new, |d| {
                d.child(
                    button("delete")
                        .h(px(30.))
                        .justify_center()
                        .text_color(rgb(DANGER))
                        .child("Delete rule…")
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.page = Page::Delete;
                            cx.notify()
                        })),
                )
            })
    }
    pub fn rules_page(&self, cx: &mut Context<Self>) -> Div {
        let d = &self.draft;
        let cancel = {
            button("cancel")
                .justify_center()
                .child("Cancel")
                .on_click(cx.listener(|this, _, _, cx| {
                    this.page = if this.page == Page::Delete {
                        Page::Editor
                    } else {
                        Page::Group
                    };
                    this.error.clear();
                    cx.notify()
                }))
        };
        match self.page {
            Page::Add | Page::Match => self.match_page(cx),
            Page::Editor => self.editor(cx),
            Page::Groups => {
                let mut list = div().id("groups").flex_1().overflow_y_scroll();
                for ((_, name), _) in self
                    .state
                    .groups()
                    .into_iter()
                    .filter(|((empty, _), _)| !*empty)
                    .chain(std::iter::once(((true, ""), vec![])))
                {
                    let label = if name.is_empty() { "Ungrouped" } else { name }.to_owned();
                    let key = name.to_owned();
                    list = list.child(
                        button(SharedString::from(format!("choose-{name}")))
                            .child(div().truncate().child(label))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.draft.section = key.clone();
                                this.back(cx)
                            })),
                    );
                }
                self.sheet("Choose group", cx).child(list)
            }
            Page::Domains => {
                let mut list = div().id("domains").flex_1().overflow_y_scroll();
                if self
                    .catalog
                    .domains
                    .get(&d.matched.key)
                    .and_then(Option::as_ref)
                    .is_none_or(Vec::is_empty)
                {
                    list = list.child(
                        row()
                            .text_color(rgb(MUTED))
                            .child("No cached domains for this service."),
                    );
                }
                for host in self
                    .catalog
                    .domains
                    .get(&d.matched.key)
                    .into_iter()
                    .flatten()
                    .flatten()
                {
                    let host = host.clone();
                    list = list.child(
                        button(SharedString::from(host.clone()))
                            .h(px(30.))
                            .child(div().truncate().child(host.clone()))
                            .on_click(cx.listener(move |_, _, _, cx| {
                                cx.write_to_clipboard(ClipboardItem::new_string(host.clone()))
                            })),
                    );
                }
                self.sheet("Service domains", cx).child(list)
            }
            Page::Delete => self
                .sheet("Delete rule?", cx)
                .child(div().truncate().child(if d.alias.trim().is_empty() {
                    d.matched.title.clone()
                } else {
                    d.alias.clone()
                }))
                .child("Traffic will follow the default routing policy.")
                .child(self.save_button("Delete rule", "delete", true, cx))
                .child(cancel),
            Page::Group => self
                .sheet("Edit group", cx)
                .gap(px(9.))
                .child("Group name")
                .child(div().flex().h(px(36.)).child(self.text_field(
                    input::Field::Group,
                    "Ungrouped",
                    cx,
                )))
                .child(self.save_button(
                    "Rename group",
                    "section",
                    !d.section.trim().is_empty() && d.section.trim() != d.original_section,
                    cx,
                ))
                .child(self.navigate(
                    "Change destination for all",
                    String::new(),
                    Page::GroupRoute,
                    cx,
                ))
                .child(self.navigate("Ungroup rules…", String::new(), Page::Ungroup, cx)),
            _ => {
                let remove = self.page == Page::Ungroup;
                let mut list = div().id("members").flex_1().overflow_y_scroll();
                for r in self
                    .state
                    .rules
                    .iter()
                    .filter(|r| r.section == d.original_section)
                {
                    list = list.child(div().truncate().child(if r.alias.is_empty() {
                        r.title.clone()
                    } else {
                        r.alias.clone()
                    }));
                }
                let message = if remove {
                    format!(
                        "Remove “{}” and keep its rules and destinations?",
                        d.original_section
                    )
                } else {
                    format!(
                        "Route every rule in “{}” through {}?",
                        d.original_section,
                        d.chosen(&self.state)
                    )
                };
                self.sheet(
                    if remove {
                        "Ungroup rules"
                    } else {
                        "Change group destination"
                    },
                    cx,
                )
                .child(div().max_h(px(100.)).overflow_hidden().child(message))
                .child(list)
                .child(self.save_button(
                    if remove { "Ungroup" } else { "Apply to all" },
                    if remove { "section" } else { "sectionTarget" },
                    true,
                    cx,
                ))
                .child(cancel)
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{Draft, Target};

    #[test]
    fn replacement_keeps_identity_and_revision() {
        let draft = Draft {
            revision: "rev1".into(),
            original: "domain:old.example".into(),
            kind: "IP".into(),
            value: "192.0.2.0/24".into(),
            section: " Work ".into(),
            target: Some(Target {
                group: "Office".into(),
                name: "Berlin".into(),
            }),
            ..Default::default()
        };
        let request = draft.request("save");
        assert_eq!(request["Revision"], "rev1");
        assert_eq!(request["Key"], "domain:old.example");
        assert_eq!(request["Kind"], "IP");
        assert_eq!(request["Value"], "192.0.2.0/24");
        assert_eq!(request["Section"], "Work");
        assert_eq!(request["Group"], "Office");
        assert_eq!(request["Name"], "Berlin");
    }
}
