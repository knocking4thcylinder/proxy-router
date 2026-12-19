using Microsoft.UI;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Windows.Graphics;
using Windows.System;
using Windows.UI;

namespace Atlas;

internal sealed class AtlasWindow : Window
{
    private readonly Demo demo = Demo.Load();
    private readonly Grid root = new() { Background = Brush(0x1c1d23), RequestedTheme = ElementTheme.Dark };
    private readonly HashSet<string> folded = [];
    private Action? back;
    private const uint Ink = 0xf4f4fa, Muted = 0xacacbc, Relay = 0xaba5ff;

    public AtlasWindow()
    {
        Title = "Proxy Router Atlas · Demo";
        Content = root;
        if (AppWindow.Presenter is OverlappedPresenter frame)
            frame.IsMaximizable = false;
        root.KeyDown += (_, e) =>
        {
            if (e.Key != VirtualKey.Escape) return;
            e.Handled = true;
            if (back is null) Close(); else back();
        };
        Home();
    }

    private void Resize(StackPanel body)
    {
        if (body.XamlRoot is null || body.ActualHeight <= 0) return;
        var scale = body.XamlRoot.RasterizationScale;
        var height = Math.Clamp(body.ActualHeight, 340, 580);
        AppWindow.ResizeClient(new SizeInt32((int)Math.Round(340 * scale), (int)Math.Ceiling(height * scale)));
    }

    private static SolidColorBrush Brush(uint rgb) =>
        new(Color.FromArgb(255, (byte)(rgb >> 16), (byte)(rgb >> 8), (byte)rgb));

    private static TextBlock Text(string text, double size = 13, uint color = Ink) => new()
    {
        Text = text, FontSize = size, Foreground = Brush(color),
        VerticalAlignment = VerticalAlignment.Center, TextTrimming = TextTrimming.CharacterEllipsis
    };

    private static Button ButtonFor(UIElement content, string label, Action click, bool selected = false)
    {
        var button = new Button
        {
            Content = content, CornerRadius = new(10), Padding = new(8, 4, 8, 4), MinHeight = 43,
            HorizontalAlignment = HorizontalAlignment.Stretch, HorizontalContentAlignment = HorizontalAlignment.Stretch,
            Background = selected ? Brush(0x36344e) : new SolidColorBrush(Colors.Transparent),
            BorderThickness = new(0)
        };
        AutomationProperties.SetName(button, label);
        button.Click += (_, _) => click();
        return button;
    }

    private static Button Row(string glyph, string title, string detail, Action click, bool selected = false)
    {
        var grid = new Grid { ColumnSpacing = 9 };
        grid.ColumnDefinitions.Add(new() { Width = new(18) });
        grid.ColumnDefinitions.Add(new() { Width = new(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        var label = Text(title);
        var value = Text(detail, 12, selected ? Relay : Muted);
        value.MaxWidth = 128;
        Grid.SetColumn(label, 1);
        Grid.SetColumn(value, 2);
        grid.Children.Add(new FontIcon { Glyph = glyph, FontSize = 15, Foreground = Brush(selected ? Relay : Muted) });
        grid.Children.Add(label);
        grid.Children.Add(value);
        return ButtonFor(grid, $"{title} {detail}", click, selected);
    }

    private void Show(StackPanel body, Action? previous = null)
    {
        back = previous;
        root.Children.Clear();
        body.VerticalAlignment = VerticalAlignment.Top;
        body.Loaded += (_, _) => Resize(body);
        body.SizeChanged += (_, e) =>
        {
            if (e.PreviousSize.Height != e.NewSize.Height) Resize(body);
        };
        root.Children.Add(new ScrollViewer
        {
            Content = body,
            HorizontalContentAlignment = HorizontalAlignment.Stretch,
            HorizontalScrollMode = ScrollMode.Disabled
        });
    }

    private StackPanel Sheet(string title, Action previous)
    {
        var body = new StackPanel { Padding = new(12), Spacing = 6 };
        body.Children.Add(Row("\uE72B", title, "", previous));
        Show(body, previous);
        return body;
    }

    private Grid Header()
    {
        var header = new Grid { Height = 112, Background = Brush(0x232332) };
        header.Children.Add(AtlasMap.Draw(demo.Route?.Name, demo.Connected));
        var state = demo.Connected ? "on" : "off";
        var image = new Image
        {
            Width = 48, Height = 48, HorizontalAlignment = HorizontalAlignment.Center,
            Source = new SvgImageSource(new Uri($"ms-appx:///Assets/{state}-template.svg"))
        };
        var power = ButtonFor(image, demo.Connected ? "Disconnect" : "Connect", () =>
        {
            demo.Connected = !demo.Connected;
            Home();
        });
        power.Width = power.Height = 76;
        power.Margin = new(14, 0, 0, 0);
        power.HorizontalAlignment = HorizontalAlignment.Left;
        power.CornerRadius = new(23);
        power.Background = Brush(demo.Connected ? Relay : 0x777785);
        header.Children.Add(power);
        var route = demo.Route?.Name ?? "Direct";
        var name = Text(route + "  ⌄", 19);
        name.FontWeight = Microsoft.UI.Text.FontWeights.SemiBold;
        var note = !demo.Connected ? "Disconnected" : demo.Tun ? $"{demo.Rules.Count} rules live" : "Proxy only · Apps paused";
        var picker = ButtonFor(new StackPanel
        {
            Spacing = 3, Children = { Text("Default route", 12, Muted), name, Text(note, 12, Muted) }
        }, $"Default route {route}", () => Pick(demo.Route, target =>
        {
            demo.Direct = target is null;
            if (target is not null) demo.Current = target;
            Home();
        }, Home));
        picker.Margin = new(94, 0, 46, 0);
        header.Children.Add(picker);
        var settings = ButtonFor(new FontIcon { Glyph = "\uE713", FontSize = 17 }, "Settings", Settings);
        settings.HorizontalAlignment = HorizontalAlignment.Right;
        settings.VerticalAlignment = VerticalAlignment.Top;
        settings.Margin = new(0, 5, 6, 0);
        header.Children.Add(settings);
        return header;
    }

    private void Home()
    {
        var body = new StackPanel();
        body.Children.Add(Header());
        var rows = new StackPanel { Padding = new(10, 6, 10, 12), Spacing = 2 };
        body.Children.Add(rows);
        foreach (var group in demo.Rules.GroupBy(r => r.Section).OrderBy(g => g.Key.Length == 0))
        {
            var key = group.Key;
            if (key.Length > 0)
            {
                rows.Children.Add(Row(folded.Contains(key) ? "\uE76C" : "\uE70D", key, $"{group.Count()}", () =>
                {
                    if (!folded.Add(key)) folded.Remove(key);
                    Home();
                }));
                if (folded.Contains(key)) continue;
            }
            foreach (var rule in group)
            {
                var glyph = rule.Kind switch { "Services" => "\uE774", "CLI" => "\uE756", "IP" => "\uE968", _ => "\uE71D" };
                rows.Children.Add(Row(glyph, rule.Name, rule.Destination?.Name ?? "Direct", () => Edit(rule)));
            }
        }
        rows.Children.Add(Row("\uE710", "Add rule", "", () => Edit(null)));
        Show(body);
    }

    private void Pick(Target? selected, Action<Target?> choose, Action previous)
    {
        var body = Sheet("Destination", previous);
        var search = new TextBox { PlaceholderText = "Search servers", CornerRadius = new(9) };
        var items = new StackPanel { Spacing = 2 };
        body.Children.Add(search);
        body.Children.Add(Row("\uE8AB", "Direct", "Bypass proxy", () => choose(null), selected is null));
        body.Children.Add(items);
        void Filter()
        {
            items.Children.Clear();
            foreach (var server in demo.Servers.Where(s => s.Matches(search.Text)))
                items.Children.Add(Row(server.Id == selected ? "\uE73E" : "\uE774", server.Label, server.Latency,
                    () => choose(server.Id), server.Id == selected));
            if (items.Children.Count == 0) items.Children.Add(Text("No matching servers", 13, Muted));
        }
        search.TextChanged += (_, _) => Filter();
        search.Loaded += (_, _) => search.Focus(FocusState.Programmatic);
        Filter();
    }

    private void Edit(Rule? original)
    {
        var title = original?.Title ?? "";
        var alias = original?.Alias ?? "";
        var section = original?.Section ?? "";
        var destination = original?.Destination;
        void Editor()
        {
            var body = Sheet(original is null ? "New rule" : "Edit rule", Home);
            TextBox Field(string caption, string value, string placeholder, Action<string> change)
            {
                var field = new TextBox { Header = caption, Text = value, PlaceholderText = placeholder, CornerRadius = new(9) };
                field.TextChanged += (_, _) => change(field.Text);
                body.Children.Add(field);
                return field;
            }
            Field("Rule name", alias, title, s => alias = s);
            Field("Group", section, "Ungrouped", s => section = s);
            var match = Field("Match", title, "Domain or service", s => title = s);
            body.Children.Add(Row("\uE8AB", "Destination", destination?.Name ?? "Direct",
                () => Pick(destination, t => { destination = t; Editor(); }, Editor)));
            var save = ButtonFor(Text(original is null ? "Add rule" : "Save changes", 14, Relay), "Save rule", () =>
            {
                var rule = new Rule(title.Trim(), original?.Kind ?? "Services", section.Trim(), alias.Trim(),
                    destination?.Group ?? "", destination?.Name ?? "", destination is null);
                if (original is null) demo.Rules.Add(rule);
                else demo.Rules[demo.Rules.FindIndex(item => ReferenceEquals(item, original))] = rule;
                folded.Remove(rule.Section);
                Home();
            }, true);
            save.IsEnabled = !string.IsNullOrWhiteSpace(title);
            match.TextChanged += (_, _) => save.IsEnabled = !string.IsNullOrWhiteSpace(title);
            body.Children.Add(save);
        }
        Editor();
    }

    private void Settings()
    {
        var body = Sheet("Settings", Home);
        body.Children.Add(Row("\uE774", "Traffic mode", demo.Tun ? "All traffic" : "Proxy only", () =>
        {
            var modes = Sheet("Traffic mode", Settings);
            foreach (bool tun in new[] { true, false })
                modes.Children.Add(Row(tun == demo.Tun ? "\uE73E" : "\uE774", tun ? "All traffic" : "Proxy only", "",
                    () => { demo.Tun = tun; Settings(); }, tun == demo.Tun));
        }));
        var auto = new ToggleSwitch { Header = "Auto-switch", IsOn = demo.Auto };
        auto.Toggled += (_, _) => demo.Auto = auto.IsOn;
        body.Children.Add(auto);
        body.Children.Add(Text("Local proxies", 12, Muted));
        foreach (var (name, value) in demo.Addresses)
            body.Children.Add(new TextBlock { Text = $"{name}    {value}", IsTextSelectionEnabled = true });
        body.Children.Add(Text("Demo · Changes last until you close the window.", 12, Relay));
    }
}
