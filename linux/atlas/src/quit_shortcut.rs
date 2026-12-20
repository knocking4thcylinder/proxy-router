use gpui::{Keystroke, Modifiers};
use serde::Deserialize;
use std::{
    env, fs,
    io::{Read, Write},
    os::unix::net::UnixStream,
    path::{Path, PathBuf},
    time::Duration,
};

pub struct QuitShortcut {
    modifier: Modifiers,
    claimed: bool,
}

impl Default for QuitShortcut {
    fn default() -> Self {
        Self {
            modifier: Modifiers::control(),
            claimed: false,
        }
    }
}

impl QuitShortcut {
    pub fn matches(&self, key: &Keystroke) -> bool {
        key.key == "q" && (key.modifiers == Modifiers::control() || key.modifiers == self.modifier)
    }

    pub fn label(&self) -> &'static str {
        // Keep accepting Mod+Q if delivered, but don't advertise a global
        // shortcut that might, for example, close the underlying window.
        if self.claimed {
            "Ctrl+Q"
        } else if self.modifier.alt {
            "Alt+Q"
        } else if self.modifier.platform {
            "Super+Q"
        } else {
            "Ctrl+Q"
        }
    }
}

fn parse_modifier(name: &str) -> Option<Modifiers> {
    match name.trim().to_ascii_lowercase().as_str() {
        "alt" | "mod1" => Some(Modifiers::alt()),
        "super" | "mod4" | "meta" => Some(Modifiers::super_key()),
        "ctrl" | "control" => Some(Modifiers::control()),
        _ => None,
    }
}

pub fn detect() -> Option<QuitShortcut> {
    if let Some(modifier) = ["PROXY_ROUTER_TRAY_MOD", "MODKEY"]
        .into_iter()
        .find_map(|name| parse_modifier(&env::var(name).ok()?))
    {
        return Some(QuitShortcut {
            modifier,
            claimed: false,
        });
    }
    if let Some(path) = hypr_socket() {
        let mut socket = connect(&path)?;
        socket.write_all(b"j/binds").ok()?;
        let mut reply = Vec::new();
        socket.take(MAX_REPLY).read_to_end(&mut reply).ok()?;
        return hypr_shortcut(&serde_json::from_slice::<Vec<Bind>>(&reply).ok()?);
    }
    let path = env::var_os("SWAYSOCK")
        .or_else(|| env::var_os("I3SOCK"))
        .map(PathBuf::from)
        .or_else(i3_socket)?;
    i3_shortcut(&get_config(connect(&path)?)?)
}

const MAX_REPLY: u64 = 2 << 20;

fn connect(path: &Path) -> Option<UnixStream> {
    let stream = UnixStream::connect(path).ok()?;
    let timeout = Some(Duration::from_millis(200));
    stream.set_read_timeout(timeout).ok()?;
    stream.set_write_timeout(timeout).ok()?;
    Some(stream)
}

fn hypr_socket() -> Option<PathBuf> {
    let root = PathBuf::from(env::var_os("XDG_RUNTIME_DIR")?).join("hypr");
    if let Ok(id) = env::var("HYPRLAND_INSTANCE_SIGNATURE")
        && !id.is_empty()
        && !id.contains('/')
    {
        return Some(root.join(id).join(".socket.sock"));
    }
    // A login item can inherit WAYLAND_DISPLAY without the instance ID.
    // Match the display instead of picking an arbitrary running session.
    let display = env::var("WAYLAND_DISPLAY").ok()?;
    let display = Path::new(&display).file_name()?.to_str()?;
    fs::read_dir(root).ok()?.flatten().find_map(|entry| {
        let lock = fs::read_to_string(entry.path().join("hyprland.lock")).ok()?;
        (lock.lines().nth(1) == Some(display)).then(|| entry.path().join(".socket.sock"))
    })
}

#[derive(Deserialize)]
struct Bind {
    modmask: u32,
    key: String,
    #[serde(default)]
    submap: String,
    #[serde(default)]
    non_consuming: bool,
}

fn hypr_shortcut(binds: &[Bind]) -> Option<QuitShortcut> {
    // Hyprland exposes resolved bindings, even for Lua configs, but has no
    // canonical $mainMod. Look for a clear preference among single modifiers.
    const SUPER: u32 = 64;
    const ALT: u32 = 8;
    let count = |mask| {
        binds
            .iter()
            .filter(|b| b.submap.is_empty() && b.modmask == mask)
            .count()
    };
    // A lone Alt+Tab or a near-tie isn't evidence of a primary modifier.
    let (alt, super_key) = (count(ALT), count(SUPER));
    let (mask, modifier) = if super_key >= 3 && super_key >= 2 * alt {
        (SUPER, Modifiers::super_key())
    } else if alt >= 3 && alt >= 2 * super_key {
        (ALT, Modifiers::alt())
    } else {
        return None;
    };
    let claimed = binds.iter().any(|b| {
        b.submap.is_empty()
            && b.modmask == mask
            && b.key.eq_ignore_ascii_case("q")
            && !b.non_consuming
    });
    Some(QuitShortcut { modifier, claimed })
}

fn i3_socket() -> Option<PathBuf> {
    use x11rb::{
        connection::Connection,
        protocol::xproto::{AtomEnum, ConnectionExt},
    };
    if env::var("WAYLAND_DISPLAY").is_ok_and(|s| !s.is_empty()) || env::var_os("DISPLAY").is_none()
    {
        return None;
    }
    let (conn, screen) = x11rb::connect(None).ok()?;
    let root = conn.setup().roots.get(screen)?.root;
    let atom = conn
        .intern_atom(true, b"I3_SOCKET_PATH")
        .ok()?
        .reply()
        .ok()?
        .atom;
    if atom == 0 {
        return None;
    }
    let reply = conn
        .get_property(false, root, atom, AtomEnum::ANY, 0, 256)
        .ok()?
        .reply()
        .ok()?;
    let path = PathBuf::from(String::from_utf8(reply.value).ok()?);
    path.is_absolute().then_some(path)
}

// Sway and i3 share the GET_CONFIG request and native-endian IPC header.
fn get_config(mut socket: UnixStream) -> Option<String> {
    let mut header = *b"i3-ipc\0\0\0\0\0\0\0\0";
    header[10..].copy_from_slice(&9u32.to_ne_bytes());
    socket.write_all(&header).ok()?;
    socket.read_exact(&mut header).ok()?;
    if &header[..6] != b"i3-ipc" || header[10..] != 9u32.to_ne_bytes() {
        return None;
    }
    let len = u32::from_ne_bytes(header[6..10].try_into().ok()?) as u64;
    if len > MAX_REPLY {
        return None;
    }
    #[derive(Deserialize)]
    struct Reply {
        config: String,
    }
    let mut body = vec![0; len as usize];
    socket.read_exact(&mut body).ok()?;
    let reply: Reply = serde_json::from_slice(&body).ok()?;
    Some(reply.config)
}

fn i3_shortcut(config: &str) -> Option<QuitShortcut> {
    let modifier = config.lines().find_map(|line| {
        let mut words = line.split_whitespace();
        if words.next()? != "set" || words.next()? != "$mod" {
            return None;
        }
        parse_modifier(words.next()?)
    })?;
    let claimed = config.lines().any(|line| {
        let mut words = line.split_whitespace();
        if words.next() != Some("bindsym") {
            return false;
        }
        let Some((key_mod, key)) = words
            .find(|word| !word.starts_with("--"))
            .and_then(|keys| keys.split_once('+'))
        else {
            return false;
        };
        key.eq_ignore_ascii_case("q")
            && (key_mod == "$mod" || parse_modifier(key_mod) == Some(modifier))
    });
    Some(QuitShortcut { modifier, claimed })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_quit_with_the_detected_modifier_or_control() {
        for (name, key) in [("Mod4", "super-q"), ("Mod1", "alt-q"), ("Ctrl", "ctrl-q")] {
            let shortcut = QuitShortcut {
                modifier: parse_modifier(name).unwrap(),
                claimed: false,
            };
            for input in ["q", "ctrl-q", "alt-q", "super-q", "ctrl-shift-q", "ctrl-w"] {
                assert_eq!(
                    shortcut.matches(&Keystroke::parse(input).unwrap()),
                    input == key || input == "ctrl-q",
                    "{name} {input}"
                );
            }
        }
        assert!(parse_modifier("unknown").is_none());
    }

    #[test]
    fn hyprland_prefers_the_main_submap_and_checks_for_conflicts() {
        let mut binds: Vec<Bind> = serde_json::from_str(
            r#"[
            {"modmask":64,"key":"LEFT"}, {"modmask":64,"key":"RETURN"},
            {"modmask":64,"key":"Q"}, {"modmask":8,"key":"TAB"},
            {"modmask":8,"key":"LEFT","submap":"resize"},
            {"modmask":65,"key":"q"}
        ]"#,
        )
        .unwrap();
        let shortcut = hypr_shortcut(&binds).unwrap();
        assert_eq!(shortcut.modifier, Modifiers::super_key());
        assert_eq!(shortcut.label(), "Ctrl+Q");
        binds[2].non_consuming = true;
        assert_eq!(hypr_shortcut(&binds).unwrap().label(), "Super+Q");
        binds[2].modmask = 8;
        assert!(hypr_shortcut(&binds).is_none());
        binds[0].modmask = 8;
        assert_eq!(hypr_shortcut(&binds).unwrap().label(), "Alt+Q");
    }

    #[test]
    fn sway_and_i3_read_the_loaded_modifier() {
        let cfg = "# set $mod Mod1\nset $mod Mod4\nbindsym $mod+Shift+q kill";
        assert_eq!(i3_shortcut(cfg).unwrap().label(), "Super+Q");
        let cfg = "set $mod Mod1\nbindsym --release $mod+q kill";
        let shortcut = i3_shortcut(cfg).unwrap();
        assert_eq!(shortcut.modifier, Modifiers::alt());
        assert_eq!(shortcut.label(), "Ctrl+Q");
        assert_eq!(i3_shortcut("set $mod Mod1").unwrap().label(), "Alt+Q");
        assert!(i3_shortcut("set $mod Mod3").is_none());
        assert!(i3_shortcut("# set $mod Mod4").is_none());
    }

    #[test]
    fn i3_ipc_reads_one_framed_reply() {
        let (client, mut server) = UnixStream::pair().unwrap();
        let body = br#"{"config":"set $mod Mod4"}"#;
        let mut header = *b"i3-ipc\0\0\0\0\0\0\0\0";
        header[6..10].copy_from_slice(&(body.len() as u32).to_ne_bytes());
        header[10..].copy_from_slice(&9u32.to_ne_bytes());
        server.write_all(&header).unwrap();
        server.write_all(body).unwrap();
        assert_eq!(get_config(client).as_deref(), Some("set $mod Mod4"));
        header[6..10].fill(0);
        let mut request = [0; 14];
        server.read_exact(&mut request).unwrap();
        assert_eq!(request, header);
    }
}
