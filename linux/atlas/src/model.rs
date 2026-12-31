use serde::Deserialize;
use std::collections::BTreeMap;

#[derive(Default, Deserialize, Clone)]
#[serde(default, rename_all = "PascalCase")]
pub struct State {
    pub status: String,
    pub auto: bool,
    pub experimental: bool,
    pub login: bool,
    pub outdated: bool,
    pub addresses: BTreeMap<String, String>,
    pub revision: String,
    pub icon: String,
    pub note: String,
    pub problem: String,
    pub default: String,
    pub busy: bool,
    pub connected: bool,
    pub foreground: bool,
    pub tun: bool,
    pub current: Target,
    pub subscriptions: Vec<Subscription>,
    pub servers: Vec<Server>,
    pub rules: Vec<Rule>,
}
#[derive(Default, Deserialize, Clone, PartialEq)]
#[serde(default, rename_all = "PascalCase")]
pub struct Subscription {
    pub name: String,
    pub servers: usize,
    pub updated: String,
    pub failed: bool,
    pub usage: String,
    pub fraction: f32,
    pub limited: bool,
    pub expires: String,
    pub warning: String,
}
#[derive(Default, Deserialize, Clone, PartialEq)]
#[serde(default, rename_all = "PascalCase")]
pub struct Target {
    pub group: String,
    pub name: String,
}
#[derive(Default, Deserialize, Clone)]
#[serde(default, rename_all = "PascalCase")]
pub struct Server {
    #[serde(flatten)]
    pub id: Target,
    pub label: String,
    pub flag: String,
    pub country: String,
    pub saved: bool,
    pub recent: i32,
    pub latency: String,
}
#[derive(Default, Deserialize, Clone)]
#[serde(default, rename_all = "PascalCase")]
pub struct Rule {
    pub key: String,
    pub value: String,
    pub title: String,
    pub alias: String,
    pub section: String,
    pub kind: String,
    pub group: String,
    pub server: String,
    pub direct: bool,
    pub blocked: bool,
}
impl State {
    pub fn groups(&self) -> BTreeMap<(bool, &str), Vec<&Rule>> {
        let mut groups = BTreeMap::new();
        for rule in &self.rules {
            groups
                .entry((rule.section.is_empty(), rule.section.as_str()))
                .or_insert_with(Vec::new)
                .push(rule);
        }
        groups
    }
    pub fn find(&self, target: &Target) -> Option<&Server> {
        self.servers.iter().find(|s| s.id == *target)
    }
}
impl Server {
    pub fn display(&self) -> String {
        format!("{} {}", self.flag, self.label).trim().to_owned()
    }
}

#[test]
fn atlas_wire_format() {
    let state: State = serde_json::from_str(include_str!("demo.json")).unwrap();
    assert_eq!(state.find(&state.current).unwrap().label, "Frankfurt");
    assert_eq!(state.groups().keys().next().unwrap().1, "Work");
    assert_eq!(state.groups()[&(true, "")].len(), 2);
}
