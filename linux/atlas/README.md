# Atlas for Linux · GPUI prototype

Use a recent stable Rust toolchain and the [GPUI Linux dependencies](https://gpui.rs/docs/platforms/linux/).
The live build also needs Go, cgo and the [Linux development headers](../../README.md#install).
Run these commands from the repository root.

## Try the interface

```sh
cargo run --locked --manifest-path linux/atlas/Cargo.toml -- --demo
```

The demo uses sample data in memory. Click the logo, choose a default
route, change traffic mode with the gear, collapse Work or hover over a
pinned route. Try searching by country and switching between All, Saved
and Recent. Click a star to toggle a favorite. The waveform button uses
sample latencies in the demo. Escape goes back or closes the focused panel.

## Connect to Go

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
in the same directory. The regular build is unchanged. The tagged Go build
still compiles shared code that imports Fyne. GPUI draws the entire panel.

The Go parent owns the panel lock, tray command socket and Atlas state.
It sends newline-delimited JSON snapshots and commands to the child on
stdin. The child writes action requests to stdout. Logs go to stderr.
On KDE, the tray forwards root menu events over the existing command
socket. Atlas clears its contents while the menu is open. It keeps the
Wayland surface mapped until the menu closes so Plasma retains focus.

Wayland uses layer shell where available and falls back to compositor
placement. X11 uses a popup. Mixed-scale monitors and positioning on
compositors other than Hyprland and KDE need more testing.

The picker supports latency checks and Fastest available in the live build.
Add rules from service presets, installed apps or commands, or enter a
domain, URL, process path, IP address or subnet. Click a rule to edit its
name, match, group or destination, or to delete it. Use the group menu to
rename a group, change all its destinations or ungroup its rules.

Settings includes traffic mode, auto-switch, login startup, files and logs,
service restart when outdated, updates and local proxy address copying.
Installing a published release can replace the tagged dev executable and
switch back to the standard Linux panel.

Search and rule fields support click placement, drag selection, double-click
word selection and triple-click select all. Use arrows, Home and End with
Shift to select, or Ctrl+Left/Right to move by word. Ctrl+A/C/X/V select
all, copy, cut and paste a single line. Ctrl+Z undoes and Ctrl+Shift+Z
redoes edits in the focused field. Ctrl+U clears it. Tab switches between
name and group. Enter selects a unique search result.

## Tests

```sh
cargo test --locked --manifest-path linux/atlas/Cargo.toml
go test -tags gpui ./...
```
