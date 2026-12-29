//! `state.json`: subscriptions, cached servers and the selected server.

use std::path::{Path, PathBuf};

use anyhow::{Context, Result, bail};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

use crate::paths;
use crate::share::Server;
use crate::subscription::Info;

const MAX_STATE: u64 = 64 << 20;
pub const MANUAL_GROUP: &str = "manual";

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct State {
    #[serde(default)]
    pub subscriptions: Vec<Subscription>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub manual: Vec<Server>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub selected: Option<Selection>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub hwid: String,

    #[serde(skip)]
    path: PathBuf,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Subscription {
    pub name: String,
    pub url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub user_agent: String,
    #[serde(default, skip_serializing_if = "std::collections::BTreeMap::is_empty")]
    pub headers: std::collections::BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub send_hwid: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub allow_http: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub updated_at: Option<DateTime<Utc>>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_error: String,
    #[serde(default)]
    pub info: Info,
    #[serde(default)]
    pub servers: Vec<Server>,
}

fn is_false(b: &bool) -> bool {
    !*b
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Selection {
    pub group: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub auto: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub auto_group: String,
}

/// A server with its position in the combined list.
#[derive(Debug, Clone)]
pub struct Entry {
    pub index: usize,
    pub group: String,
    pub server: Server,
}

impl std::fmt::Display for Entry {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "#{} {}/{}", self.index, self.group, self.server.name)
    }
}

impl State {
    pub fn load(dir: &Path) -> Result<Self> {
        let mut s = State {
            path: dir.join("state.json"),
            ..State::default()
        };
        let Some(data) = paths::read_optional(dir, "state.json", MAX_STATE)? else {
            return Ok(s);
        };
        let parsed: State =
            serde_json::from_slice(&data).map_err(|e| anyhow::anyhow!("state.json: {e}"))?;
        s = parsed;
        s.path = dir.join("state.json");
        Ok(s)
    }

    pub fn save(&self) -> Result<()> {
        let data = serde_json::to_vec_pretty(self)?;
        paths::write_atomic(&self.path, &data, 0o600)
            .with_context(|| format!("save {}", self.path.display()))
    }

    pub fn subscription(&self, name: &str) -> Option<&Subscription> {
        self.subscriptions.iter().find(|s| s.name == name)
    }

    pub fn subscription_mut(&mut self, name: &str) -> Option<&mut Subscription> {
        self.subscriptions.iter_mut().find(|s| s.name == name)
    }

    /// A stable random HWID, created on first use.
    pub fn device_id(&mut self) -> String {
        if self.hwid.is_empty() {
            use rand::RngCore;
            let mut b = [0u8; 16];
            rand::thread_rng().fill_bytes(&mut b);
            self.hwid = hex::encode(b);
        }
        self.hwid.clone()
    }

    /// All servers: subscriptions in order, then manual ones.
    pub fn entries(&self) -> Vec<Entry> {
        let mut out = Vec::new();
        let mut add = |group: &str, servers: &[Server]| {
            for s in servers {
                out.push(Entry {
                    index: out.len() + 1,
                    group: group.to_string(),
                    server: s.clone(),
                });
            }
        };
        for sub in &self.subscriptions {
            add(&sub.name, &sub.servers);
        }
        add(MANUAL_GROUP, &self.manual);
        out
    }

    pub fn current(&self) -> Option<Entry> {
        let sel = self.selected.as_ref()?;
        self.entries()
            .into_iter()
            .find(|e| e.group == sel.group && e.server.name == sel.name)
    }

    pub fn select(&mut self, e: &Entry) {
        self.selected = Some(Selection {
            group: e.group.clone(),
            name: e.server.name.clone(),
            auto: false,
            auto_group: String::new(),
        });
    }

    pub fn select_auto(&mut self, e: &Entry, group: &str) {
        self.selected = Some(Selection {
            group: e.group.clone(),
            name: e.server.name.clone(),
            auto: true,
            auto_group: group.to_string(),
        });
    }

    /// Resolves a query to every matching server: `*`, an index,
    /// `group/*`, `group/name`, or a unique case-insensitive substring.
    pub fn find_all(&self, query: &str) -> Vec<Entry> {
        let query = query.trim().trim_start_matches('#');
        let mut entries = self.entries();
        if query == "*" {
            return entries;
        }
        if let Ok(n) = query.parse::<usize>() {
            return if n >= 1 && n <= entries.len() {
                vec![entries[n - 1].clone()]
            } else {
                Vec::new()
            };
        }
        if let Some((group, name)) = self.scope(query) {
            entries.retain(|e| e.group == group);
            if name == "*" {
                return entries;
            }
            let (exact, partial) = match_entries(&entries, &name);
            return if !exact.is_empty() { exact } else { partial };
        }
        let q = query.to_lowercase();
        entries.retain(|e| e.server.name.to_lowercase().contains(&q));
        entries
    }

    /// Resolves a user query to one server. Accepted forms: list index,
    /// `group/name`, exact name, or a unique substring.
    pub fn find(&self, query: &str) -> Result<Entry> {
        let query = query.trim().trim_start_matches('#');
        let mut entries = self.entries();
        if entries.is_empty() {
            bail!("no servers yet; add a subscription with `proxy-router sub add <url>`");
        }
        if let Ok(n) = query.parse::<usize>() {
            if n < 1 || n > entries.len() {
                bail!("no server #{n} (have {})", entries.len());
            }
            return Ok(entries[n - 1].clone());
        }
        let mut name = query.to_string();
        if let Some((group, rest)) = self.scope(query) {
            entries.retain(|e| e.group == group);
            name = rest;
        }
        let (exact, partial) = match_entries(&entries, &name);
        for matches in [exact, partial] {
            match matches.len() {
                0 => continue,
                1 => return Ok(matches.into_iter().next().unwrap()),
                _ => {
                    let names: Vec<String> = matches.iter().map(|m| m.to_string()).collect();
                    bail!(
                        "{query:?} matches several servers:\n  {}",
                        names.join("\n  ")
                    );
                }
            }
        }
        bail!("no server matches {query:?}")
    }

    /// Validates a group and keeps the global server indices.
    pub fn group_entries(&self, group: &str) -> Result<Vec<Entry>> {
        if !group.is_empty() && group != MANUAL_GROUP && self.subscription(group).is_none() {
            bail!("no subscription named {group:?}");
        }
        let mut entries = self.entries();
        if !group.is_empty() {
            entries.retain(|e| e.group == group);
        }
        Ok(entries)
    }

    pub fn find_in_group(&self, query: &str, group: &str) -> Result<Entry> {
        if group.is_empty() {
            return self.find(query);
        }
        self.group_entries(group)?;
        let q = query.trim().trim_start_matches('#');
        let numeric = q.parse::<i32>().is_ok();
        let qualified = self.scope(q).is_some();
        let query = if numeric && !qualified {
            format!("{group}/{q}")
        } else {
            q.to_string()
        };
        let entry = self.find(&query)?;
        if entry.group != group {
            bail!("server {query:?} is not in subscription {group:?}");
        }
        Ok(entry)
    }

    /// Splits `group/name` when it starts with a known group (longest,
    /// because names may contain `/`).
    fn scope(&self, query: &str) -> Option<(String, String)> {
        let mut groups: Vec<&str> = vec![MANUAL_GROUP];
        groups.extend(self.subscriptions.iter().map(|s| s.name.as_str()));
        let mut best: Option<(String, String)> = None;
        for g in groups {
            let prefix = format!("{g}/");
            if let Some(rest) = query.strip_prefix(&prefix) {
                if best
                    .as_ref()
                    .map(|(b, _)| g.len() >= b.len())
                    .unwrap_or(true)
                {
                    best = Some((g.to_string(), rest.to_string()));
                }
            }
        }
        best
    }
}

fn match_entries(entries: &[Entry], query: &str) -> (Vec<Entry>, Vec<Entry>) {
    let q = query.to_lowercase();
    let mut exact = Vec::new();
    let mut partial = Vec::new();
    for e in entries {
        if e.server.name == query {
            exact.push(e.clone());
        } else if e.server.name.to_lowercase().contains(&q) {
            partial.push(e.clone());
        }
    }
    (exact, partial)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn server(name: &str) -> Server {
        Server {
            name: name.into(),
            protocol: "vless".into(),
            address: "a".into(),
            port: 1,
            link: None,
            outbound: serde_json::json!({"protocol": "vless", "settings": {"address": "a", "port": 1, "id": "i"}}),
            chain: Vec::new(),
            pool: None,
            warnings: Vec::new(),
        }
    }

    fn state() -> State {
        State {
            subscriptions: vec![
                Subscription {
                    name: "One".into(),
                    servers: vec![server("Germany"), server("London")],
                    ..Subscription::default()
                },
                Subscription {
                    name: "Two".into(),
                    servers: vec![server("Germany")],
                    ..Subscription::default()
                },
            ],
            manual: vec![server("Manual")],
            ..State::default()
        }
    }

    #[test]
    fn entries_index_globally() {
        let s = state();
        let e = s.entries();
        assert_eq!(e.len(), 4);
        assert_eq!(e[3].index, 4);
        assert_eq!(e[3].group, "manual");
    }

    #[test]
    fn finds_by_index_name_group_and_substring() {
        let s = state();
        assert_eq!(s.find("#2").unwrap().server.name, "London");
        assert_eq!(s.find("One/Germany").unwrap().group, "One");
        assert_eq!(s.find("Two/Germany").unwrap().group, "Two");
        assert_eq!(s.find("lon").unwrap().server.name, "London");
        assert!(s.find("Germany").is_err(), "duplicate names are ambiguous");
    }

    #[test]
    fn star_and_group_star() {
        let s = state();
        assert_eq!(s.find_all("*").len(), 4);
        assert_eq!(s.find_all("One/*").len(), 2);
    }

    #[test]
    fn group_scope_rejects_other_groups() {
        let s = state();
        assert!(s.find_in_group("London", "Two").is_err());
        assert_eq!(
            s.find_in_group("London", "One").unwrap().server.name,
            "London"
        );
    }

    #[test]
    fn round_trips_json() {
        let d = tempfile::tempdir().unwrap();
        let mut s = state();
        s.select(&s.entries()[0].clone());
        s.path = d.path().join("state.json");
        s.save().unwrap();
        let back = State::load(d.path()).unwrap();
        assert_eq!(back.subscriptions.len(), 2);
        assert_eq!(back.current().unwrap().server.name, "Germany");
    }
}
