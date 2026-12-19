<img src="assets/icon.svg" width="64" height="64" alt="">

# proxy-router

A command-line proxy client in the spirit of Happ. It fetches subscriptions,
can [send different apps through different servers](#app-routing) over one
TUN interface, and supports custom YAML routing rules. Xray-core is
embedded, so it's a single binary with nothing else to install.

## Protocols

Everything Happ handles:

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

Subscriptions can be base64 or plain link lists, or **Xray JSON configs**
(what Remnawave/Marzban serve to Happ). JSON configs keep the whole outbound,
including chained helper outbounds like fragment (`dialerProxy`). So any
protocol Xray supports works, not just the links above.

## Install

[Linux releases and nightlies](#install-a-release) include the Atlas tray
panel in the executable. To build it from source, install Go, a recent
stable Rust toolchain, and the development packages for your distribution.

Debian / Ubuntu:

```sh
sudo apt install build-essential pkg-config libgl1-mesa-dev libwayland-dev \
  libx11-dev libxcursor-dev libxi-dev libxrandr-dev libxinerama-dev \
  libxxf86vm-dev libxkbcommon-dev libxkbcommon-x11-dev libxcb1-dev \
  libfontconfig1-dev libfreetype6-dev
```

Arch / SteamOS:

```sh
sudo pacman -S --needed base-devel pkgconf mesa wayland libx11 \
  libxcursor libxi libxrandr libxinerama libxxf86vm libxkbcommon \
  libxkbcommon-x11 libxcb fontconfig freetype2
```

From the repository root, build the same single executable used for
[Linux Atlas](linux/atlas/README.md) releases.

```sh
./build-linux.sh -o proxy-router .
```

The [WinUI 3 Atlas panel](windows/atlas/README.md) uses the Windows CLI
for routing and rule validation. Use its standalone demo for sample data.

For the native Atlas panel on macOS 13 or later, build from the repository
with Xcode command line tools installed. The release build uses the same
script to link SwiftUI into the executable.

```sh
./build-macos.sh -o proxy-router .
```

A Go-only build on Linux looks for `proxy-router-atlas` on `PATH` and
falls back to the legacy panel if unavailable. On Mac it uses the legacy
panel.

```sh
go install github.com/knocking4thcylinder/proxy-router@latest
# or
go build -o proxy-router .
```

For a build without the control panel (and, on macOS, without the menu bar
icon), disable cgo:

```sh
CGO_ENABLED=0 go install github.com/knocking4thcylinder/proxy-router@latest
```

### Build in Docker or Podman

`Dockerfile` builds the Linux binary, panel included, and exports only the
binary. Its Debian build stage includes Rust and Go. The final stage is
`scratch`, so no distro is included in the output.

With Podman, writing straight to a directory on `PATH`:

```sh
podman build --output type=local,dest="$HOME/.local/bin" .
proxy-router --version
```

With Docker:

```sh
docker buildx build --platform linux/amd64 \
  --output=type=local,dest="$HOME/.local/bin" .
proxy-router --version
```

`--platform` defaults to the host architecture, so omit it when building for
the machine you're on. The build image supplies the headers; the machine
that runs the binary still needs a graphics driver, the Wayland/X11
runtime libraries, libxcb, libxkbcommon and libxkbcommon-x11.

The default builder is Debian slim because its older glibc keeps the binary
portable. On Arch or SteamOS, `Containerfile.arch` builds with Arch packages
instead:

```sh
podman build -f Containerfile.arch \
  --output type=local,dest="$HOME/.local/bin" .
```

That binary is linked against the Arch image's glibc, so use the default
`Dockerfile` if it also has to run on an older distribution.

### Install a release

Linux (amd64 / arm64) and macOS arm64:

```sh
curl -fsSL https://github.com/knocking4thcylinder/proxy-router/releases/latest/download/install.sh | sh
```

Pin a version with `sh -s -- v0.1.0`, install the latest nightly with
`sh -s -- nightly`, or set `BINDIR` to install elsewhere. The installer
verifies `SHA256SUMS` and puts the binary in `~/.local/bin`.

For Windows, download the matching `.zip` from the
[release](https://github.com/knocking4thcylinder/proxy-router/releases/latest)
and extract it. Builds that include Atlas support `proxy-router.exe panel`
and `proxy-router.exe tray`. See the [Windows runtime and Wintun
requirements](windows/atlas/README.md).

Pushing a `v*` tag builds all five targets and publishes the archives,
`install.sh`, and `SHA256SUMS`. Pushes to `master` (and a daily run) publish
a prerelease nightly with the same assets; see [Nightly builds](#nightly-builds).

## Quick start

```sh
proxy-router sub add 'https://panel.example.com/api/sub/TOKEN'
proxy-router list                # servers, * = selected
proxy-router ping                # real latency and download speed through every server
proxy-router use --fastest       # or: use 3 / use "Germany" / use "My VPN/🇩🇪 Germany"
proxy-router start               # background service: SOCKS5 on :10808, HTTP on :10809
proxy-router start --tun         # or capture all traffic (asks for sudo)
proxy-router status
```

Then point apps at `socks5://127.0.0.1:10808` or `http://127.0.0.1:10809`,
e.g. `export https_proxy=http://127.0.0.1:10809` (not needed with `--tun`).

## Shell completions

Generate completions from the installed binary. They include command flags
(also after a bare `proxy-router run `), cached server names and indices,
subscription names, groups, and file/directory paths where appropriate.
Completions respect `--dir` and `$PROXY_ROUTER_HOME` and read cached state
without fetching subscriptions or creating config files.

**Fish:**

```fish
mkdir -p ~/.config/fish/completions
proxy-router completion fish > ~/.config/fish/completions/proxy-router.fish
source ~/.config/fish/completions/proxy-router.fish
```

**Bash:** add `source <(proxy-router completion bash)` to `~/.bashrc`
(requires bash-completion).

**Zsh:** after `autoload -Uz compinit; compinit` in `~/.zshrc`, add
`source <(proxy-router completion zsh)`.

**PowerShell:** add `proxy-router completion powershell | Out-String | Invoke-Expression`
to your PowerShell profile.

Rebuild or reinstall the binary after updating proxy-router. If replacing
older completions, regenerate the script and reload it or open a new shell.

## Background service

`proxy-router start` installs proxy-router as a service and starts it; it
then starts by itself, and is restarted if it crashes. The `proxy-router`
command you type only controls it.

| Mode | Runs as | Starts | macOS | Linux |
| --- | --- | --- | --- | --- |
| proxy (default) | you | at login | LaunchAgent | systemd user unit |
| TUN (`--tun`) | root | at boot | LaunchDaemon | systemd system unit |

- **Mode:** `--tun` / `--no-tun`, else the mode of the installed service,
  else `tun.enabled` in `config.yaml`. TUN mode needs root, so `start` (and
  `stop`, `restart`) ask for sudo for the system service's part; the user
  service is always handled as you. Switching modes replaces the old
  service. See [packaging/README.md](packaging/README.md) for what runs as
  root.
- **Changes apply live:** `use`, `sub update`, and edits to `config.yaml` or
  the rules file. The service watches its files the same way `run` does.
- **After rebuilding proxy-router**, run `proxy-router restart`. The service
  runs its own copy of the binary (in `~/Library/Application Support/proxy-router/`,
  `/private/var/db/proxy-router/`, `~/.local/share/proxy-router/`
  or `/var/lib/proxy-router/`), so a rebuild doesn't affect it until then.
  `status` notes when the copy is out of date. `start` doesn't update an
  installed TUN service's copy; only `restart` does.
- **At boot or login, TUN mode waits** for a network connection, and for
  another VPN to disconnect, instead of failing. `status` shows what it's
  waiting for.
- **Logs** go to `~/.config/proxy-router/proxy-router.log`
  (`proxy-router logs -f`; `start -v` / `-vv` for more detail). The log is
  cleared when it reaches 10 MB.

`run` starts the background service and returns to your shell, just like
`start`. This also enables startup at login (at boot in TUN mode). Use
`proxy-router stop` to stop it and `proxy-router logs -f` to follow output.
For an attached debugging session, use `proxy-router run --foreground`
(or `sudo proxy-router run --tun --foreground`) and stop it with Ctrl-C.
Foreground mode refuses to start while the service is running.

## Updates

`proxy-router update` checks GitHub, downloads the release for your
platform, verifies its SHA-256 against the published `SHA256SUMS`, and
replaces the binary atomically. It also updates installed service copies
and restarts running services with their existing launch options. Stopped
services stay stopped. Updating the TUN service copy asks for your password.

```sh
proxy-router update --check   # only report the current and latest version
proxy-router update           # latest build on this binary's channel
proxy-router update nightly   # switch to nightly builds
proxy-router update stable    # switch back to releases
proxy-router update v0.2.0    # pin a version
proxy-router update --force   # reinstall, or downgrade
```

On release builds with automatic updates enabled, opening **Settings**
checks the installed build’s channel for a newer release. The panel caches
the result for 15 minutes while it stays running. Select **Check** to refresh
the result manually, even when automatic updates are disabled. The check
only reads release information.

Choose **Install** when a newer release is available. The tray
menu’s **Check for Updates** action checks and installs in one step.
The installer asks for administrator approval if the TUN service needs updating and
relaunches the tray after installation. Running services restart, which
can briefly interrupt traffic. Stopped services stay stopped.

The terminal shows download progress and how long it has been waiting
when the transfer stalls. The TUN helper independently verifies a private
copy of the same archive. An older helper may download its own copy on
the first upgrade.

### Nightly builds

Every push to `master` (so every merged PR) rebuilds the rolling
[nightly prerelease](https://github.com/knocking4thcylinder/proxy-router/releases/tag/nightly),
and a scheduled run does the same once a day. Its version looks like
`v0.1.3-nightly.20261118.42.abc1234`; the date and run number keep it
increasing, the tag stays `nightly`, and the version is carried in the
release name. Being a prerelease, it never becomes the "latest" release.

Manual runs of [Nightly](.github/workflows/master-nightly.yml) on other
branches or tags produce downloadable workflow artifacts. Only a run on
`master` whose commit still matches the branch tip can update the shared
prerelease.

Linux amd64 and arm64 nightlies embed Atlas. The installer and updater
replace a single executable, keeping the panel and tray on the same build.

Install a nightly once and automatic updates keep following the nightly
channel, because the build remembers where it came from:

```sh
curl -fsSL https://github.com/knocking4thcylinder/proxy-router/releases/download/nightly/install.sh | sh -s -- nightly
# or, in a checkout:
./install.sh nightly
```

`proxy-router update nightly` switches an existing install, and
`proxy-router update stable` switches back. Without an argument, `update`
follows the channel the binary was built for.

### Automatic updates

Updates also happen by themselves. `auto_update` in `config.yaml` is on by
default, every 24 hours:

- the background service installs a newer release into its own copy and
  restarts (no password; it already runs as root in TUN mode);
- the tray replaces its executable and relaunches automatically. On macOS,
  the updated tray starts in a fresh process to recreate the menu bar item.

Neither touches a local build (`dev-<commit>`). `channel: auto` (the
default) follows the binary: stable installs get releases, nightly installs
get nightlies. Use `stable` or `nightly` to override that. Turn updates off
with `enabled: false` or `interval: 0`:

```yaml
auto_update:
  enabled: true
  interval: 24h
  channel: auto   # auto, stable, or nightly
```

On Windows, use **Settings → Check for updates** or `proxy-router update`.
Quit and reopen the tray to use the updated panel.

## Tray icon

```sh
proxy-router tray
```

puts an icon in the system tray (the menu bar on macOS) and gives you the
terminal back; the icon stays after you close the terminal. Its output
goes to `~/.config/proxy-router/tray.log` (`--foreground` keeps it attached
instead, for debugging).

The Relay icon has a slash when disconnected, a dashed ring when starting
or waiting for the network, and a badge when the configuration or service
status cannot be read. Hover over it to see the status and server.

### Control panel

#### Atlas on Windows

Run `proxy-router.exe panel` to open the WinUI 3 panel, or
`proxy-router.exe tray` to start it hidden. The tray owns its routing
worker. Quitting the tray stops that worker. See the [Windows guide](windows/atlas/README.md)
for runtime requirements, traffic modes and limitations.

#### Atlas on Linux and macOS

Click the tray or menu bar icon to open Atlas. The large logo starts or stops
the service. Click **Default server** to change where unmatched traffic
goes. Search by name, country or subscription, star a server to save it,
or use the waveform button to measure latency. **Fastest available**
selects across all subscriptions and enables automatic failover.

The dotted map uses recognized city names and flags in server labels.
It is an illustration. It does not measure the exit location.
Hover over a pinned route to preview its destination.

Choose **Settings → Traffic mode → All traffic** to enable per-app
routing. Click **Add rule** to choose a service, app, command or IP.
Choose **Destination**, select **Direct** or a server, then save. Click an
existing rule to edit its name, group, match or destination. **Match**
opens the same picker used to create rules. **Domains** lists the hosts
in a service preset. Back out of the editor to discard changes. Confirming
**Delete rule** returns its traffic to the normal routing policy.

Type a group name or choose one with the folder button. Leave it empty
to move the rule out of a group. Click a group heading to collapse it.
Its **…** menu lets you rename the group, ungroup its rules, or apply a
destination to every member after reviewing the list. This is a one-time
change. Adding another rule to a group keeps its own destination.

Atlas stores optional names and groups in `panel-rules.json` in the
configuration directory. Organizing rules leaves routing priority and
the service configuration unchanged. Back up this file alongside
`app-routes.json` to preserve the layout.

#### Legacy panel on Linux and macOS

Open the panel from the tray. The round button connects or disconnects.
Use **Proxy** or **All traffic** to change mode. The settings button opens
auto-switch controls, proxy addresses, login autostart, configuration files
and the log.

Click the server card to open **Servers**. Expand a country to choose an
individual server. **No country** stays at the top for entries without a
leading country flag. Click **Countries** to switch to a flat list, or type
to search names, countries and subscriptions. Press Enter to select a
unique match. The subscription tabs narrow the results.

Star a server to keep it in **Saved**. **Recent** shows the last 20 distinct
servers chosen in the panel. The panel saves these lists by subscription
and server name in `panel-servers.json` in the configuration directory.
Click the selected server in the footer to jump to it.

Choosing a specific entry (including one named “Авто”) turns off
proxy-router's auto-switching. **Fastest** chooses among the filtered results
and enables auto-switching. A subscription tab also limits later failover
to that subscription. Search terms, saved lists and recent history only
affect the initial pick. Expanding a country only reveals its servers.

### App routing

To use Gemini and YouTube through different servers at the same time,
choose **All traffic** and use **Add rule** in Atlas or **App routing** in the legacy panel.
Pick a server for **Gemini**, then pick another for **YouTube**. Connect
once. Both services can run in the same browser. Other connections use
your existing rules and default. You can change the default server or
use auto-switch without changing either assignment.

The legacy panel lists assigned routes first. To delete a rule there, click the trash
icon on its row and confirm **Delete**. Other assignments stay in place.
A suggested service may still appear under **Using default**.
Select a row to choose an exact
subscription server, **Direct** (connect without a proxy), or **Follow
default** (remove the assignment). Direct connections use your own
network address. Follow default still respects your manual rules. If a
pinned server disappears or its name becomes ambiguous, matching
connections are blocked until the assignment can be resolved again.

Choose **Add rule** (legacy **+ Add**) and select a tab. Atlas lets you
review the rule before saving. The legacy panel saves when you choose
Direct or a server.

- **Apps** searches installed desktop applications. Pick a result by name
  or use **Enter a process name or path** for a command-line tool. macOS
  matches the selected application bundle, including its helpers. Linux
  matches the executable name from the desktop launcher. Apps behind
  shared launchers can require manual entry. Linux service permissions
  can also prevent reading socket ownership in `/proc`.
- **CLI** searches native executables on your PATH, in common install
  directories and in T3's managed tool directories. For Antigravity,
  search for `antigravity-cli` and choose the T3 or standalone copy you
  actually run. **Antigravity CLI · T3** matches every executable in T3’s
  dedicated Antigravity versions folder, including future versions. It
  leaves the standalone CLI and desktop app separate. Other commands
  match the resolved executable path. For scripts and launchers,
  the process that opens the socket may be a shared interpreter or a
  helper. Selecting that process can affect other commands too.
- **Services** searches the local catalog by name or domain. Select
  **Domains** on the route picker to inspect a service's domain list.
  For a custom route, type a hostname or paste an HTTP or HTTPS URL.
  Only the hostname is saved. Its subdomains are included.
- **IP** accepts an IPv4 or IPv6 destination or CIDR subnet, such as
  `203.0.113.8` or `2001:db8::/64`. A subnet can cover multiple services.
  Use the network address for a prefix, for example `203.0.113.0/24`.

The client keeps the TUN interface up while it reloads changes. Open
connections may be interrupted. The panel confirms when the service
has loaded the saved routes. Run `proxy-router config --tun -q` to validate
the TUN configuration and `proxy-router status` to check the number of
loaded and blocked assignments. For per-connection diagnostics, a
foreground run with `sudo proxy-router run --foreground --tun -vv` logs
matched rules and outbound tags. These logs can include browsing activity.

Explicit [routing rules](#routing-rules) take priority. Next come custom
domains (most specific first), service presets, IP addresses and subnets
(longest prefix first), then executable matches.
Only traffic captured by the TUN uses these assignments. Explicit HTTP
and SOCKS clients still use the YAML rules.

Presets match known domains, including `googlevideo.com` for YouTube
streams and `generativelanguage.googleapis.com` for the Gemini API.
While All traffic is running, proxy-router refreshes 44 service lists
from [V2Fly](https://github.com/v2fly/domain-list-community) every 24 hours.
The TUN service downloads one public archive in the background, regardless
of which services you use. It keeps a validated snapshot in
`service-domains.json` beside the system service binary and retries failed
downloads hourly. The picker and router use the last valid snapshot, with
bundled rules for startup and services without a dedicated source.
The router reloads when active rules change, which can interrupt connections.
Set `auto_update_domains: false` in `config.yaml` to stop downloads and
keep the current snapshot. The `--no-update` option also skips downloads.

The lists retain core endpoints and import suffixes and exact hosts
(marked with `=` in **Domains**). They skip upstream regular expressions,
keywords and category includes. Shared Google sign-in stays on the normal
route. Xray reads hostnames from HTTP, TLS and QUIC when visible. A hidden hostname, an
IP-only connection or an unavailable process identity can prevent a match.
Routing happens per connection, so requests sharing a connection also
share its server.

### Tray menu

- **Status**: connected or not, and in which mode. Anything that needs
  you gets a ⚠ line right under it (a config error, a failed action, or
  a service running an older build); clicking it opens what fixes it.
- **Connect / Disconnect**: `start` / `stop` the background service
- **Server: _name_**: shows the selected server, with **(auto)** while
  auto-switching is on. Inside: **⚡ Fastest Available** across
  everything, then, for 15+ servers in 2+ countries, a submenu per
  country (from the flag the server names start with; the rest are under
  **Other**), and **Subscriptions** with each subscription's servers,
  **⚡ Fastest Available in This Group** and **Update Subscription**.
  Smaller lists show the subscriptions directly. Flags are shown as
  round icons, servers without one get a globe.
- **Mode: _Proxy / All Traffic_**: switch modes; it restarts the service
  if it's running, or is used by the next Connect. TUN mode (All Traffic)
  asks for your password in the system's dialog
  (polkit on Linux, the standard macOS prompt). A sudoers rule
  (`/etc/sudoers.d/proxy-router`) lets the tray connect and disconnect
  without a password through `sudo`. It covers `start --tun` and
  `stop --system` for your user and config folder, using the service's
  root-owned copy. On Linux the rule is added after a successful TUN
  start or restart authorized by the tray's polkit dialog. Older installed builds
  that support `--uid` keep using polkit until you upgrade or restart the
  service with a newer build. On macOS the dialog adds the rule after a
  successful TUN action. Existing macOS installations move to the new
  service path the next time you connect or restart. Switching to proxy
  mode, updating the service and `restart` still ask for authorization.
  Switching the installed service to proxy mode or running `uninstall`
  removes the rule. If the rule is
  unavailable or `sudo` is missing, the tray uses the password dialog.
- **Copy Proxy Address**: the SOCKS5 / HTTP addresses (on Linux this uses
  `wl-copy`, `xclip`, `xsel` or KDE's clipboard)
- **More**: edit routing rules, show the log, open the config folder, and
  **Start Tray at Login**, which adds a login item (`~/.config/autostart`
  on Linux, a LaunchAgent on macOS) that runs this `proxy-router` binary,
  so keep it somewhere stable (e.g. `~/go/bin`)

Quitting the tray leaves the service running.

- **Linux:** works on KDE Plasma (including the Steam Deck's desktop mode),
  XFCE, Cinnamon and others with StatusNotifierItem support; GNOME needs
  the *AppIndicator and KStatusNotifierItem Support* extension. The tray
  icon needs no extra libraries. [Atlas](linux/atlas/README.md) is the
  default panel. If it cannot open a window, the tray uses the legacy
  panel and records the error in `panel.log`. A `CGO_ENABLED=0` build
  omits the panel.
- **macOS:** the menu bar icon and the control panel need cgo, so build on
  the Mac with Xcode's command line tools installed
  (`xcode-select --install`); a build without cgo still works, minus
  `tray` and the panel.

## Commands

| Command | |
| --- | --- |
| `sub add <url> [-n name] [--user-agent UA] [-H 'K: V'] [--hwid]` | add a subscription |
| `sub list [--show-url]` | servers, last update, traffic used / total, expiry; optionally show full URLs |
| `sub update [name...]` | re-fetch (all by default) |
| `sub remove <name>` | |
| `add <link>...` / `add -` | add servers from links (or stdin) |
| `remove <server>` | remove a manually added server |
| `list [-g group] [-v]` | list servers in subscription sections; `-v` includes warnings |
| `use <server> [-g group]` / `use --fastest [-g group] [--exhaustive]` | select a server by name or test candidates and enable [auto-switching](#auto-switching) |
| `ping [server...] [-g group] [-j n] [--exit] [-q] [--speed]` | live latency tests through each proxy; `--speed` also measures download speed; `--exit` checks exit countries; `-q` prints only the final results |
| `start [--tun \| --no-tun] [--force] [-v]` | start the background service and enable it at login (boot for TUN) |
| `stop` | stop the service; it won't start automatically until `start` |
| `restart` | restart it (picks up a rebuilt binary) |
| `status` | is it running, which mode, server, listen addresses |
| `logs [-f] [-n lines]` | the service's log |
| `uninstall` | remove the service (config and servers are kept) |
| `update [version] [--check] [--force]` | update to the latest release (or a version), verifying SHA-256 |
| `tray` | tray / menu bar icon to connect, switch mode and pick servers |
| `run [--foreground] [-r rules.yaml] [-s server] [--system-proxy] [--tun [--force]] [-v\|-vv]` | start in the background; `--foreground` stays attached |
| `config [-r rules.yaml] [-q] [--tun]` | validate, and print the generated Xray config |
| `geo update` | download fresh `geoip.dat` / `geosite.dat` |
| `init [--force]` | (re)create default `config.yaml` and `routing.yaml` |

Work with one subscription at a time using its name (Tab completion is supported):

```sh
proxy-router list -g "My VPN"
proxy-router ping -g "My VPN"
proxy-router use -g "My VPN" "Germany"
proxy-router use --fastest -g "My VPN"
proxy-router sub update "My VPN"
```

`--group` scopes server names and completion to that subscription, including
explicit servers passed to `ping`. Server numbers remain global, so a number
outside the requested group is rejected. Use `-g manual` for manually added
servers. An unknown group reports an error.

`<server>` can be the number from `list`, the exact name, `group/name`, or
any unique part of the name. After `group/`, only that group's servers
match, so another subscription can't take over the name.

`ping` prints each result as it finishes, with an animated progress counter
and elapsed time in a terminal. Latency requests and downloads share 16
slots by default. Use `-j` to change the total. `ping.download_parallel`
caps simultaneous downloads at four by default, within the overall limit,
while `ping.per_endpoint` bounds concurrent latency probes and concurrent
downloads per server IP separately (two of each by default; a download may
overlap in-flight latency probes, so total per-IP activity can exceed it).
When every IP with queued work is at its limit, latency probes
may borrow idle global slots, up to `min(parallel, 4x per_endpoint)`;
downloads never borrow. The download cap also applies to the panel, `use
--fastest`, and auto-switch scans. Raise it to shorten scans of
independent endpoints on a fast link, or lower it to reduce contention
when downloads share bandwidth. When an IP is busy, other IPs can use the
available slots.

The default latency probe expects HTTP 204. A custom `ping.url` must
return a 2xx response. A read error in the first 64 KiB fails the probe.
Use direct URLs for both latency and download tests, since neither follows
redirects.

With `ping --speed`, each reachable server joins the download queue as
soon as its latency test finishes. A pool joins once all its members have
been tested, using the member with the lowest successful latency. The
speed counter shows completed tests out of all entries that qualify so
far. Each test downloads `ping.download_url` (256 KB from
speed.cloudflare.com by default). Without `--speed` there is no
download: one request through each proxy, ranked by latency (`--exit`
adds a second request to ipinfo.io through each server, for the country
its traffic really leaves from).

With `--speed`, a server whose download stalls fails with `download
stalled after 16 KB (connection cut, likely blocked)`: censors often let
a connection to a server start and then cut it after ~16 KB, so a short
request (and an ordinary ping) says the server works while nothing loads
through it. The final table is then sorted by download speed, fastest
first; `*` marks the selected server. The speed is how fast that short
download arrived, connection setup included: it ranks servers by how
quickly pages load, and is lower than a long download through the same
server would reach. Live progress goes to stderr, so redirecting
stdout saves just the final table. Use `--quiet` (`-q`) to skip progress.
With `--exit`, countries appear as `Finland (FI)`; `unknown (lookup failed)`
means the latency test worked but the separate country lookup did not.
Pools have a separate `POOL` column showing how many members responded;
their latency, speed and exit come from the fastest responding member.

`use --fastest` picks the best measured download speed after about 10
seconds, or sooner if all tests finish. Results from the last 5 minutes are
reused without retesting, and the rest are probed previously-fastest first,
so repeated runs cover more of the list. If nothing is measurable, it gives
up after about 20 seconds. With downloads disabled, it uses latency. Among
comparable candidates it prefers a single server to a pool.

Use `proxy-router use --fastest --exhaustive` to wait for every candidate
instead of giving up. Both modes accept `-g` to limit testing to one group.
The panel's **Fastest** button uses results from the current scan
or a recent completed scan. The server list continues filling in after a
quick pick. To include every server, let the panel scan finish and then
click **Fastest**.

`ping` (and `use --fastest`) always connect to servers directly. In TUN
mode they go around the TUN, past the kill switch, instead of through the
server the TUN uses, so results don't depend on it, and still work when
it's down (see [Kill switch](#kill-switch)).

While the service (or `run`) is active it picks up changes by itself:
- editing the rules file or `config.yaml` applies within ~2 seconds
- `proxy-router use …` from another terminal switches the server
- subscriptions are re-fetched every `update_interval`

It only restarts when the generated config actually changed. `kill -HUP`
forces a reload.

### Auto-switching

After `use --fastest`, the running service watches its own connections to
the server it picked, and tests the server only when they show trouble:

- data stops in the middle of a TLS record for `auto_switch.stall` (10s):
  the censor's ~16 KB freeze leaves connections exactly like that, while a
  working server always finishes a record it started;
- the server doesn't answer a TLS handshake within `auto_switch.stall`;
- a connection is reset, or the server closes it mid-record;
- the server hangs up right after the handshake, before answering the
  request: how servers turn away a revoked, expired or blocked key;
- the server can't be reached.

Hysteria (QUIC) is encrypted further, but two things still show: a QUIC
handshake left unanswered for `auto_switch.stall`, and a server that sends
nothing back for that long while the client keeps sending (a working
server acknowledges every packet within milliseconds). During a download
the client only acknowledges, so a freeze there shows once it sends again
(the next request, or a new handshake after QUIC's 30s idle timeout); as a
fallback, Hysteria servers are also checked every 5 × `auto_switch.interval`
(5 minutes). Servers whose connections can't be watched (XHTTP over HTTP/3,
mKCP, WireGuard) are checked every `auto_switch.interval` (1 minute)
instead.

A request that's simply waiting for an answer (long polls, idle
connections) doesn't count, and nothing is downloaded while traffic flows
fine. On trouble, it downloads `ping.download_url` through the server.
If the download site refuses the request or returns no data, the service
checks `ping.url` through the same server. A successful probe keeps the
server in use. A stalled download or one that exceeds
`auto_switch.timeout` (15s) counts as a failure without a second probe.
After `auto_switch.failures` (2) consecutive failures, 10 seconds apart,
the service tests the other eligible servers and switches to the fastest
working one. With `use --fastest -g group`, it stays within that
subscription. If the server turns out fine, further trouble is ignored for
a minute, doubling up to 10 minutes while it keeps turning out fine. A
server that stopped working is left out for 15 minutes; if nothing else
works, it stays put and ignores trouble for 5 minutes. The log shows each
step (`auto-switch: ...`), and `status` and the tray mark the server
`auto`.

Picking a server any other way (`use 3`, the tray's server list) turns
auto-switching off. Pools aren't checked; they have their own health check.
`auto_switch.enabled: false` (or `interval: 0`) disables it. Without root, the switch is saved
to `state.json`, so `list` shows the new server; the TUN service can't
write there, so it keeps the switch in memory until it restarts or you
pick a server.

## Routing rules

Rules live in `~/.config/proxy-router/routing.yaml` (or pass any file with
`run --rules file.yaml`). The first matching rule wins:

```yaml
default: proxy                  # proxy | direct | block
domain_strategy: IPIfNonMatch   # AsIs | IPIfNonMatch | IPOnDemand

rules:
  - name: ads
    outbound: block
    domain: geosite:category-ads-all

  - name: russian sites direct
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
`process`, `inbound`. Each takes a single value, a comma-separated string or
a list. `domain` and `ip` in the same rule are alternatives (either one
matches). Every other condition must also match. Domain syntax is Xray's:
`domain:`, `full:`, `keyword:`, `regexp:`, `geosite:`, or a plain substring.

Typos are errors (`domian:` is rejected), and `proxy-router config -q`
checks the whole thing against Xray, including that geosite categories exist.
`geoip.dat`/`geosite.dat` download automatically the first time a rule needs
them. The source is set in `config.yaml`; the comments there point at the
[runetfreedom](https://github.com/runetfreedom/russia-v2ray-rules-dat) lists
(`geosite:ru-blocked` etc.).

An optional `dns:` section in Xray's format is passed through unchanged.

## Files

Everything is in `~/.config/proxy-router/` (override with `--dir` or
`$PROXY_ROUTER_HOME`, which is ignored under sudo). Root only uses it if
it's yours and nobody else can write to it or the directories above it:

- `config.yaml`: listen addresses, interface binding, log level, subscription and proxy-router update intervals, User-Agent, geo URLs, ping and download test URLs, auto-switching
- `routing.yaml`: routing rules
- `app-routes.json` stores the panel’s TUN service, domain, IP and executable assignments
- `state.json`: subscriptions, cached servers, selected server (managed by the CLI, mode 0600)
- `assets/`: geo files
- `proxy-router.log`: the background service's log
- `status.json`: what the running proxy-router is doing (for `status`)

## Pools (Auto)

A pool is a group of servers Xray balances between, skipping ones that stop
working.

**Provider pools.** Subscriptions are fetched with Happ's User-Agent, so
panels send the same full configs Happ gets. That includes entries like
"Авто"/"Турбо", which balance across several servers. They show up in
`list` as `pool of N`; select them like any server, and `ping` tests every
member (`170ms (5/5 alive)`). Providers often make these fall back to
`direct` (unproxied, from your real IP) whenever their servers look down,
including for the first minute after starting, before the first health
check. proxy-router falls back to the first member server instead and
never leaks.

When a connection through the selected provider pool fails to open, resets,
or stalls during a TLS handshake or record, proxy-router asks Xray to
recheck the pool, including members that failed at startup. It starts at
most one extra round every 10 seconds. New connections use the updated
results. Existing connections are not replayed.

Provider probe intervals longer than 30 seconds are capped at 30 seconds
unless you set `pool_probe.interval` yourself. Xray spreads probes over
time, so the interval is an average, not a failover deadline.

**Your own pools,** in the rules file:

```yaml
pools:
  youtube:
    servers: "*"              # or [Швеция, "ALL VPN/🇩🇪 Germany", 12]
    strategy: leastPing       # leastPing, leastLoad, random, roundRobin
pool_probe:                   # one health check for all pools (an Xray limit)
  url: https://www.youtube.com/   # only use servers where this loads
  interval: 30s

rules:
  - outbound: pool:youtube
    domain: [geosite:youtube]
```

## Resolving names locally

With `resolve_locally: true` (the default), proxy-router resolves the
names of the sites you visit itself, using DNS-over-HTTPS through the
tunnel, and sends servers IP addresses. Servers' own resolvers can return
broken answers. With one real subscription, YouTube failed through every
one of 108 servers when they resolved it, and worked through all of them
once it was resolved locally. A `dns:` section in the rules file replaces
the default DoH servers. In TUN mode apps already connect to IP addresses,
so this mostly matters for the SOCKS/HTTP proxy.

## Happ's advanced settings

Everything from Happ's settings screen lives in `config.yaml`:

```yaml
fragment:                  # Enable Fragmentation (type Xray)
  enabled: true
  packets: tlshello        # or a range of TCP segments like 1-3
  length: 50-100
  delay: 10-20             # ms
  max_split: 3-6

noises:                    # Enable Noises
  enabled: true
  items:
    - type: array          # array, str, hex, base64
      packet: ""
      delay: 10-20
      rand: 1-8192
      rand_range: 0-255

mux:                       # Enable Mux
  enabled: false
  concurrency: 8

preferred_ip: ipv4         # Preferred IP Type: auto, ipv4, ipv6, ipv4v6, ipv6v4

tun:                       # Xray TUN
  enabled: false
  mtu: 1500
```

They're applied the way Xray-based clients do it. Fragmentation becomes a
`finalmask` TCP mask on each server's outbound; noises become a `finalmask`
UDP mask. Fragmentation only goes on TCP transports, noises only on UDP
ones (Hysteria2, WireGuard, mKCP). Mux is skipped, with a note, where it
can't work: XTLS Vision servers, and XHTTP (which multiplexes by itself;
stacking mux on it breaks connections). `ping` uses the same settings, so it
measures what you'll actually get. Values are validated, because Xray
silently accepts things like a reversed range and then does nothing.

"On Demand" (iOS auto-connect) has no CLI equivalent. "Inbounds" is
`listen:`.

## TUN mode

The following service instructions apply to Linux and macOS. For Windows
use [All traffic in Atlas](windows/atlas/README.md).

```sh
proxy-router start --tun         # background service (asks for sudo)
sudo proxy-router run --tun --foreground  # or in the foreground
```

This captures all system traffic, so apps don't need proxy settings.
proxy-router creates a `utunN` interface and points `0.0.0.0/1` +
`128.0.0.0/1` at it. These beat the default route without replacing it, so
anything more specific keeps working as before: your LAN, and Tailscale's
peers and `100.64.0.0/10`. proxy-router's own connections are pinned to the
physical interface, so they can't loop back into the TUN. The routes are
removed on exit (and disappear with the interface anyway).

IPv6 is always taken over too (`::/1` + `8000::/1`). With `tun.ipv6: true`
it goes through the proxy; otherwise (the default) those routes reject it,
so apps fall back to IPv4 at once instead of leaking around the proxy.
Without IPv6 on the machine there's nothing to take over, and that's fine.

proxy-router only touches routes it owns. If another VPN already has the
split routes, TUN mode refuses to start instead of replacing them (on Linux
its routes are tagged `proto 112`).

```yaml
tun:
  ipv6: false        # true: proxy IPv6 too; false: block it
  kill_switch: true  # block traffic outside the TUN, see below
```

### DNS

System DNS is pointed into the TUN, where proxy-router answers it:

- **Linux with systemd-resolved** (`/etc/resolv.conf` →
  `127.0.0.53`): the TUN becomes resolved's DNS route for every name
  (`resolvectl dns/domain ~./default-route`), reverted on exit. Names with
  a more specific route keep theirs: Tailscale's tailnet, a LAN search
  domain like `lan`.
- **Linux without it** (a static `/etc/resolv.conf`): the kill switch
  redirects DNS bound for a local resolver into the TUN. With the kill
  switch off, proxy-router warns that those queries leak.
- **macOS:** proxy-router registers a catch-all resolver for public names in
  the dynamic store. More specific zones keep their own resolvers and search
  domains. It also sets the primary service's DNS unless Tailscale MagicDNS
  is active. When Tailscale owns the global resolver, proxy-router leaves that
  resolver in place instead of competing with it. Tailscale uses the physical
  service's DNS servers as upstreams and cannot reach the TUN resolver over
  Wi-Fi or Ethernet. On exit, proxy-router removes its resolver and restores
  any DNS settings it changed.

The resolver address is `198.18.0.53`, which only exists inside the TUN.

### Kill switch

`tun.kill_switch` (on by default) is a firewall policy that blocks traffic
leaving outside the TUN: an nftables table `inet proxy_router` on Linux, a
pf anchor `com.apple/proxy-router` on macOS. It lets through:

- loopback and the TUN itself;
- proxy-router's own connections (on Linux they carry socket mark
  `0x7072`; pf has no marks, so on macOS it's anything run by root),
  including the sockets the service hands `ping` so it can test servers
  around the TUN. It hands them out over `/run/proxy-router/outside.sock`
  (`/var/run/` on macOS), which only your user and root can use. Any
  program running as your user could ask for one too;
- `system_route` addresses (Tailscale, including MagicDNS's DNS);
- the LAN, link-local, multicast and broadcast, and DHCP and IPv6
  neighbour discovery;

and rejects DNS (port 53 and 853) to anything else, LAN resolvers
included. A LAN-only name (`printer.lan`) then only resolves if you add the
router's address to `system_route`.

It's on from the moment the TUN comes up, and **it stays on when the
service exits**: while it restarts after a crash or a config error, and
during `proxy-router restart`, nothing leaks; traffic just stops. A
foreground `run --tun --foreground` removes it when you stop it.

**If the network is stuck** (the service keeps failing, or you stopped it
with `systemctl`/`launchctl` directly):

```sh
sudo proxy-router stop     # stops the service and removes the kill switch
```

`stop`, `uninstall` and switching to proxy mode always remove it. It isn't
saved anywhere, so a reboot also clears it, but the service puts it back
once TUN mode is up. By hand: `sudo nft delete table inet proxy_router`
(Linux) or `sudo pfctl -a com.apple/proxy-router -F all` (macOS). Set
`tun.kill_switch: false` to turn it off. pf stays enabled once proxy-router
enabled it; with only macOS's own rules that changes nothing.

Not covered: traffic before the service first brings the TUN up after a
boot, and traffic forwarded for containers or VMs (only this machine's own
traffic is filtered).

On Linux, TUN mode needs `CAP_NET_ADMIN` (the TUN device, routes,
nftables, socket marks, binding to the interface), netlink and
`AF_INET`/`AF_INET6`/`AF_UNIX` sockets, `/dev/net/tun`, and D-Bus or
varlink access to systemd-resolved. Network tools (`ip`, `nft`,
`resolvectl`; `route`, `pfctl`, `scutil`, `netstat` on macOS) are run from
the system directories, never from `$PATH`.

On Linux, tailscaled's own encrypted traffic to its peers also follows these
routes, so it goes through the proxy. Tailnet addresses still work, but
peer-to-peer connections may fall back to relays.

How it works:

- **One TUN device.** The device and IP stack stay up across routing
  changes. They hand each connection to Xray with its original source
  address and port so executable rules can identify the socket owner.
  Reloading replaces the Xray instance and can interrupt open connections.
  If a reload fails, proxy-router tries to restore the previous configuration
  and exits if that also fails.
- **DNS is answered by proxy-router.** Queries apps send through the TUN
  (to `198.18.0.53`, see above, or any other resolver) are answered from
  Xray's cached resolver: DNS-over-HTTPS through the tunnel. Tailscale
  names (`*.ts.net`) go to the system resolver.
- **Server names never depend on the tunnel.** Server hostnames are
  resolved before the TUN starts and written into the config as IPs. If that
  fails, Xray resolves them with DoH sent *outside* the tunnel, pinned to
  the physical interface. The same goes for the pool health-check host.
  Resolving them through the tunnel would deadlock, which showed up as
  "can't connect to anything".
- **proxy-router's own connections bypass the TUN** by binding to the
  physical interface (`en0`, `eth0`...). On macOS that binding only works
  through a default route scoped to the interface, which macOS doesn't
  create for the primary interface, so `run --tun` adds one (and removes it
  on exit). Without it every connection to the servers fails with "network
  is unreachable".
- **One VPN at a time.** `run --tun` refuses to start while another VPN
  (Happ, Hiddify, a WireGuard tunnel...) owns the default route, because
  two VPNs capturing all traffic break each other's routing and DNS.
  Disconnect it first (closing its window isn't enough; `scutil --nc list`
  shows what's connected on macOS) or pass `--force`.

Files written while running under sudo stay owned by you.
`proxy-router config --tun` shows the TUN config without needing root.

## Tailscale

`system_route` (in `config.yaml`) lists destinations that always use the
system's own routing: never proxied, never pinned to an interface, never
captured by the TUN. (In TUN mode, traffic for these that still arrives
through the TUN is rejected: it means the OS has no other route for it,
and handing it back would loop.) By default that's Tailscale's
`100.64.0.0/10`,
`fd7a:115c:a1e0::/48` and `*.ts.net`, so tailnet hosts stay reachable
through proxy-router's SOCKS/HTTP proxy and in TUN mode. Add other VPNs'
private ranges there too.

## Running next to another VPN (e.g. Happ)

If Happ (or any VPN) is on in VPN/TUN mode, its tunnel owns the default
route. Without help, proxy-router's connections would go through it, and
latency doubles or connections time out. With `bind_interface: auto` (the
default), proxy-router notices this and connects through the physical
interface (e.g. `en0`) instead, both to servers and for `direct` traffic.
While `run` is active it re-checks every few seconds, so turning the other
VPN on or off, or switching networks, is picked up automatically. Set
`bind_interface: none` to always follow system routing, or name an
interface.

Happ also listens on 127.0.0.1:10808/10809. If it's running, give
proxy-router other ports under `listen:` in `config.yaml`. `run` tells you
when a port is taken and by which process.

## Notes

- Xray removed `allowInsecure`. Links that set it are imported with
  certificate verification on, and you get a warning. Use `pcs=`
  (pinned cert SHA-256) or `vcn=` links instead.
- Servers from subscriptions are rebuilt from known-safe Xray options
  only. Local certificate files, socket marks and interfaces, kernel
  WireGuard, VLESS reverse and server-only options are dropped (`list -v`
  shows what), and a provider can't make the selected server a direct or
  blocking outbound. Provider health checks must use https and can't make
  direct requests.
- Subscriptions are fetched as Happ (`Happ/3.24.1`) by default. Change it
  with `user_agent` in `config.yaml` or `sub add --user-agent`. If a panel
  requires a device ID (HWID, e.g. Remnawave's device limit), `sub add` and
  `sub update` retry with a random per-install ID and remember to send it
  from then on. `--hwid` sends it on the first request too.
- Encrypted `happ://crypt…` links can't be imported. Use the plain
  subscription URL.
- `--system-proxy` is macOS only for now. It restores the previous settings
  on exit.
- `ping` keeps at most `ping.per_endpoint` (default 2) concurrent latency
  probes, and separately at most that many concurrent downloads, per IP at
  once; a download may overlap in-flight latency probes, so total per-IP
  activity can exceed that. When every IP with queued work is at its limit,
  latency probes may
  borrow idle global slots, up to `min(parallel, 4x per_endpoint)`;
  downloads never borrow. Subscriptions often put dozens of "servers"
  behind one entry point, and testing them all at once makes that entry
  drop connections.
- Server names don't always say where traffic exits. `ping --exit` shows
  the real country. Some providers fall back to a Russian exit when their
  foreign link is down, and then sites blocked in Russia fail.
- Quitting Happ's window doesn't stop its VPN. Disconnect it in Happ, or
  check with `scutil --nc list`.
