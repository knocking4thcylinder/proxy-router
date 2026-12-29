# proxy-router — Rust port

This is the Rust port of `proxy-router`, a subscription-based proxy client
with file-based routing. The Go project at the repository root stays intact
as the reference implementation and remains the shipped version.

The product is a **tray application with a CLI**, not a main-window GUI.
The Rust port follows that shape:

- `proxy-router` is the CLI and the service controller.
- `proxy-router tray` is the StatusNotifierItem tray (the KDE/GNOME
  AppIndicator menu), ported from `internal/cli/tray*.go`.
- `proxy-router-gui` is the tray popover: a 340px-wide, borderless GPUI
  panel opened by a left click and dismissed when it loses focus, like the
  Go project's Fyne splash window. It has a home page and a server picker.

The embedded Go Xray-core cannot be linked from Rust, so the port runs the
official `xray` binary as a sidecar. It now **downloads and verifies that
binary itself** on first use; you do not install Xray by hand.

## The popover

![Home](docs/panel-home.png)
![Server picker](docs/panel-servers.png)

## Status

Implemented:

- `config.yaml`, `routing.yaml` and `state.json` with the Go defaults,
  strict unknown-field checking and the same validation rules.
- Share links: `vless`, `vmess`, `trojan`, `ss`, `hysteria2`/`hy2`,
  `socks`/`socks5`, `http`/`https`, `wireguard`/`wg`.
- Xray JSON subscriptions, including provider "Auto" balancer entries.
- The outbound sanitizer: provider options are rebuilt from an allowlist,
  so certificates, socket marks, kernel WireGuard and reverse tunnels never
  reach Xray.
- Subscription fetch/decode: HTTPS by default, Happ user agent, `x-hwid`
  device headers, base64 and plain link lists, ANSI/control stripping, token
  redaction in errors.
- Xray config generation: inbounds, `proxy`/`direct`/`block`/`system`
  outbounds, `server:` targets, pools and balancers, DNS (DoH through the
  tunnel, direct resolvers for the servers themselves), fragmentation,
  noises, mux, interface binding, unique rule tags, `defaultFirst`.
- Xray provisioning: `xray install` downloads a pinned release and checks
  the release's SHA2-256; `start`/`run`/`tray` use it automatically.
  Geo files are downloaded when a rule needs them.
- CLI: `init`, `list`, `add`, `remove`, `use` (incl. `--fastest` by TCP
  handshake), `ping` (TCP handshake), `sub add/list/update/remove`, `config`
  (with `-q` validation through Xray), `run`, `start`, `stop`, `restart`,
  `status`, `logs`, `uninstall`, `geo update`, `xray install/status`,
  `tray`, `gui`.
- Tray: state icon, tooltip, Connect/Disconnect, server picker with country
  submenus and flag icons, pools, per-subscription and all-subscription
  updates, fastest available, mode display, copy proxy address, open rules/
  log/config folder, start-at-login, quit. Detached by default, with a
  single-instance lock and `tray.log`.
- GPUI tray popover: status/power header, selected server, mode row,
  auto-switch state, fastest/copy/log actions, and a server picker with
  country rows, flag codes, live latency, fastest card and scrolling list.
  Anchored 24px above/below the tray click, repositioned over X11, sized
  308px on home and 520px on the server page, closed on focus loss/Escape,
  and single-instance via `panel.sock` + `panel.sock.lock`.

Not ported yet (see [PORTING.md](PORTING.md)):

- TUN mode, kill switch, TUN DNS takeover, root confinement. The tray's
  "All Traffic (TUN)" entry is shown disabled rather than pretending.
- systemd/launchd service installation; `start` currently means a detached
  child process, not a managed login service.
- Real proxy latency/download speed and `ping --exit`. The current latency
  numbers are TCP handshakes, so they are a ranking signal, not the Go
  program's "real delay".
- Auto-switching, interface watching, resolve-and-pin server addresses.
- macOS tray/login item; the Linux StatusNotifierItem path is the one
  tested here.
- Shell completions, `--system-proxy`.

## Requirements

- Rust stable (2024 edition).
- Linux with StatusNotifierItem support for the tray (KDE Plasma, XFCE,
  Cinnamon; GNOME needs the AppIndicator extension). The popover is
  positioned through X11/XWayland, as the Go panel was. macOS is untested.
- No Xray install is needed: the first run downloads it.

### SteamOS / this machine

SteamOS ships no system compiler. The `cc` on `PATH` here is a conda
toolchain whose sysroot cannot see `/usr/lib`; `rust/.cargo/config.toml`
adds `-L/usr/lib` so GPUI can link `libxkbcommon`. On a normal Linux
install those flags are harmless.

The GPUI popover needs a GPU. In a sandbox without `/dev/dri`, use
SwiftShader from the Steam runtime (the tray inherits the environment when
it spawns the panel):

```sh
SWIFTSHADER=/home/deck/.local/share/Steam/steamrt64 ./run-gui.sh
```

## Build and run

```sh
cd rust
cargo build --release

# Start the proxy service, then put the tray in the system tray:
./target/release/proxy-router start
./target/release/proxy-router tray
```

Left-click the tray icon to open the popover; right-click for the menu.
The panel can also be opened from the menu's **Open Panel**.

`tray` detaches and leaves the icon in the tray; `tray --foreground` keeps
it attached to the terminal for debugging. The icon's menu is the primary
UI: Connect/Disconnect, server picker, group updates, copy address, rules,
log and login item.

Create a config, add a link and select it:

```sh
./target/release/proxy-router init
./target/release/proxy-router add 'vless://…@example.com:443?security=tls#DE'
./target/release/proxy-router use 1
./target/release/proxy-router start
```

For a quick start with the repository's local toolchain:

```sh
./dev.sh build --workspace
./dev.sh test --workspace
```

## Xray without a manual install

There is no Rust Xray-core library: Xray is written in Go, and Rust cannot
link it. Reimplementing every protocol and the JSON config surface would be
a different project. The port therefore supervises the official binary,
and provisions it for you:

```sh
./target/release/proxy-router xray install   # download + verify SHA2-256
./target/release/proxy-router xray status
```

`start`, `run` and the tray call the same path automatically if `xray` is
missing. It is installed under `<config>/bin/xray` (mode 0700).

Overrides:

- `PROXY_ROUTER_XRAY` — use an existing binary.
- `PROXY_ROUTER_XRAY_VERSION` — pin a release tag.
- `PROXY_ROUTER_NO_DOWNLOAD=1` — refuse implicit downloads.

## Layout

```
rust/
  crates/core/   proxy-router-core: config, rules, state, links, subscriptions, Xray builder
  crates/tray/   proxy-router-tray: StatusNotifierItem menu, icons, clipboard, autostart
  crates/cli/    proxy-router: command line, background process, Xray sidecar + installer
  crates/app/    proxy-router-gui: the 340px tray popover
  docs/          popover screenshots
  PORTING.md     architecture, module map, parity and remaining work
```

The tray and popover read `state.json`, `config.yaml` and `routing.yaml`
directly. Actions that need the service invoke the sibling `proxy-router`
binary (`PROXY_ROUTER_BIN` overrides the path), so there is exactly one
implementation of start/stop and subscription updates. The tray toggles
the popover through its single-instance socket and passes the tray click
coordinates as the anchor.

## Tests

```sh
./dev.sh test --workspace
```

54 tests: 46 core tests (defaults, strict YAML, link parsing, sanitization,
matching, state, country grouping, Xray generation), 4 tray tests (label
escaping, icon decoding, desktop-entry quoting, first/last lines) and 4 CLI end-to-end tests
(import/select/config, typo rejection, HTTPS enforcement, and a real
start/status/stop lifecycle against a stand-in Xray).

The tray was also exercised on the live KDE session: it registered with
`org.kde.StatusNotifierWatcher`, produced the country-grouped menu over
DBus, and its Connect/Disconnect items started and stopped a real Xray
26.10.31 instance listening on SOCKS/HTTP.

## Notes

- Writes are atomic and private (`0600`), matching the Go program's
  treatment of files that can contain credentials.
- Subscription errors and tray labels redact/strip provider-controlled text.
- The CLI refuses to listen beyond loopback without credentials unless
  `listen.allow_open: true`, exactly like the Go program.
