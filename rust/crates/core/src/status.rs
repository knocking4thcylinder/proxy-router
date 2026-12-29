//! `status.json`: what a running proxy-router is doing.

use std::path::Path;

use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

use crate::paths;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RunStatus {
    pub pid: i32,
    #[serde(default)]
    pub started: Option<DateTime<Utc>>,
    #[serde(default)]
    pub service: bool,
    /// "waiting" or "running".
    #[serde(default)]
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub waiting: String,
    /// "tun" or "proxy".
    #[serde(default)]
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tun: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub via: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub note: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub server: String,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub auto: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub socks: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub http: String,
    /// The generated config currently running, for `config` and debugging.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub config: String,
}

impl RunStatus {
    pub fn read(dir: &Path) -> Option<RunStatus> {
        let data = std::fs::read(paths::status_path(dir)).ok()?;
        serde_json::from_slice(&data).ok()
    }

    pub fn write(&self, dir: &Path) -> anyhow::Result<()> {
        let mut data = serde_json::to_vec_pretty(self)?;
        data.push(b'\n');
        paths::write_atomic(&paths::status_path(dir), &data, 0o600)
    }

    pub fn remove(dir: &Path) {
        let _ = std::fs::remove_file(paths::status_path(dir));
    }

    pub fn is_alive(&self) -> bool {
        alive(self.pid)
    }
}

pub fn alive(pid: i32) -> bool {
    if pid <= 0 {
        return false;
    }
    unsafe { libc::kill(pid, 0) == 0 }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn round_trips() {
        let d = tempfile::tempdir().unwrap();
        let st = RunStatus {
            pid: std::process::id() as i32,
            state: "running".into(),
            mode: "proxy".into(),
            socks: "127.0.0.1:10808".into(),
            ..Default::default()
        };
        st.write(d.path()).unwrap();
        let back = RunStatus::read(d.path()).unwrap();
        assert_eq!(back.pid, st.pid);
        assert_eq!(back.socks, st.socks);
        assert!(back.is_alive());
    }
}
