# Atlas for Windows · WinUI 3 demo

This standalone window uses native WinUI 3 controls and the Linux demo
fixture. Changes live in memory. Power, route selection and settings only
affect the demo. Closing the window resets the sample rules.

## Run on Windows

Install the .NET 10 SDK and the Windows App Runtime 2.7 matching the target
architecture. From the repository root, run the following in PowerShell.

```powershell
dotnet run --project windows/atlas/Atlas.csproj -r win-x64
```

For native ARM64, use `-r win-arm64`. The app uses the unpackaged Windows
App SDK bootstrapper. The standard Go build and installer are unchanged.

Try switching the default route, searching by country and collapsing Work.
Open Terminal, change its name and destination, save, and reopen it. The
gear opens the simulated traffic mode and auto-switch controls. Escape
returns to the previous screen or closes the home window.

## Cross-compile for development

On Linux, this checks the managed code and the target-specific references.
Windows builds should keep resource generation enabled.

```sh
dotnet build windows/atlas/Atlas.csproj -r win-x64 -p:AppxGeneratePriEnabled=false
dotnet build windows/atlas/Atlas.csproj -r win-arm64 -p:AppxGeneratePriEnabled=false
```

Windows tray activation, live Go actions, persistent rule validation,
application discovery, updates and packaging are still pending.
