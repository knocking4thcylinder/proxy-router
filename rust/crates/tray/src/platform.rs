//! Desktop integration: icons, clipboard, autostart, opening files.

use std::fs::{File, OpenOptions};
use std::io::Write;
use std::os::fd::AsRawFd;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

use anyhow::{Context, Result, bail};
use include_dir::{Dir, include_dir};
use ksni::Icon;

use crate::model::split_flag;

static ICONS: Dir<'_> = include_dir!("$CARGO_MANIFEST_DIR/assets/icons");
static FLAGS: Dir<'_> = include_dir!("$CARGO_MANIFEST_DIR/assets/flags");

/// The tray's state icon (`on`, `waiting`, `off`, `alert`) decoded to the
/// ARGB32 pixmaps StatusNotifierItem wants.
pub fn state_icon(name: &str) -> Vec<Icon> {
    let Some(png) = ICONS.get_file(format!("{name}.png")) else {
        return Vec::new();
    };
    let Ok(img) = image::load_from_memory(png.contents()) else {
        return Vec::new();
    };
    let img = img.to_rgba8();
    let (w, h) = img.dimensions();
    let mut data = Vec::with_capacity((w * h * 4) as usize);
    for px in img.pixels() {
        let [r, g, b, a] = px.0;
        // ARGB32, network byte order.
        data.extend_from_slice(&[a, r, g, b]);
    }
    vec![Icon {
        width: w as i32,
        height: h as i32,
        data,
    }]
}

/// A round flag PNG for a menu item, or the globe.
pub fn flag_png(code: Option<&str>) -> Vec<u8> {
    if let Some(code) = code {
        let path = format!("{}.png", code.to_ascii_lowercase());
        if let Some(f) = FLAGS.get_file(&path) {
            return f.contents().to_vec();
        }
    }
    FLAGS
        .get_file("globe.png")
        .map(|f| f.contents().to_vec())
        .unwrap_or_default()
}

pub fn server_icon(name: &str) -> Vec<u8> {
    let (code, _) = split_flag(name);
    flag_png(code.as_deref())
}

/// Keeps a second tray from starting; the kernel releases the lock when
/// the process exits, crashes included.
pub struct TrayLock {
    _file: File,
}

pub fn try_lock(dir: &Path) -> Result<TrayLock> {
    let path = dir.join("tray.lock");
    let file = OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .mode(0o600)
        .open(&path)
        .with_context(|| format!("open {}", path.display()))?;
    let rc = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
    if rc != 0 {
        bail!("the tray is already running");
    }
    Ok(TrayLock { _file: file })
}

pub fn log_file(dir: &Path) -> Result<File> {
    OpenOptions::new()
        .create(true)
        .append(true)
        .mode(0o600)
        .open(dir.join("tray.log"))
        .with_context(|| format!("open {}/tray.log", dir.display()))
}

pub fn copy_text(s: &str) -> Result<()> {
    let mut candidates: Vec<(&str, Vec<&str>)> = Vec::new();
    if std::env::var_os("WAYLAND_DISPLAY").is_some() {
        candidates.push(("wl-copy", vec![]));
    }
    if std::env::var_os("DISPLAY").is_some() {
        candidates.push(("xclip", vec!["-selection", "clipboard"]));
        candidates.push(("xsel", vec!["--clipboard", "--input"]));
    }
    for (prog, args) in candidates {
        if !on_path(prog) {
            continue;
        }
        let mut child = Command::new(prog)
            .args(&args)
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .with_context(|| format!("start {prog}"))?;
        if let Some(stdin) = child.stdin.as_mut() {
            stdin.write_all(s.as_bytes())?;
        }
        if child.wait()?.success() {
            return Ok(());
        }
    }
    // KDE's Klipper is present on the Steam Deck even without the tools.
    for q in ["qdbus6", "qdbus"] {
        if !on_path(q) {
            continue;
        }
        let ok = Command::new(q)
            .args([
                "org.kde.klipper",
                "/klipper",
                "org.kde.klipper.klipper.setClipboardContents",
                s,
            ])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .map(|s| s.success())
            .unwrap_or(false);
        if ok {
            return Ok(());
        }
    }
    bail!("no clipboard tool: install wl-clipboard or xclip")
}

pub fn open_text(path: &Path) {
    let ok = if cfg!(target_os = "macos") {
        Command::new("open").arg("-t").arg(path).status()
    } else {
        Command::new("xdg-open").arg(path).status()
    };
    if ok.map(|s| !s.success()).unwrap_or(true) {
        open_folder(path.parent().unwrap_or_else(|| Path::new(".")));
    }
}

pub fn open_folder(dir: &Path) {
    let result = if cfg!(target_os = "macos") {
        Command::new("open").arg(dir).spawn()
    } else {
        Command::new("xdg-open").arg(dir).spawn()
    };
    if let Err(e) = result {
        notify(
            "Couldn't open the folder",
            &format!("{}: {e}", dir.display()),
        );
    }
}

pub fn notify(title: &str, body: &str) {
    let sent = Command::new("notify-send")
        .args(["-a", "proxy-router", title, body])
        .status()
        .map(|s| s.success())
        .unwrap_or(false);
    if !sent {
        eprintln!("{title}: {body}");
    }
}

pub fn panel_binary() -> Option<PathBuf> {
    let exe = std::env::current_exe().ok()?;
    let path = exe.parent()?.join("proxy-router-gui");
    path.is_file().then_some(path)
}

/// Is a panel process holding the single-instance lock?
pub fn panel_running(dir: &Path) -> bool {
    let path = dir.join("panel.sock.lock");
    let Ok(file) = OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .mode(0o600)
        .open(&path)
    else {
        return false;
    };
    let rc = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
    if rc == 0 {
        let _ = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_UN) };
        false
    } else {
        true
    }
}

pub fn panel_quit(dir: &Path) {
    if let Ok(mut s) = std::os::unix::net::UnixStream::connect(dir.join("panel.sock")) {
        let _ = s.write_all(b"quit");
    }
}

fn spawn_panel(dir: &Path, anchor: Option<(i32, i32)>) -> Result<()> {
    let path =
        panel_binary().ok_or_else(|| anyhow::anyhow!("proxy-router-gui is not installed"))?;
    let log = OpenOptions::new()
        .create(true)
        .append(true)
        .mode(0o600)
        .open(dir.join("panel.log"))?;
    let mut cmd = Command::new(path);
    cmd.arg("--dir").arg(dir);
    if let Some((x, y)) = anchor {
        cmd.arg("--anchor").arg(format!("{x},{y}"));
    }
    cmd.stdin(Stdio::null())
        .stdout(Stdio::from(log.try_clone()?))
        .stderr(Stdio::from(log));
    cmd.spawn().context("start panel")?;
    Ok(())
}

/// Tray activate: close the open panel, or open one at the click point.
pub fn toggle_panel(dir: &Path, x: i32, y: i32) {
    if panel_running(dir) {
        panel_quit(dir);
        return;
    }
    if let Err(e) = spawn_panel(dir, Some((x, y))) {
        notify("Couldn't open the panel", &format!("{e:#}"));
    }
}

/// Menu "Open Panel": open one where the WM puts it, unless one is open.
pub fn open_panel(dir: &Path, anchor: Option<(i32, i32)>) {
    if panel_running(dir) {
        return;
    }
    if let Err(e) = spawn_panel(dir, anchor) {
        notify("Couldn't open the panel", &format!("{e:#}"));
    }
}

fn autostart_path() -> PathBuf {
    let base = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .or_else(|| std::env::var_os("HOME").map(|h| PathBuf::from(h).join(".config")))
        .unwrap_or_else(|| PathBuf::from("."));
    base.join("autostart").join("proxy-router-tray.desktop")
}

pub fn autostart_enabled() -> bool {
    autostart_path().is_file()
}

pub fn set_autostart(on: bool, exe: &Path, dir: &Path) -> Result<()> {
    if cfg!(target_os = "macos") {
        bail!("the macOS login item is not ported yet");
    }
    let path = autostart_path();
    if !on {
        match std::fs::remove_file(&path) {
            Ok(()) => return Ok(()),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
            Err(e) => return Err(e).with_context(|| format!("remove {}", path.display())),
        }
    }
    let qexe = desktop_exec_arg(&exe.to_string_lossy())?;
    let qdir = desktop_exec_arg(&dir.to_string_lossy())?;
    let entry = format!(
        "[Desktop Entry]\nType=Application\nName=proxy-router\nComment=Tray icon for proxy-router\nExec={qexe} --dir {qdir} tray --foreground\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
    );
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)?;
    }
    proxy_router_core::paths::write_atomic(&path, entry.as_bytes(), 0o644)
}

/// Quotes one Exec argument: a desktop entry is a string value with its
/// own escapes, so backslashes are doubled after escaping.
fn desktop_exec_arg(s: &str) -> Result<String> {
    if s.chars().any(|c| c.is_control()) {
        bail!("{s:?} can't go in a desktop entry: it contains control characters");
    }
    let escaped = s
        .replace('\\', "\\\\")
        .replace('"', "\\\"")
        .replace('`', "\\\\`")
        .replace('$', "\\\\$")
        .replace('%', "%%");
    Ok(format!("\"{escaped}\""))
}

pub fn on_path(prog: &str) -> bool {
    std::env::var_os("PATH")
        .map(|p| std::env::split_paths(&p).any(|d| d.join(prog).is_file()))
        .unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn quotes_exec_arguments() {
        assert_eq!(desktop_exec_arg("/a b/c").unwrap(), "\"/a b/c\"");
        assert!(desktop_exec_arg("a\nb").is_err());
        assert_eq!(desktop_exec_arg("100%").unwrap(), "\"100%%\"");
    }

    #[test]
    fn icon_assets_decode() {
        let pixmap = state_icon("on");
        assert_eq!(pixmap.len(), 1);
        assert!(pixmap[0].width > 0);
        assert!(
            pixmap[0].data.chunks(4).any(|px| px[3] != 0),
            "the tray icon must not be fully transparent"
        );
        assert!(!flag_png(Some("DE")).is_empty());
        assert!(!flag_png(None).is_empty());
    }
}
