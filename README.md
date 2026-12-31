<img src="assets/icon.svg" width="64" height="64" alt="">

# proxy-router

A cross-platform proxy client powered by an embedded Xray-core, with native
Atlas tray panels on Linux (GPUI), macOS (SwiftUI), and Windows (WinUI 3)
plus a full CLI.

- **Single binary** — Xray-core is built in, nothing else to install.
- **Subscriptions & share links** — VLESS, VMess, Trojan, Shadowsocks (incl. 2022), Hysteria2, WireGuard, SOCKS, HTTP(S), and Xray JSON configs (Remnawave, Marzban, Happ).
- **Per-app & service routing** — send different apps, CLI tools, services, domains, or IPs through different servers (or direct) over one TUN interface.
- **YAML routing rules & pools** — custom rules, geosite/geoip matching, and health-checked server pools.
- **TUN mode with kill switch** — capture all system traffic without proxy env vars, with automatic DNS routing and Tailscale coexistence.
- **Latency/speed testing & auto-switching (experimental)** — detect stalled connections and fail over automatically.

## Install

### Install a release

**Linux (amd64 / arm64) and macOS (arm64):**

```sh
curl -fsSL https://github.com/knocking4thcylinder/proxy-router/releases/latest/download/install.sh | sh
```

The installer verifies `SHA256SUMS` and installs to `~/.local/bin`. Pass
`sh -s -- v0.1.0` to pin a version, `sh -s -- nightly` for the latest
nightly, or set `BINDIR` to install elsewhere.

**Windows (amd64 / arm64):**

Download the matching `.zip` from the
[latest release](https://github.com/knocking4thcylinder/proxy-router/releases/latest)
and extract it. See [windows/atlas/README.md](windows/atlas/README.md) for
the Atlas runtime and Wintun requirements.

Release builds are published for all five targets when a `v*` tag is
pushed; pushes to `master` (and a daily job) update the rolling
[nightly prerelease](#nightly-builds).

### Nix (Linux & macOS)

The flake builds the Go client with embedded Xray and the native Atlas panel
(GPUI on x86_64/ARM64 Linux, SwiftUI on Apple Silicon macOS). With flakes
enabled, launch the tray from GitHub:

```sh
nix run github:knocking4thcylinder/proxy-router
```

From a local checkout:

```sh
nix run .                     # start the tray
nix run . -- --help           # pass arguments to the Go CLI
nix run . -- tray --foreground
nix build                     # ./result/bin/proxy-router
nix profile install .         # keep the binary and shell completions installed
nix flake check               # run the Rust and Go package tests
nix develop                   # Go, Rust and native panel dependencies
```

Prebuilt Linux and macOS binaries for `master` are published to Cachix (`k4c`). Pass
`--accept-flake-config` to `nix` commands, or add the cache to your NixOS
configuration so rebuilds download prebuilt binaries instead of compiling Rust:

```nix
nix.settings = {
  extra-substituters = [ "https://k4c.cachix.org" ];
  extra-trusted-public-keys = [
    "k4c.cachix.org-1:I4wmxAhYUMniuOrKl/jQhjPl5i6xFRj5I+DVAWgHKlg="
  ];
};
```

When building locally from source, Atlas Cargo dependencies are cached in a
separate `crane` derivation keyed on `Cargo.toml`/`Cargo.lock`, so edits to
`linux/atlas/src/` only recompile the Atlas crate itself. To preview the panel
with sample data, run `nix run .#atlas -- --demo`.

### Build from source

**Linux** (bundles the [Atlas GPUI panel](linux/atlas/README.md); requires
Go, a recent stable Rust toolchain, and the dev headers below):

```sh
# Debian / Ubuntu
sudo apt install build-essential pkg-config libgl1-mesa-dev libwayland-dev \
  libx11-dev libxcursor-dev libxi-dev libxrandr-dev libxinerama-dev \
  libxxf86vm-dev libxkbcommon-dev libxkbcommon-x11-dev libxcb1-dev \
  libfontconfig1-dev libfreetype6-dev

# Arch / SteamOS
sudo pacman -S --needed base-devel pkgconf mesa wayland libx11 \
  libxcursor libxi libxrandr libxinerama libxxf86vm libxkbcommon \
  libxkbcommon-x11 libxcb fontconfig freetype2

./build-linux.sh -o proxy-router .
```

**macOS 13+** (bundles the SwiftUI Atlas panel; requires Xcode command line
tools):

```sh
./build-macos.sh -o proxy-router .
```

**Windows:** see [windows/atlas/README.md](windows/atlas/README.md) for
building the WinUI 3 panel and bundling it with `go build -tags winui`.

**Go-only / headless builds:**

```sh
# Linux (looks for proxy-router-atlas on PATH)
go install github.com/knocking4thcylinder/proxy-router@latest

# CLI-only, no tray or panel
CGO_ENABLED=0 go install github.com/knocking4thcylinder/proxy-router@latest
```

### Build in Docker or Podman

`Dockerfile` builds the Linux binary with Atlas included on Debian slim
(for a portable glibc baseline) and exports only the binary:

```sh
# Podman
podman build --output type=local,dest="$HOME/.local/bin" .

# Docker
docker buildx build --platform linux/amd64 \
  --output=type=local,dest="$HOME/.local/bin" .
```

The machine running the binary still needs a graphics driver, Wayland/X11
runtime libraries, `libxcb`, `libxkbcommon`, and `libxkbcommon-x11`. On
Arch or SteamOS, `Containerfile.arch` builds against Arch packages instead
(linked against Arch's glibc).

## Quick start

Add a subscription, pick a server, and start:

```sh
proxy-router sub add 'https://panel.example.com/api/sub/TOKEN'
proxy-router list                # servers, * = selected
proxy-router ping                # latency through every server
proxy-router use --fastest       # or: use 3 / use "Germany" / use "My VPN/🇩🇪 Germany"
proxy-router start               # background service: SOCKS5 on :10808, HTTP on :10809
proxy-router start --tun         # or capture all traffic (asks for sudo)
proxy-router status
```

Then open the desktop tray and control panel:

```sh
proxy-router tray
```

In proxy mode, point apps at `socks5://127.0.0.1:10808` or
`http://127.0.0.1:10809` (e.g. `export https_proxy=http://127.0.0.1:10809`).
In TUN mode no proxy configuration is needed.

## Desktop app & tray

Run `proxy-router tray` to put the icon in your system tray (or macOS menu
bar). It stays running after you close the terminal; quitting the tray
leaves the background service running on Linux and macOS.

Left-click the icon to toggle Atlas. Right-click for **Open** and
**Quit Proxy Router**. Builds without Atlas keep the full tray menu.

- **Linux & macOS** — Atlas is the native panel (GPUI on Linux, SwiftUI on
  macOS). If Atlas cannot open a window,
  the error is logged to `panel.log`. See
  [linux/atlas/README.md](linux/atlas/README.md) for Linux details and
  keyboard shortcuts.
- **Windows** — run `proxy-router.exe panel` to open the WinUI 3 panel or
  `proxy-router.exe tray` to start it hidden in the notification area. The
  tray owns its routing worker, so quitting it stops that worker. See
  [windows/atlas/README.md](windows/atlas/README.md) for runtime
  requirements and limitations.

In **Atlas**:

- Click the logo to connect or disconnect.
- Click **Default route** to choose **Direct** or a server for unmatched
  traffic, search by name/country/subscription, star favorites, measure
  latency, or pick **Fastest available** (with experimental auto-switching).
- Open **Settings → Subscriptions** to add an HTTPS link and an optional
  name, refresh one provider or **Update all**, or remove a subscription.
  A failed refresh keeps cached servers. Removing a subscription clears
  its selected server and blocks rules pinned to its servers until you
  reassign them. It does not cancel the provider plan.
- Turn on **All traffic** in **Settings** to enable [app routing](#app-routing).
  Turn it off for proxy-only mode.
- Use **Start tray at login** in Settings to launch on
  login. Keep the binary in a stable location (e.g. `~/go/bin`).

On Linux, the tray works on KDE Plasma (including Steam Deck desktop mode),
XFCE, Cinnamon, and other StatusNotifierItem hosts; GNOME needs the
*AppIndicator and KStatusNotifierItem Support* extension.

On Linux and macOS, the tray can authorize TUN connect/disconnect via a
scoped `/etc/sudoers.d/proxy-router` rule (created after an authorized TUN
start/restart). Mode switches, updates, restarts, and uninstall still prompt
for a password. See [packaging/README.md](packaging/README.md) for the
privilege model.

### App routing

With **All traffic** enabled, you can route services (like Gemini and
YouTube), desktop apps, CLI tools, custom domains, or IP addresses/subnets
through specific servers or **Direct** at the same time — without changing
your default route.

Click **Add rule** and choose a tab:

- **Apps** — installed desktop apps (matches the bundle and helpers on
  macOS, or the executable name on Linux and Windows). Use manual entry for apps
  behind shared launchers.
- **CLI** — executables on `PATH`, common install directories, and T3's
  managed tool directories (including **Antigravity CLI · T3**, which
  tracks T3's Antigravity versions folder).
- **Services** — presets from the bundled/refreshed catalog (44 services
  refreshed from [V2Fly](https://github.com/v2fly/domain-list-community)
  every 24 hours; disable with `auto_update_domains: false` or
  `--no-update`), or a custom hostname/URL (includes subdomains).
- **IP** — IPv4/IPv6 address or CIDR subnet (e.g. `203.0.113.0/24`).

Click an existing rule in Atlas to edit its name, group, match, or
destination, or to delete it. Group headings collapse, and their **…**
menu lets you rename, ungroup, or apply a destination to every member.

Priority order (TUN traffic only): explicit [routing rules](#routing-rules),
custom domains (most specific first), service presets, IP/CIDR (longest
prefix first), then executable matches. If a pinned server disappears or
becomes ambiguous, matching traffic is blocked until you re-assign it.

During an app update, **All traffic** checks the socket owner once per
connection. Protected rules follow common replacements, including deleted
Linux executables, backup names, changes to a version directory and
Windows `Update.exe` helpers in recognized app folders. Direct exceptions
do not follow these replacements. If a non-Direct process rule is active
and the owner is unknown, or an exact executable name appears at an
unexpected path, otherwise unmatched traffic is blocked. This can also
affect unrelated programs with the same filename.

A separate installer or system update service can have its own identity.
Give it a rule of its own or use a server as your default route. For the
strictest policy, use `default: block` in [routing.yaml](#routing-rules)
and review explicit Direct rules and [kill switch exemptions](#kill-switch).
Proxy-only mode covers only programs that use the proxy.

Run `proxy-router config --tun -q` to validate, `proxy-router status` to
see loaded/blocked counts, or `sudo proxy-router run --foreground --tun -vv`
to log matched rules.

## Background service

On Linux and macOS, `proxy-router start` (and `run` without
`--foreground`) installs and starts a persistent background service that
restarts on crash and starts automatically:

| Mode | Runs as | Starts | macOS | Linux |
| --- | --- | --- | --- | --- |
| proxy (default) | you | at login | LaunchAgent | systemd user unit |
| TUN (`--tun`) | root | at boot | LaunchDaemon | systemd system unit |

- Changes to `use`, `sub update`, `config.yaml`, and `routing.yaml` apply
  live.
- After rebuilding locally, choose **Update service** in Settings to copy
  the build for the next start. An explicit `proxy-router restart` interrupts
  the current session.
- At boot or login, TUN mode waits for a network connection and for any
  other VPN to disconnect.
- For foreground debugging, use `proxy-router run --foreground` (or
  `sudo proxy-router run --tun --foreground`) and stop with Ctrl-C.
- Logs go to `~/.config/proxy-router/proxy-router.log` (`proxy-router logs -f`).

See [packaging/README.md](packaging/README.md) for details on what runs as
root and the optional Linux polkit policy.

## Updates

`proxy-router update` checks GitHub, downloads the archive for your
platform, verifies its SHA-256 against `SHA256SUMS`, and replaces the CLI
and installed service binaries. **Running sessions keep routing with the
current build until the next start.** Use `proxy-router status` to see the
running version.

```sh
proxy-router update --check     # check only
proxy-router update             # latest on this binary's channel
proxy-router update nightly     # switch to nightly builds (or --channel nightly)
proxy-router update stable      # switch back to releases (or --channel stable)
proxy-router update v0.2.0      # pin a version
proxy-router update --force     # reinstall or downgrade
```

In the desktop app, choose **Settings → Check for app updates**. If an update is available, choose **Install update**.
The Linux and macOS tray can reopen independently of the service. On
Windows, the tray keeps its routing worker and firewall filters active
until you disconnect, then reopens with the new build.

While connected, update checks and downloads follow TUN routing or use
the running local HTTP or SOCKS proxy in proxy-only mode. If that proxy
fails, the updater fails without retrying directly.

On Linux, binary updates leave the systemd unit in place. At your next
planned TUN connection, run `proxy-router start --tun` to apply the
[process lookup permissions](packaging/README.md#linux-process-lookup).

### Nightly builds

Every push to `master` (and a daily scheduled run) rebuilds the rolling
[nightly prerelease](https://github.com/knocking4thcylinder/proxy-router/releases/tag/nightly)
with version format `v0.1.3-nightly.20261118.42.abc1234`. Nightly installs
keep tracking the nightly channel automatically.

```sh
curl -fsSL https://github.com/knocking4thcylinder/proxy-router/releases/download/nightly/install.sh | sh -s -- nightly
```

### Automatic updates

Automatic updates are enabled by default in `config.yaml` (local `dev-*`
builds are never replaced):

```yaml
auto_update:
  enabled: true
  interval: 24h
  channel: auto   # auto (follows this build), stable, or nightly
```

Set `enabled: false` or `interval: 0` to turn them off.

## Commands

| Command | Description |
| --- | --- |
| `sub add <url> [-n name] [--user-agent UA] [-H 'K: V'] [--hwid] [--allow-http]` | add a subscription |
| `sub list [--show-url]` | list subscriptions, traffic, expiry, and optionally URLs |
| `sub update [name...] [--allow-http]` | refresh subscriptions (all by default) |
| `sub remove <name>` | remove a subscription |
| `add <link>...` / `add -` | add servers from share links (or stdin) |
| `remove <server>` | remove a manually added server |
| `list [-g group] [-v]` | list servers; `-v` shows warnings |
| `use <server> [-g group]` / `use --fastest [-g group] [--exhaustive]` | pick a server or test candidates and enable [auto-switching](#auto-switching-experimental) |
| `ping [server...] [-g group] [-j n] [--exit] [-q] [--speed]` | test latency (and optionally download speed or exit country) |
| `start [--tun \| --no-tun] [--force] [--no-update] [-v]` | start the background service |
| `stop` | stop the service and disable autostart until `start` |
| `restart` | restart the service (picks up a rebuilt binary) |
| `status` | show running state, mode, server, and listen addresses |
| `logs [-f] [-n lines]` | view or follow the service log |
| `uninstall` | remove the service (keeps config and servers) |
| `update [version\|channel] [--channel stable\|nightly] [--check] [--force] [--sync-services]` | update proxy-router and installed services |
| `tray` | start the tray / menu bar icon |
| `panel` | open the Atlas control panel |
| `run [--foreground] [-r rules.yaml] [-s server] [--system-proxy] [--tun [--force] \| --no-tun] [--no-update] [-v\|-vv]` | start in the background, or stay attached with `--foreground` |
| `config [-r rules.yaml] [-q] [--tun]` | validate and print the generated Xray config |
| `geo update` | download fresh `geoip.dat` / `geosite.dat` |
| `init [--force]` | (re)create default `config.yaml` and `routing.yaml` |

`<server>` accepts the index from `list`, an exact name, `group/name`, or
any unique substring. Use `-g <subscription>` (or `-g manual`) to scope
`list`, `ping`, and `use` to one group.

### Ping & fastest server

`ping` connects directly to each server (bypassing the TUN in TUN mode, so
it still works when the active server is down):

- By default it runs a single latency probe per server (`-j 16`).
- `--speed` also downloads `ping.download_url` (256 KB from Cloudflare by
  default) and catches connections that stall after ~16 KB. Results are
  sorted fastest first.
- `--exit` looks up the real exit country via `ipinfo.io` (useful when
  server names don't match where traffic exits).
- `-q` suppresses live progress and prints only the final table.

Concurrency is controlled in `config.yaml` by `ping.per_endpoint` (default
`2` per server IP) and `ping.download_parallel` (default `4` downloads).
`ping.url` expects HTTP 204 (or 2xx for a custom URL); neither latency nor
download URLs follow redirects.

`use --fastest` picks the fastest server measured in ~10 seconds (reusing
recent results from the last 5 minutes). Pass `--exhaustive` to wait for
every candidate, or `-g group` to limit testing and failover to one
subscription.

### Auto-switching (experimental)

Auto-switching is experimental. Enable **Experimental** in **Settings** to
toggle **Auto-switch**, or run `use --fastest`. After `use --fastest`, the running service watches active connections for
stalled TLS/QUIC handshakes, mid-record freezes, resets, or immediate
hang-ups. When trouble appears, it probes the server with
`ping.download_url` (falling back to `ping.url` if refused or empty). After
`auto_switch.failures` consecutive failures (default `2`), it switches to
the fastest working server and marks it `auto` in `status` and the tray.

Transports that can't be passively watched (XHTTP/H3, mKCP, WireGuard) are
checked every `auto_switch.interval` (default `1m`); Hysteria also gets a
periodic check every 5 intervals. Manually picking a server turns
auto-switching off. Configure or disable it in `config.yaml`:

```yaml
auto_switch:
  enabled: true
  interval: 1m     # 0 disables
  stall: 10s
  failures: 2
  timeout: 15s
```

## Routing rules

Rules live in `~/.config/proxy-router/routing.yaml` (override with
`run --rules`). The first matching rule wins:

```yaml
default: proxy                  # proxy | direct | block
domain_strategy: IPIfNonMatch   # AsIs | IPIfNonMatch | IPOnDemand

rules:
  - name: ads
    outbound: block
    domain: geosite:category-ads-all

  - name: local and regional direct
    outbound: direct
    domain: [geosite:category-ru, domain:ru, domain:xn--p1ai]
    ip: [geoip:ru, geoip:private]

  - name: openai via a specific server
    outbound: server:USA        # index, name or group/name
    domain: [domain:openai.com, domain:chatgpt.com]

  - name: torrents direct
    outbound: direct
    protocol: bittorrent

  - name: telegram always proxied
    outbound: proxy
    process: [Telegram]
```

Conditions: `domain`, `ip`, `port`, `network`, `protocol`, `source`,
`process`, `inbound` (each takes a string, comma-separated string, or
list). `domain` and `ip` in one rule are OR'd; other conditions are AND'd.
Domain syntax follows Xray: `domain:`, `full:`, `keyword:`, `regexp:`,
`geosite:`, or plain substring. An optional `dns:` block in Xray format is
passed through unchanged.

Validate rules anytime with `proxy-router config -q`. `geoip.dat` and
`geosite.dat` download automatically on first use (configurable in
`config.yaml`, e.g. to point at
[runetfreedom](https://github.com/runetfreedom/russia-v2ray-rules-dat)).

## Pools (Auto)

**Provider pools** (entries like "Авто" / "Турбо" from Happ-style
subscriptions) load-balance across multiple servers and show up as
`pool of N` in `list`. Unlike raw provider configs, proxy-router never
falls back to `direct` when members fail — it falls back to the first
member server instead, and rechecks failing pools automatically.

**Custom pools** can be defined in `routing.yaml`:

```yaml
pools:
  youtube:
    servers: "*"                # or [Sweden, "My VPN/🇩🇪 Germany", 12]
    strategy: leastPing         # leastPing, leastLoad, random, roundRobin
pool_probe:                     # shared across all pools (Xray limit)
  url: https://www.youtube.com/
  interval: 30s

rules:
  - outbound: pool:youtube
    domain: [geosite:youtube]
```

## TUN mode

On Linux and macOS, `proxy-router start --tun` captures all system traffic
via a `utun` interface using split routes (`0.0.0.0/1` + `128.0.0.0/1`), so
more specific routes (LAN, Tailscale) keep working. On Windows, use **All
traffic** in Atlas ([windows/atlas/README.md](windows/atlas/README.md)).

```yaml
tun:
  enabled: false
  mtu: 1500
  ipv6: false        # true: proxy IPv6 too; false: reject so apps fall back to IPv4
  kill_switch: true  # block traffic outside the TUN
```

`run --tun` refuses to start if another VPN owns the default route
(disconnect it first, or pass `--force`). proxy-router's own connections
are bound to the physical interface so they never loop back into the TUN.

### When the proxy is unavailable

Before enabling TUN, proxy-router tries `ping.url` through the default
proxy, server or pool. If the check fails, TUN stays off. A `direct` or
`block` default skips the check. A routing rule that sends the test site
direct cannot make a broken proxy pass.

Run `proxy-router ping` to test servers, select one with
`proxy-router use <server>`, then retry `proxy-router start --tun` or use
the power button in Atlas. If only the test site is down, change
`ping.url` in `config.yaml` to a reliable URL. A service blocked at boot
waits for an explicit retry. Check `proxy-router status` for the reason.

While TUN is on, proxy-router checks the same URL every 15 seconds and
retries a failure after 3 seconds. Two consecutive failures trigger one
desktop notification from the running tray. TUN and its configured kill
switch stay on. The warning clears when a check succeeds.

### DNS

On Linux, macOS and Windows, proxy-router intercepts port 53 on the TUN,
SOCKS5 and HTTP CONNECT listeners before applying routing rules. Xray
answers address queries with its cached DNS-over-HTTPS resolver. This also
works in proxy-only mode for clients that send DNS through a listener.
Applications that bypass the listeners need TUN mode for system-wide coverage.

In TUN mode, the virtual resolver is `198.18.0.53`.

- **Linux (systemd-resolved):** configures the TUN as the default DNS route
  (`~.` / `default-route`) and reverts on exit.
- **Linux (static `/etc/resolv.conf`):** the kill switch redirects local
  DNS queries into the TUN.
- **macOS:** registers a catch-all resolver for public names; leaves
  Tailscale MagicDNS's global resolver in place when active.
- **Windows:** sets DNS on the Wintun adapter and uses Windows Filtering
  Platform rules to restrict DNS outside the tunnel.

### Kill switch

`tun.kill_switch` (default `true`) installs an nftables table
(`inet proxy_router` on Linux) or pf anchor (`com.apple/proxy-router` on
macOS) allowing only loopback, the TUN, proxy-router's own traffic (and
`ping` sockets), `system_route` ranges, LAN, link-local, multicast,
broadcast, DHCP, and IPv6 ND. Other DNS (ports 53/853) is rejected unless
the resolver is in `system_route`.

The kill switch **stays on when the service exits** (e.g. during restarts
or crashes) so traffic doesn't leak. If the network gets stuck:

```sh
sudo proxy-router stop     # stops the service and removes the kill switch
```

To remove it manually: `sudo nft delete table inet proxy_router` (Linux)
or `sudo pfctl -a com.apple/proxy-router -F all` (macOS). A foreground
`run --tun --foreground` removes it on exit.

On Linux, TUN mode requires `CAP_NET_ADMIN` and `/dev/net/tun`, and system
network tools are invoked from system directories rather than `$PATH`.

## Configuration

Settings live in `~/.config/proxy-router/config.yaml`
(`%APPDATA%\proxy-router` on Windows; override with `--dir` or
`$PROXY_ROUTER_HOME`). Run `proxy-router init` to generate a commented
default file.

### Local DNS resolution

`resolve_locally: true` (default) resolves destination hostnames over DoH
through the tunnel and sends IP addresses to servers, avoiding broken
server-side resolvers. Turning this off still leaves port 53 interception
and proxy server lookups enabled.

Proxy server names use DoH directly via Cloudflare (`1.1.1.1`) or Google
(`8.8.8.8`) so connecting does not depend on a working proxy. Failed
lookups no longer fall back to the OS resolver, even in older configs
with `system_dns_fallback: true`. Private `system_route` names such as
`*.ts.net` still use the system resolver. A custom `dns:` section in
`routing.yaml` replaces Xray's defaults, so use encrypted upstreams there.

### Tailscale & other VPNs

- **`system_route`** — destinations that always bypass the proxy, interface
  binding, and TUN (default: `100.64.0.0/10`, `fd7a:115c:a1e0::/48`,
  `domain:ts.net`). Add private ranges for other VPNs here.
- **`bind_interface: auto`** (default) — detects when another VPN owns the
  default route and binds proxy-router's connections to the physical
  interface instead. Set to `none` or an interface name to override.
- **Port conflicts** — if another client (e.g. Happ) already binds
  `127.0.0.1:10808/10809`, change `listen:` in `config.yaml`.

### Happ's advanced settings

```yaml
fragment:                  # Xray TCP finalmask (TCP transports only)
  enabled: true
  packets: tlshello        # or a segment range like 1-3
  length: 50-100
  delay: 10-20             # ms
  max_split: 3-6

noises:                    # Xray UDP finalmask (Hysteria2, WireGuard, mKCP)
  enabled: true
  items:
    - type: array          # array, str, hex, base64
      packet: ""
      delay: 10-20
      rand: 1-8192
      rand_range: 0-255

mux:                       # skipped on XTLS Vision and XHTTP
  enabled: false
  concurrency: 8

preferred_ip: ipv4         # auto, ipv4, ipv6, ipv4v6, ipv6v4

tun:
  enabled: false
  mtu: 1500
```

### Files

| Path | Purpose |
| --- | --- |
| `config.yaml` | listen addresses, interface binding, log level, update intervals, ping, auto-switch, TUN |
| `routing.yaml` | custom routing rules and pools |
| `app-routes.json` | per-app, service, domain, and IP TUN assignments |
| `state.json` | subscriptions, cached servers, and selected server (mode `0600`) |
| `assets/` | `geoip.dat` and `geosite.dat` |
| `proxy-router.log` | background service log (rotated at 10 MB) |
| `tray.log` / `panel.log` | tray and panel logs |
| `status.json` | live status read by `proxy-router status` |

## Protocols

| Link | Notes |
| --- | --- |
| `vless://` | raw/TCP, WebSocket, gRPC, HTTPUpgrade, XHTTP, mKCP; TLS, REALITY, XTLS Vision, VLESS Encryption |
| `vmess://` | v2rayN base64 JSON format, all transports above |
| `trojan://` | all transports, TLS / REALITY |
| `ss://` | SIP002 and legacy base64, AEAD and Shadowsocks 2022 |
| `hysteria2://`, `hy2://` | salamander obfs, port hopping (`mport`) |
| `socks://`, `socks5://` | with or without auth (v2rayN base64 style too) |
| `http://`, `https://` | HTTP proxy, optionally over TLS |
| `wireguard://`, `wg://` | reserved bytes, multiple addresses, PSK |

Subscriptions may be base64 or plain link lists, or **Xray JSON configs**
(what Remnawave/Marzban serve to Happ), preserving full outbounds and
chained helpers (`dialerProxy`).

## Shell completions

```sh
# Fish
mkdir -p ~/.config/fish/completions
proxy-router completion fish > ~/.config/fish/completions/proxy-router.fish

# Bash (requires bash-completion)
source <(proxy-router completion bash)

# Zsh (after autoload -Uz compinit; compinit)
source <(proxy-router completion zsh)

# PowerShell
proxy-router completion powershell | Out-String | Invoke-Expression
```

## Notes

- **HWID-gated panels:** subscriptions are fetched as `Happ/3.24.1` by
  default (`user_agent` or `sub add --user-agent`). If a panel requires a
  device ID, proxy-router retries automatically with a per-install ID and
  saves it (`--hwid` sends it on the first request).
- **Certificate verification:** `allowInsecure` was removed in Xray; links
  using it are imported with verification enabled (use `pcs=` or `vcn=`).
- **Subscription sanitization:** untrusted fields (local files, socket
  marks/interfaces, kernel WireGuard, server-only options) are dropped on
  import; `list -v` shows warnings.
- **Encrypted links:** `happ://crypt…` links can't be imported — use the
  plain subscription URL.
- **macOS system proxy:** `--system-proxy` is macOS-only and restores
  settings on exit.
- **Other VPNs:** quitting Happ's window doesn't stop its VPN (`scutil --nc list`
  checks connected VPNs on macOS).
