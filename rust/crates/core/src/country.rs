//! Pure menu model: groups, countries and label cleaning. No DBus here.

use std::collections::HashMap;

use crate::{State, Subscription};

/// How many servers it takes before the menu splits by country.
pub const MIN_COUNTRY_SERVERS: usize = 15;

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Group {
    pub name: String,
    pub servers: Vec<String>,
    pub subscription: bool,
}

impl Group {
    pub fn from_state(state: &State) -> Vec<Group> {
        let mut out: Vec<Group> = state
            .subscriptions
            .iter()
            .map(|s: &Subscription| Group {
                name: s.name.clone(),
                servers: s.servers.iter().map(|s| s.name.clone()).collect(),
                subscription: true,
            })
            .collect();
        if !state.manual.is_empty() {
            out.push(Group {
                name: crate::state::MANUAL_GROUP.into(),
                servers: state.manual.iter().map(|s| s.name.clone()).collect(),
                subscription: false,
            });
        }
        out
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ServerRef {
    pub group: String,
    pub name: String,
    /// The name without its flag or a trailing `| country`.
    pub label: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Country {
    pub flag: String,
    pub name: String,
    pub servers: Vec<ServerRef>,
}

/// Splits servers by the flag they start with, biggest country first.
/// Returns `None` for a small list or fewer than two countries, where the
/// subscription submenus are easier to scan.
pub fn by_country(groups: &[Group]) -> Option<(Vec<Country>, Vec<ServerRef>)> {
    let total: usize = groups.iter().map(|g| g.servers.len()).sum();
    let mut index: HashMap<String, usize> = HashMap::new();
    let mut countries: Vec<Country> = Vec::new();
    let mut candidates: HashMap<String, HashMap<String, usize>> = HashMap::new();
    let mut other = Vec::new();

    for g in groups {
        for name in &g.servers {
            let (flag, rest) = split_flag(name);
            let Some(flag) = flag else {
                other.push(ServerRef {
                    group: g.name.clone(),
                    name: name.clone(),
                    label: clean_display(name),
                });
                continue;
            };
            let i = match index.get(&flag) {
                Some(i) => *i,
                None => {
                    let i = countries.len();
                    index.insert(flag.clone(), i);
                    countries.push(Country {
                        flag: flag.clone(),
                        name: flag.clone(),
                        servers: Vec::new(),
                    });
                    candidates.entry(flag.clone()).or_default();
                    i
                }
            };
            if let Some((_, after)) = rest.rsplit_once('|') {
                let after = after.trim();
                if !after.is_empty() {
                    *candidates
                        .entry(flag.clone())
                        .or_default()
                        .entry(after.to_string())
                        .or_default() += 1;
                }
            }
            countries[i].servers.push(ServerRef {
                group: g.name.clone(),
                name: name.clone(),
                label: rest,
            });
        }
    }

    if total < MIN_COUNTRY_SERVERS || countries.len() < 2 {
        return None;
    }

    for c in &mut countries {
        if let Some(names) = candidates.get(&c.flag) {
            let mut best = 0usize;
            let mut best_name = c.name.clone();
            for (name, count) in names {
                if *count > best || (*count == best && name < &best_name) {
                    best = *count;
                    best_name = name.clone();
                }
            }
            if best > 0 {
                c.name = best_name;
            }
        }

        let mut seen: HashMap<String, usize> = HashMap::new();
        for s in &mut c.servers {
            if let Some((before, after)) = s.label.rsplit_once('|')
                && after.trim() == c.name
                && !before.trim().is_empty()
            {
                s.label = before.trim().to_string();
            }
            *seen.entry(s.label.clone()).or_default() += 1;
        }
        for s in &mut c.servers {
            if seen.get(&s.label).copied().unwrap_or(0) > 1 {
                s.label = format!("{} · {}", s.label, s.group);
            }
        }
    }

    countries.sort_by(|a, b| {
        b.servers
            .len()
            .cmp(&a.servers.len())
            .then_with(|| a.name.cmp(&b.name))
    });
    Some((countries, other))
}

/// The ISO code and the rest of a name that starts with a flag emoji.
pub fn split_flag(s: &str) -> (Option<String>, String) {
    let mut chars = s.char_indices();
    let Some((_, a)) = chars.next() else {
        return (None, s.to_string());
    };
    let Some((b_at, b)) = chars.next() else {
        return (None, s.to_string());
    };
    if !is_regional(a) || !is_regional(b) {
        return (None, s.to_string());
    }
    let code = flag_code(a, b);
    (Some(code), s[b_at + b.len_utf8()..].trim().to_string())
}

fn is_regional(c: char) -> bool {
    (0x1F1E6..=0x1F1FF).contains(&(c as u32))
}

fn flag_code(a: char, b: char) -> String {
    let a = b'A' + (a as u32 - 0x1F1E6) as u8;
    let b = b'A' + (b as u32 - 0x1F1E6) as u8;
    String::from_utf8(vec![a, b]).unwrap_or_default()
}

/// Removes pictographs a menu font may not have and collapses the gaps.
pub fn clean_display(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for c in s.chars() {
        if is_emoji(c) {
            if !out.is_empty() && !out.ends_with(' ') {
                out.push(' ');
            }
        } else {
            out.push(c);
        }
    }
    let cleaned = out.split_whitespace().collect::<Vec<_>>().join(" ");
    if cleaned.is_empty() {
        s.trim().to_string()
    } else {
        cleaned
    }
}

fn is_emoji(c: char) -> bool {
    let u = c as u32;
    (0x1F000..=0x1FAFF).contains(&u)
        || (0x2600..=0x27BF).contains(&u)
        || (0x2B00..=0x2BFF).contains(&u)
        || matches!(u, 0xFE0F | 0x200D | 0x20E3)
}

/// The readable part of a server name, without its flag.
pub fn clean_name(s: &str) -> String {
    let (_, rest) = split_flag(s);
    clean_display(&rest)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn group(name: &str, servers: &[&str]) -> Group {
        Group {
            name: name.into(),
            servers: servers.iter().map(|s| s.to_string()).collect(),
            subscription: true,
        }
    }

    #[test]
    fn splits_flags_and_cleans_names() {
        let (flag, rest) = split_flag("🇩🇪 Germany | Berlin");
        assert_eq!(flag.as_deref(), Some("DE"));
        assert_eq!(rest, "Germany | Berlin");
        assert_eq!(clean_name("🚀 NeVPN"), "NeVPN");
        assert_eq!(clean_display("🌐 Авто"), "Авто");
    }

    #[test]
    fn small_lists_stay_in_subscription_submenus() {
        let groups = vec![group("A", &["🇩🇪 Germany", "🇫🇷 France"])];
        assert!(by_country(&groups).is_none());
    }

    #[test]
    fn splits_big_lists_by_country_and_strips_repeated_country() {
        let mut servers = Vec::new();
        for i in 0..10 {
            servers.push(format!("🇩🇪 DE {i} | Germany"));
        }
        for i in 0..6 {
            servers.push(format!("🇫🇷 FR {i} | France"));
        }
        let refs: Vec<&str> = servers.iter().map(String::as_str).collect();
        let (countries, other) = by_country(&[group("S", &refs)]).unwrap();
        assert!(other.is_empty());
        assert_eq!(countries.len(), 2);
        assert_eq!(countries[0].name, "Germany");
        assert_eq!(countries[0].servers[0].label, "DE 0");
        assert_eq!(countries[1].name, "France");
    }

    #[test]
    fn duplicate_labels_get_the_group() {
        let mut servers = Vec::new();
        for i in 0..8 {
            servers.push(format!("🇩🇪 DE {i} | Germany"));
        }
        for i in 0..8 {
            servers.push(format!("🇫🇷 FR {i} | France"));
        }
        let refs: Vec<&str> = servers.iter().map(String::as_str).collect();
        let groups = vec![group("One", &refs), group("Two", &["🇩🇪 DE 0 | Germany"])];
        let (countries, _) = by_country(&groups).unwrap();
        let de = &countries[0];
        let dup = de
            .servers
            .iter()
            .find(|s| s.label == "DE 0 · Two")
            .expect("duplicate label carries its group");
        assert_eq!(dup.group, "Two");
        assert_eq!(dup.name, "🇩🇪 DE 0 | Germany");
    }
}
