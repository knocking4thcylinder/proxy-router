//! Tray-specific label helpers on top of the shared country model.

pub use proxy_router_core::country::{
    Country, Group, by_country, clean_display, clean_name, split_flag,
};

use proxy_router_core::subscription::clean;

/// DBus menu labels treat `_` as a mnemonic marker and reject control
/// characters; flags get extra padding because Qt measures them narrow.
pub fn menu_label(s: &str) -> String {
    let mut label = clean(s, 100).replace('_', "__");
    if label
        .chars()
        .any(|c| (0x1F1E6..=0x1F1FF).contains(&(c as u32)))
    {
        label.push_str("\u{2003}\u{2003}");
    }
    label
}

pub fn first_line(s: &str) -> String {
    s.trim().lines().next().unwrap_or("").to_string()
}

pub fn last_lines(s: &str, n: usize) -> String {
    let lines: Vec<&str> = s.trim().lines().collect();
    lines[lines.len().saturating_sub(n)..].join("\n")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn menu_labels_escape_mnemonics_and_pad_flags() {
        assert_eq!(menu_label("a_b"), "a__b");
        assert!(menu_label("🇩🇪 Germany").ends_with('\u{2003}'));
    }

    #[test]
    fn takes_the_first_and_last_lines() {
        assert_eq!(first_line("one\ntwo"), "one");
        assert_eq!(last_lines("one\ntwo\nthree", 2), "two\nthree");
    }
}
