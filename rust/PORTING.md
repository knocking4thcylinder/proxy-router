# Porting notes

## What was ported

The Go program is 23,435 lines across 11 packages. It embeds Xray-core as a
Go library, which is the defining constraint for a Rust port: Rust cannot
link Go code, and Xray is not available as a C library. There is no
practical way to preserve the full protocol matrix (VLESS/REALITY, XTLS,
VMess, Shadowsocks 2022, Hysteria2, WireGuard, XHTTP, Xray JSON configs)
by rewriting it in Rust within a port.

Decision: **run Xray as a sidecar**.

- The Rust core still owns every decision — which servers exist, which one
  is selected, how traffic is routed, which addresses listen — and emits
  the same Xray JSON config the Go builder emitted.
- `proxy-router` spawns `xray run -c <generated.json>`, supervises it,
  writes `status.json`, and stops the process group.
- The sidecar is provisioned automatically: `xray install`, `start`, `run`
  and the tray download a pinned release into `<config>/bin/xray` and verify
  the release's SHA2-256 before executing it. No manual Xray install.
- Distribution still loses the Go program's single-file property. A release
  build can bundle the Xray binary next to the app (or embed it with
  `include_bytes!` + extraction) once per-platform packaging is set up.
- Keeping Xray preserves behavioral parity. Using sing-box would change
  routing semantics and JSON-config compatibility with panels.

The product shape is a CLI + tray, not a main-window GUI. The tray is a
first-class port (`tray/`) with its own StatusNotifierItem menu, flag icons,
clipboard and login-item handling. The GPUI app is the tray popover, equivalent to the Go project's Fyne
splash window: 340px wide, dynamic height, anchored to the tray click, and
dismissed on focus loss. GPUI has no tray API, which is why the tray is a
separate layer rather than another GPUI window.

## Module map

| Go | Rust | Notes |
| --- | --- | --- |
| `internal/config/config.go` | `core/src/config.rs` | Defaults, strict YAML, tweak/auto-switch validation |
| `internal/config/rules.go` | `core/src/rules.rs` | Rules, pools, DNS refs, typo rejection |
| `internal/config/state.go` | `core/src/state.rs` | Entries, `find`/`find_all`, group scoping |
| `internal/config/tweaks.go` | `core/src/config.rs`, `core/src/xray.rs` | Ranges, fragment/noise/mux application |
| `internal/config/confine_*` | not ported | TUN service's root-read confinement |
| `internal/share/share.go` | `core/src/share/links.rs` | Link parsers |
| `internal/share/json.go` | `core/src/share/mod.rs` | Xray JSON and balancer extraction |
| `internal/share/sanitize.go` | `core/src/share/sanitize.rs` | Allowlist rebuild + probe clamp |
| `internal/subscription` | `core/src/subscription.rs` | Fetch, decode, headers, cleaning |
| `internal/engine/build.go` | `core/src/xray.rs` | Config generation |
| `internal/engine/run.go` | `cli/src/engine.rs` | Sidecar supervision (was in-process) |
| `internal/engine/tweaks.go` | `core/src/xray.rs` | Fragment/noise/mux/interface |
| `internal/engine/pin.go`, `watch*.go` | not ported | Resolve/pin, connection watching, auto-switch |
| `internal/cli/*.go` | `cli/src/main.rs`, `cli/src/engine.rs` | Commands, status, logs |
| `internal/cli/tray*.go`, `tray_country.go` | `tray/src/lib.rs`, `tray/src/model.rs` | StatusNotifierItem menu, country split, icons |
| `internal/cli/panel.go` | `app/src/main.rs` | GPUI tray popover, two pages |
| `internal/cli/anchor_linux_panel.go` | `app/src/main.rs` | 24px anchor rule, X11 reposition, 340px width |
| `internal/cli/icons`, `internal/cli/flags` | `tray/assets/` | Copied PNGs for the tray and flags |
| Xray distribution | `cli/src/engine.rs` | Pinned release, SHA2-256 check, geo download |
| `internal/service/*` | not ported | systemd/launchd units |
| `internal/tun/*` | not ported | TUN device, routes, kill switch, DNS |
| `internal/netif/*` | not ported | Interface detection and binding |
| `internal/sysproxy/*` | not ported | macOS system proxy |
| `internal/safetext` | `subscription.rs` | Control/escape stripping |

## Parity

| Area | State |
| --- | --- |
| Config/rules/state format | Same files, same defaults, strict field checks |
| Share links (all schemes) | Ported |
| Xray JSON subscriptions and pools | Ported |
| Sanitizer | Ported with the same allowlists and drops |
| Subscription fetch | Ported (HTTPS-only default, HWID, UA, redaction) |
| Xray config generation | Ported for proxy mode; pools, DNS, tweaks |
| Interface binding | Config plumbed; no `auto` interface detection |
| Proxy/TUN modes | Proxy only |
| Background service | Detached process + `status.json`; no systemd/launchd |
| Ping / `use --fastest` | TCP handshake, not through-proxy HTTP/download |
| Auto-switching | Not ported |
| Tray | Ported: StatusNotifierItem, country submenus, flags, actions, login item |
| Popover | Ported: anchored, focus-dismissed, single-instance, two pages |
| Xray availability | Automatic verified download; no manual install |
| Shell completions | Not ported |
| `--system-proxy` | Not ported |
| Geo update | Ported (downloads assets) |
| Root/TUN security | Not ported |

## Phases

1. **Foundation (done)** — workspace, core models, link/subscription
   decoding, sanitizer, Xray builder, CLI, tray, optional GPUI panel, tests.
2. **Behavioral parity** — real ping through a temporary Xray instance per
   server, download-speed ranking, `ping --exit`, `use --fastest` via that
   path, geo auto-download when a rule needs it, completions, pool health
   semantics, resolve-and-pin server addresses, auto-switch/watch.
3. **Service and TUN** — systemd user/system units and launchd, detached
   service handoff, TUN front instance, routes, kill switch, DNS takeover,
   root confinement of reads/writes, `outside.sock`.
4. **Desktop integration (Linux done)** — StatusNotifierItem tray, login
   item, single-instance lock, clipboard copy, native menu, anchored
   popover with focus dismissal and a single-instance socket. Remaining:
   macOS tray/login item, native panel positioning without XWayland.
5. **Packaging** — bundle the Xray binary, `.desktop` entry, AppImage/deb,
   macOS app bundle, notarization, update story.

## Security notes carried over

- Provider outbounds are rebuilt from allowlists. Local certificate files,
  `sockopt.mark`/`interface`, kernel WireGuard, `allowInsecure`, reverse
  tunnels and server-only options are dropped; nulls are dropped too.
- Subscription URLs must be HTTPS unless `--allow-http`; errors never
  include the path or query.
- `state.json` and generated configs are written atomically with `0600`.
- Listening beyond loopback requires a login or `allow_open: true`.
- DNS references (`ext:`) must be plain filenames so Xray cannot be pointed
  at arbitrary files.
- Not yet ported: the TUN service's confined reads (ownership checks,
  symlink refusal), root give-back, and the kill switch's socket-mark
  exception. Do not run the Rust port as root for TUN until phase 3.

## GPUI popover notes

- Built against `gpui 0.2.2` from crates.io (Zed's framework, published).
- GPUI has no tray API, so the tray is a separate `ksni` layer.
- The panel is 340px wide: 308px on home, 520px on the server page.
- Placement follows `anchor_linux_panel.go`: 24px from the tray click,
  above a bottom bar, below a top bar, beside a side bar, clamped to the
  monitor with a 6px margin.
- GPUI cannot move or hide an existing window, so each open is a fresh
  process at the new anchor; the previous panel is asked to quit over
  `panel.sock`. X11 `ConfigureWindow` is used after mapping because KWin
  ignores the requested position for this window type. The tray click
  coordinates arrive from `ksni`'s `Tray::activate`.
- Focus loss quits after a 250ms grace; Escape also quits. A second tray
  click sees the lock held and asks the panel to quit, so it toggles.
- The app uses Noto Sans for UI and DejaVu Sans Mono for addresses/latency,
  matching Fyne's defaults; it falls back to the system font elsewhere.
- The outer 10px corners are transparent, and the tray/menu/flag PNGs are
  embedded and extracted under `<config>/panel-assets/` so GPUI can load
  them as images at runtime.
- Provider names contain emoji. Flags become a two-letter country badge;
  other pictographs are stripped for display so a missing emoji font does
  not turn a server name into tofu.
- The app polls `status.json`/`state.json` and the log once a second. It
  does not own the service, so closing the window leaves the proxy running,
  matching the tray's behavior.
- Continuous animation is limited to the route spine's pulse; there is no
  running animation loop beyond the one-second status tick.

## Environment-specific build workarounds

SteamOS has no `/usr/include`, no system `cc`, and this sandbox has no
`/dev/dri`.

- `rust/.cargo/config.toml` passes `-L/usr/lib` and
  `-Wl,-rpath-link,/usr/lib` so the conda linker can resolve
  `libxkbcommon`/`libxcb` for GPUI. Remove it on a normal distro if the
  system linker is used.
- SwiftShader from the Steam runtime provides Vulkan without `/dev/dri`:
  `VK_ICD_FILENAMES=…/vk_swiftshader_icd.json` and
  `LD_LIBRARY_PATH=…/steamrt64`, with X11 (`DISPLAY`) rather than Wayland.
  This is only needed in headless/VMs; a normal desktop uses its GPU.
- GPUI 0.2.2 pulls `xattr 0.2.3`, which does not compile against
  `libc >= 0.2.191` (`ENOATTR` was removed). The workspace pins
  `libc = "=0.2.177"`; keep that pin until `xattr` is fixed.
