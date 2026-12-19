using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using System.Diagnostics;
using Windows.ApplicationModel.DataTransfer;

namespace Atlas;

internal sealed partial class AtlasWindow
{
    private string? latest;

    private static void Copy(string value)
    {
        var package = new DataPackage();
        package.SetText(value);
        Clipboard.SetContent(package);
        Clipboard.Flush();
    }

    private void Settings()
    {
        var body = Sheet("Settings", Home);
        body.Children.Add(Option("\uE774", "Traffic mode", data.Tun ? "All traffic" : "Proxy only", () =>
        {
            var modes = Sheet("Traffic mode", Settings);
            foreach (bool tun in new[] { true, false })
            {
                modes.Children.Add(Row(tun == data.Tun ? "\uE73E" : "\uE774", tun ? "All traffic" : "Proxy only", "",
                    () => { if (data.Tun == tun) Settings(); else Change(new("mode", Enabled: tun), Settings, "Switching mode…"); }, tun == data.Tun));
                modes.Children.Add(Hint(tun ? "Route traffic through Wintun. Rules override the default route. Requires administrator approval and wintun.dll."
                    : "Only apps configured to use the local proxy are routed. App rules pause."));
            }
        }));
        void ToggleSetting(string glyph, string label, bool value, bool enabled, Action<bool> change, string? hint = null)
        {
            var toggle = new ToggleSwitch { IsOn = value, IsEnabled = enabled, OnContent = null, OffContent = null,
                Width = 44, MinWidth = 0, HorizontalAlignment = HorizontalAlignment.Right };
            toggle.Resources["ToggleSwitchFillOn"] = Brush(Relay);
            Microsoft.UI.Xaml.Automation.AutomationProperties.SetName(toggle, label);
            toggle.Toggled += (_, _) => change(toggle.IsOn);
            var description = new StackPanel { Spacing = 2, Children = { Text(label) } };
            if (hint != null) description.Children.Add(Text(hint, 11, Muted));
            var icon = Symbol(glyph);
            icon.Width = 19;
            var row = Pair(Horizontal(8, icon, description), toggle);
            row.Margin = new(8, 0, 8, 0);
            row.MinHeight = 43;
            body.Children.Add(row);
        }
        ToggleSetting("\uE8AB", "Auto-switch", data.Auto, data.Current.Name.Length > 0,
            value => Change(new("auto", Enabled: value), Settings), "Switch if the server stalls.");
        body.Children.Add(Divider());
        if (!router.Preview)
        {
            ToggleSetting("\uE7E8", "Start tray at login", router.Login, true, value => Perform(() =>
            {
                router.SetLogin(value);
                return Task.CompletedTask;
            }));
            body.Children.Add(Option("\uE8B7", "Files and logs", "", Files));
            if (router.OwnsWorker)
                body.Children.Add(Option("\uE72C", "Restart routing", "", () => Change(new("restart"), Settings, "Restarting…")));
            if (router.RestartRequired) body.Children.Add(Hint("Update installed. Quit and reopen Proxy Router."));
            else if (!string.IsNullOrEmpty(latest))
                body.Children.Add(Option("\uE896", "Install update", latest, () =>
                    Confirm("Install update?", $"Install {latest}? Quit and reopen Proxy Router to use the update.",
                        "Install update", () => Change(new("update"), Settings, "Installing update…"), Settings)));
            else body.Children.Add(Option("\uE72C", latest == null ? "Check for updates" : "Up to date", "", () =>
                Perform(async () => { latest = await router.Read<string>(new("check")); Settings(); }, "Checking for updates…")));
        }
        else body.Children.Add(Hint("Demo · Changes last until the window closes."));
        if (data.Addresses.Count > 0)
        {
            body.Children.Add(Divider());
            body.Children.Add(Hint("Local proxies"));
        }
        foreach (var (name, value) in data.Addresses.OrderBy(item => item.Key))
            body.Children.Add(Row("\uE8C8", name, value, () => Perform(() =>
            {
                Copy(value);
                Message("Address copied");
                return Task.CompletedTask;
            })));
    }

    private void Files()
    {
        var body = Sheet("Files and logs", Settings);
        void Open(string label, string file, string detail)
        {
            body.Children.Add(Option("\uE8A5", label, detail, () => Perform(async () =>
            {
                var path = file == "rules" ? await router.Read<string>(new("rules")) : Path.Combine(router.Directory, file);
                var start = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,
                    file == "" ? @"..\explorer.exe" : "notepad.exe")) { UseShellExecute = false };
                start.ArgumentList.Add(path);
                Process.Start(start)?.Dispose();
            }, "Opening…")));
        }
        Open("Routing rules", "rules", "Domain and IP");
        Open("Config file", "config.yaml", "config.yaml");
        Open("Service log", "proxy-router.log", "proxy-router.log");
        Open("Config folder", "", "");
    }
}
