# Atlas for Linux

Atlas is the default Linux tray panel. Release and nightly builds bundle
the GPUI executable inside `proxy-router`. On first use the panel is written
to `$XDG_CACHE_HOME/proxy-router/atlas/proxy-router-atlas` (by default under
`~/.cache`). The launcher checks its contents on each launch and replaces a
stale or damaged copy. If the graphics driver or a missing library prevents
startup, the tray logs the failure in `panel.log`.

Right-click the icon for **Open** and **Quit Proxy Router**. Quitting
from the menu or **Settings → Quit tray** leaves the routing service
running. Escape goes back or dismisses the panel.

On standard desktops, the tray menu requests **Ctrl+O** and **Ctrl+Q**
hints. Some tray hosts hide shortcut hints. With Atlas focused, Ctrl+O
returns to the main panel and Ctrl+Q quits the tray. Neither is global.

On detected tiling desktops, Atlas omits both hints and leaves both
Ctrl shortcuts unbound. It infers the
primary modifier from Hyprland's active bindings or reads `set $mod` from
the loaded Sway or i3 configuration. Settings shows **Super+Q** or
**Alt+Q** when available. If detection fails on a tiling desktop or
the compositor already uses Mod+Q, the button appears without a shortcut.

To override detection, set `PROXY_ROUTER_TRAY_MOD` to `Super` or `Alt`.
Atlas also honors an exported `MODKEY`. For a desktop shortcut
that works with the panel hidden, bind `proxy-router tray --quit` in
your window manager.

## Build from source

Use a recent stable Rust toolchain and the [GPUI Linux dependencies](https://gpui.rs/docs/platforms/linux/).
The live build also needs Go, cgo and the [Linux development headers](../../README.md#install).
Run these commands from the repository root.

```sh
./build-linux.sh -o proxy-router .
./proxy-router --dir "$(mktemp -d)" panel --anchor 800,12
```

## Try the interface

```sh
cargo run --locked --manifest-path linux/atlas/Cargo.toml -- --demo
```

The demo uses sample data in memory. Click the logo, choose a default
route, change traffic mode with the gear, collapse Work or hover over a
pinned route. Try searching by country and switching between All, Saved
and Recent. Click a star to toggle a favorite. The waveform button uses
sample latencies in the demo. Escape goes back or closes the focused panel.

## Develop with a separate panel executable

```sh
cargo build --locked --manifest-path linux/atlas/Cargo.toml
go build -tags gpui -o linux/atlas/target/debug/proxy-router .
linux/atlas/target/debug/proxy-router panel
```

This uses your actual configuration. Power and traffic mode can start or
stop the service and prompt for authentication. To try the panel with an
empty configuration, run the following command and leave power off.

```sh
linux/atlas/target/debug/proxy-router --dir "$(mktemp -d)" panel --anchor 800,12
```

For tray testing, quit any running tray and start
`linux/atlas/target/debug/proxy-router tray --foreground`. Keep both binaries
in the same directory for `-tags gpui`. A plain Go build searches `PATH`
for the panel. Bundled builds always use their own copy.

The Go parent owns the panel lock, tray command socket and Atlas state.
It sends newline-delimited JSON snapshots and commands to the child on
stdin. The child announces `ready` on stdout when its window opens, then
writes action requests there. Logs go to stderr.
On KDE, the tray forwards root menu events over the existing command
socket. Atlas clears its contents while the menu is open. It keeps the
Wayland surface mapped until the menu closes so Plasma retains focus.

Wayland uses layer shell where available. For an anchored tray on a
compositor without layer shell, the launcher retries with an X11 popup
if a display is available. Otherwise the compositor places the window.
X11 repositions the popup as pages change height. Mixed-scale monitors and positioning on
compositors other than Hyprland and KDE need more testing.

The picker supports latency checks and Fastest available in the live build.
Add rules from service presets, installed apps or commands, or enter a
domain, URL, process path, IP address or subnet. Click a rule to edit its
name, match, group or destination, or to delete it. Use the group menu to
rename a group, change all its destinations or ungroup its rules.

In **Settings → Subscriptions**, add an HTTPS link, refresh individual
providers or **Update all**, and review affected routes before removal.
The **All traffic** switch changes between tunnel and proxy-only mode.
Settings also includes auto-switch, login startup, files and logs, service
updates for the next start and local proxy address copying.

Search and rule fields support click placement, drag selection, double-click
word selection and triple-click select all. Use arrows, Home and End with
Shift to select, or Ctrl+Left/Right to move by word. Ctrl+A/C/X/V select
all, copy, cut and paste a single line. Ctrl+Z undoes and Ctrl+Shift+Z
redoes edits in the focused field. Ctrl+U clears it. Tab and Shift+Tab move between controls.
Enter selects a unique search result. Click the clear button to empty
the search and keep typing.

## Tests

```sh
cargo test --locked --manifest-path linux/atlas/Cargo.toml
go test ./...
# Run the release checks, including the embedded executable
./build-linux.sh --test -o proxy-router .
```
