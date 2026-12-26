# Atlas for Windows

Atlas is an unpackaged WinUI 3 panel. The Windows release workflow bundles
it with the Go CLI for x64 and ARM64. The panel needs the matching .NET 10
Desktop Runtime and Windows App Runtime 2.7. CLI commands run without the
desktop runtimes.

## Use the panel

```powershell
.\proxy-router.exe panel
.\proxy-router.exe tray
```

The first command opens the panel. The second starts it hidden in the
notification area. Additional launches reuse the same panel for the same
config directory. Left-click toggles the panel. Right-click for **Open**
and **Quit Proxy Router**. Escape goes back or hides the panel. Choose **Settings → Quit tray**
or press **Ctrl+Q** with the panel focused to exit the tray and stop any
routing worker it started.

Open **Settings → Subscriptions** to add an HTTPS link, refresh one or
all subscriptions, or remove a provider. Use **Default route** to search, save and
test servers. **Add rule** accepts services, domains, apps, commands,
addresses and subnets. Select a destination before saving. Group actions
show the affected rules before you apply changes.

With **Settings → All traffic** off, the configured HTTP and SOCKS listeners
serve apps in proxy-only mode. Turning on **All traffic** requires the matching Wintun DLL beside `proxy-router.exe` or
in System32, and Windows administrator approval for the routing worker.
The DLL is installed separately. Rules for individual apps use executable
names, and discovered CLI commands use absolute paths.

The tray controls its own worker. Quitting the tray stops that worker.
A separate terminal session must be stopped from its terminal. Start at
login launches the tray only. The Windows filtering rules last for the
worker session. They do not persist across crashes or restarts, and the
Windows firewall configuration does not implement custom `system_route`
exemptions. Reconnect after changing tunnel settings.

The default directory is `%APPDATA%\proxy-router`. Pass `--dir` to the CLI
to use a separate config. Updates replace the bundled executable. After an in-app update,
Atlas waits for you to disconnect before relaunching with the new build. Automatic updates use the
configured channel and interval while the panel is hidden and routing
is disconnected. Each bundle is extracted once under
`%LOCALAPPDATA%\proxy-router\atlas` using its content hash.

## Build on Windows

Install Go, the .NET 10 SDK and the Windows SDK. Run from the repository
root in PowerShell, substituting `win-arm64` and `arm64` for ARM64.

```powershell
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
dotnet publish windows/atlas/Atlas.csproj -c Release -r win-x64 --self-contained false -o dist/atlas
go build -o dist/proxy-router.exe .
.\dist\proxy-router.exe panel
```

This development build reads the panel from the adjacent `atlas` folder.
For a single executable, use a fresh publish directory and run the
following after publishing.

```powershell
.\windows\atlas\Bundle.ps1 -PublishDirectory dist/atlas -Destination internal/cli/atlas-winui.zip
go build -tags winui -o dist/proxy-router.exe .
```

## Verification

Run the interactive demo without a CLI, network changes or user config.

```powershell
.\dist\atlas\Atlas.exe --demo
```

For a live smoke test, open a disposable config with
`proxy-router.exe --dir "$env:TEMP\atlas-smoke" panel`. Add a Direct rule,
change its match, reopen it, rename its group, and delete it. Check tray
toggle, right-click, Escape, outside-click dismissal and monitor scaling.
Use a dedicated Windows test machine for UAC, actual routing, DNS,
disconnect cleanup, login startup and updates.

Build the WinUI application on Windows. The XAML compiler generates the
application startup code and resources. The bundle script works in Windows
PowerShell 5.1 and PowerShell 7 and uses forward slashes for nested assets.
