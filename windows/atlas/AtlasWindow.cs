using Microsoft.UI;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Windows.Graphics;
using Windows.System;
using Windows.UI;

namespace Atlas;

internal sealed partial class AtlasWindow : Window
{
    private Snapshot data = new();
    private readonly Router router;
    private readonly Tray? tray;
    private readonly DispatcherTimer timer = new() { Interval = TimeSpan.FromSeconds(2) };
    private readonly TextBlock notice = Text("", 12, 0xffaaa8);
    private readonly StackPanel surface = new() { VerticalAlignment = VerticalAlignment.Top, Background = Brush(0x1c1d23), CornerRadius = new(20) };
    private bool pending, refreshing, closed;
    private long dismissed, generation, nextUpdate;
    private bool pollFailed, settingsPage;
    private double lastScale;
    private bool StillHere(long token) => !closed && generation == token;
    private string? lastSnapshot;
    private readonly Grid root = new() { Background = Brush(0x1c1d23), RequestedTheme = ElementTheme.Dark };
    private readonly HashSet<string> folded = [];
    private Action? back;
    private const uint Ink = 0xf4f4fa, Muted = 0xacacbc, Relay = 0xaba5ff;

    public AtlasWindow(Router session)
    {
        router = session;
        router.Progress = line => { if (!closed) Message(line); };
        Title = router.Preview ? "Proxy Router Atlas · Demo" : "Proxy Router";
        Content = root;
        notice.TextWrapping = TextWrapping.Wrap;
        notice.Margin = new(12, 4, 12, 10);
        notice.Visibility = Visibility.Collapsed;
        surface.Children.Add(notice);
        root.Children.Add(new ScrollViewer { Content = surface, VerticalContentAlignment = VerticalAlignment.Top, HorizontalContentAlignment = HorizontalAlignment.Stretch,
            HorizontalScrollMode = ScrollMode.Disabled });
        if (!router.Preview)
            root.Children.Add(new Border { CornerRadius = new(20), BorderThickness = new(1),
                BorderBrush = new SolidColorBrush(Color.FromArgb(24, 255, 255, 255)), IsHitTestVisible = false });
        if (AppWindow.Presenter is OverlappedPresenter frame)
        {
            frame.IsMaximizable = frame.IsResizable = false;
            if (!router.Preview)
            {
                frame.SetBorderAndTitleBar(false, false);
                AppWindow.IsShownInSwitchers = false;
            }
        }
        if (!router.Preview)
        {
            tray = new Tray(Toggle, Reveal, Close);
            Activated += (_, e) =>
            {
                if (e.WindowActivationState == WindowActivationState.Deactivated && !closed) Hide();
            };
        }
        Closed += (_, _) => { closed = true; timer.Stop(); tray?.Dispose(); };
        var quit = new KeyboardAccelerator { Key = VirtualKey.Q, Modifiers = VirtualKeyModifiers.Control };
        quit.Invoked += (_, e) =>
        {
            e.Handled = true;
            QuitTray();
        };
        root.KeyboardAccelerators.Add(quit);
        root.KeyDown += (_, e) =>
        {
            if (e.Key != VirtualKey.Escape) return;
            e.Handled = true;
            if (back != null) back(); else if (router.Preview) Close(); else Hide();
        };
        surface.Loaded += (_, _) =>
        {
            surface.XamlRoot.Changed += (_, _) => { if (surface.XamlRoot.RasterizationScale != lastScale) Resize(); };
            Resize();
        };
        surface.SizeChanged += (_, e) => { if (e.PreviousSize.Height != e.NewSize.Height) Resize(); };
        timer.Tick += (_, _) => Poll();
        timer.Start();
        Home();
        Poll();
    }

    private void QuitTray()
    {
        if (pending) { Message("Finish the current action first."); return; }
        Close();
    }

    private void Hide()
    {
        if (!AppWindow.IsVisible) return;
        dismissed = Environment.TickCount64;
        generation++;
        AppWindow.Hide();
    }

    private void Toggle()
    {
        if (AppWindow.IsVisible) Hide();
        else if (Environment.TickCount64 - dismissed > 400) Reveal();
    }

    private Windows.Graphics.PointInt32? anchor;
    public void Reveal()
    {
        if (closed) return;
        if (!router.Preview)
        {
            var point = tray?.Anchor;
            var work = DisplayArea.Primary.WorkArea;
            anchor = point.HasValue ? new(point.Value.X, point.Value.Y) : new(work.X + work.Width - 16, work.Y + work.Height);
        }
        if (!AppWindow.IsVisible && back != null) Home();
        AppWindow.Show();
        Activate();
        Resize();
        Poll();
    }

    private void Resize()
    {
        if (closed || surface.XamlRoot == null || !AppWindow.IsVisible) return;
        double scale = lastScale = surface.XamlRoot.RasterizationScale;
        var height = Math.Clamp(surface.ActualHeight, 174, 580);
        AppWindow.ResizeClient(new SizeInt32((int)Math.Round(340 * scale), (int)Math.Ceiling(height * scale)));
        RoundPanel(scale);
        if (anchor is not { } point) return;
        var area = DisplayArea.GetFromPoint(point, DisplayAreaFallback.Nearest).WorkArea;
        int w = AppWindow.Size.Width, h = AppWindow.Size.Height;
        int top = point.Y > area.Y + area.Height / 2 ? point.Y - h - 8 : point.Y + 8;
        AppWindow.Move(new PointInt32(Math.Clamp(point.X - w / 2, area.X, area.X + Math.Max(0, area.Width - w)),
            Math.Clamp(top, area.Y, area.Y + Math.Max(0, area.Height - h))));
    }

    private void Message(string text, bool error = false)
    {
        notice.Foreground = Brush(error || text.Length > 0 && text == data.Problem ? Danger : Muted);
        notice.Text = text;
        notice.Visibility = string.IsNullOrEmpty(text) ? Visibility.Collapsed : Visibility.Visible;
    }

    private async void Poll()
    {
        if (pending || refreshing || closed) return;
        refreshing = true;
        try
        {
            var snapshot = await router.Refresh();
            if (closed || pending) return;
            var key = System.Text.Json.JsonSerializer.Serialize(snapshot);
            if (pollFailed) { pollFailed = false; Message(snapshot.Problem, true); }
            if (!router.Preview && !router.RestartRequired && snapshot.UpdateSeconds > 0 && !snapshot.Connected && !router.OwnsWorker)
            {
                var now = Environment.TickCount64;
                bool due = nextUpdate > 0 && now >= nextUpdate;
                if (nextUpdate == 0 || due) nextUpdate = now + snapshot.UpdateSeconds * 1000;
                if (due && !AppWindow.IsVisible)
                {
                    Perform(async () =>
                    {
                        var found = await router.Read<string>(new("check"));
                        if (!closed && !AppWindow.IsVisible && found.Length > 0)
                        {
                            await router.Change(new("update"), snapshot);
                            if (!closed && !router.OwnsWorker) Close();
                        }
                    }, "Checking for updates…");
                    return;
                }
            }
            if (lastSnapshot == key) return;
            lastSnapshot = key;
            data = snapshot;
            tray?.Update(data, false);
            if (back == null) Home();
        }
        catch (Exception ex) { if (!closed) { lastSnapshot = null; pollFailed = true; Message(ex.Message, true); } }
        finally { refreshing = false; }
    }

    private async void Perform(Func<Task> work, string status = "Working…")
    {
        if (closed) return;
        if (pending) { Message("Finish the current action first."); return; }
        pending = true;
        // Escape, click-away and navigation remain available while mutations serialize.
        var token = generation;
        tray?.Update(data, true);
        Message(status);
        try { await work(); if (!closed && notice.Text == status) Message(data.Problem); }
        catch (Exception ex)
        {
            if (StillHere(token)) { pending = false; if (settingsPage) Settings(); Message(ex.Message, true); }
        }
        finally
        {
            pending = false;
            if (!closed) tray?.Update(data, false);
        }
    }

    private void Change(Request q, Action done, string status = "Saving…") => Perform(async () =>
    {
        var token = generation;
        try { await router.Change(q, data); }
        catch (InvalidOperationException ex) when (q.Action is "subUpdate" or "subUpdateAll")
        {
            // Even partial refreshes save new servers and per-provider failure flags.
            data = await router.Refresh();
            if (StillHere(token)) { Subscriptions(); Message(ex.Message, true); }
            return;
        }
        if (closed) return;
        // Closing Atlas also stops its routing worker and releases the WFP filters.
        if (router.RestartRequired && !router.OwnsWorker) { Close(); return; }
        data = await router.Refresh();
        lastSnapshot = System.Text.Json.JsonSerializer.Serialize(data);
        if (StillHere(token)) done(); else if (!closed && back == null) Home();
    }, status);

    private void Power() => Change(new("power"), Home, data.Connected ? "Disconnecting…" : "Connecting…");

    private static SolidColorBrush Brush(uint rgb) =>
        new(Color.FromArgb(255, (byte)(rgb >> 16), (byte)(rgb >> 8), (byte)rgb));

    private static TextBlock Text(string text, double size = 14, uint color = Ink) => new()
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
            Background = selected ? Brush(0x302e45) : new SolidColorBrush(Colors.Transparent),
            BorderThickness = new(0)
        };
        button.Resources["ButtonBackgroundPointerOver"] = new SolidColorBrush(Color.FromArgb(17, 255, 255, 255));
        button.Resources["ButtonBackgroundPressed"] = new SolidColorBrush(Color.FromArgb(28, 255, 255, 255));
        AutomationProperties.SetName(button, label);
        if (selected) AutomationProperties.SetItemStatus(button, "Selected");
        button.Click += (_, _) => click();
        return button;
    }

    private static Image? Flag(Server? server)
    {
        if (server?.Flag.Length != 4) return null;
        var code = string.Concat(server.Flag.EnumerateRunes().Select(r => (char)('a' + r.Value - 0x1f1e6)));
        if (code.Length != 2 || code.Any(c => c < 'a' || c > 'z')) return null;
        var path = Path.Combine(AppContext.BaseDirectory, "Assets", "Flags", code + ".png");
        if (!File.Exists(path)) return null;
        return new Image { Width = 17, Height = 17, Source = new BitmapImage(new Uri(path)) };
    }

    private static Button Row(string glyph, string title, string detail, Action click, bool selected = false, Server? server = null, UIElement? icon = null)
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
        grid.Children.Add(icon ?? (UIElement?)Flag(server) ?? new FontIcon { Glyph = glyph, FontSize = 15, Foreground = Brush(selected ? Relay : Muted) });
        grid.Children.Add(label);
        grid.Children.Add(value);
        return ButtonFor(grid, $"{title} {detail}", click, selected);
    }

    private void Show(StackPanel body, Action? previous = null)
    {
        generation++;
        settingsPage = false;
        back = previous;
        if (surface.Children.Count > 1) surface.Children.RemoveAt(0);
        surface.Children.Insert(0, body);
        ((ScrollViewer)root.Children[0]).ChangeView(null, 0, null, true);
        Message(data.Problem);
    }

    private StackPanel Sheet(string title, Action previous, FrameworkElement? accessory = null)
    {
        var body = new StackPanel { Padding = new(13), Spacing = 5 };
        var label = Text(title, 18);
        label.FontWeight = Semibold;
        var backButton = IconButton("\uE76B", "Back", previous);
        backButton.Width = 30;
        var header = new Grid { Height = 32, ColumnSpacing = 8 };
        header.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        header.ColumnDefinitions.Add(new());
        header.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        Grid.SetColumn(label, 1);
        header.Children.Add(backButton);
        header.Children.Add(label);
        if (accessory != null)
        {
            Grid.SetColumn(accessory, 2);
            header.Children.Add(accessory);
        }
        ToolTipService.SetToolTip(label, title);
        body.Children.Add(header);
        Show(body, previous);
        return body;
    }

    private static Grid Pair(FrameworkElement main, FrameworkElement side)
    {
        var grid = new Grid { ColumnSpacing = 4 };
        grid.ColumnDefinitions.Add(new() { Width = new(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        Grid.SetColumn(side, 1);
        grid.Children.Add(main);
        grid.Children.Add(side);
        return grid;
    }

    private static Button IconButton(string glyph, string name, Action action, bool active = false)
    {
        var button = ButtonFor(new FontIcon { Glyph = glyph, FontSize = 16, Foreground = Brush(active ? Relay : Muted) }, name, action);
        button.Width = button.Height = button.MinHeight = 32;
        button.Padding = new(0);
        button.HorizontalContentAlignment = HorizontalAlignment.Center;
        ToolTipService.SetToolTip(button, name);
        return button;
    }

    private static TextBlock Hint(string text)
    {
        var block = Text(text, 12, Muted);
        block.TextWrapping = TextWrapping.Wrap;
        block.Margin = new(8, 3, 8, 3);
        return block;
    }

    private Grid Header()
    {
        var background = new LinearGradientBrush { StartPoint = new(0, 0), EndPoint = new(1, 0) };
        background.GradientStops.Add(new() { Color = Color.FromArgb(255, 34, 34, 44), Offset = 0 });
        background.GradientStops.Add(new() { Color = Color.FromArgb(255, 39, 38, 68), Offset = 1 });
        var header = new Grid { Height = 112, Background = background };
        header.Children.Add(AtlasMap.Draw(data.Find(data.Route), data.Icon == "on"));
        bool on = data.Icon == "on";
        var face = new Grid { Width = 76, Height = 76, CornerRadius = new(23) };
        var gradient = new LinearGradientBrush { StartPoint = new(0, 0), EndPoint = new(1, 1) };
        gradient.GradientStops.Add(new() { Color = Brush(0xc7c3ff).Color, Offset = 0 });
        gradient.GradientStops.Add(new() { Color = Brush(Relay).Color, Offset = 0.55 });
        gradient.GradientStops.Add(new() { Color = Brush(0x9d97f6).Color, Offset = 1 });
        face.Background = on ? gradient : Brush(0x181920);
        if (data.Icon == "waiting") face.Children.Add(new ProgressRing { Width = 24, Height = 24, IsActive = true });
        else
        {
            var state = on ? "on" : "off";
            face.Children.Add(new BitmapIcon
            {
                Width = 48, Height = 48, Foreground = Brush(on ? 0x1c1a26 : Muted),
                UriSource = new Uri($"ms-appx:///Assets/{state}-template.png")
            });
        }
        var power = ButtonFor(face, data.Connected ? "Disconnect" : "Connect", Power);
        power.IsEnabled = router.Preview || (!data.Connected || router.OwnsWorker) && lastSnapshot != null;
        power.Padding = new(0);
        power.Width = power.Height = 76;
        power.Margin = new(19, 0, 0, 0);
        power.HorizontalAlignment = HorizontalAlignment.Left;
        power.CornerRadius = new(23);
        power.Shadow = new ThemeShadow();
        power.Translation = new System.Numerics.Vector3(0, 0, 6);
        header.Children.Add(power);
        var route = data.Default.Length == 0 ? "Unavailable" : data.Label(data.Route);
        var name = Text(route, 18);
        name.MaxLines = 2;
        name.TextWrapping = TextWrapping.Wrap;
        name.FontWeight = Semibold;
        var routeName = new Grid { ColumnSpacing = 5, HorizontalAlignment = HorizontalAlignment.Left };
        var flag = data.Default.Length == 0 ? null : data.Route == null ? DirectIcon(Relay) : (UIElement?)Flag(data.Find(data.Route));
        if (flag != null)
        {
            routeName.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
            routeName.Children.Add(flag);
        }
        var arrow = Symbol("\uE70D", 10, Relay);
        Grid.SetColumn(name, routeName.ColumnDefinitions.Count);
        routeName.ColumnDefinitions.Add(new());
        Grid.SetColumn(arrow, routeName.ColumnDefinitions.Count);
        routeName.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        routeName.Children.Add(name);
        routeName.Children.Add(arrow);
        var note = Text(data.Note, 12, Muted);
        note.MaxLines = 2;
        note.TextWrapping = TextWrapping.Wrap;
        var picker = ButtonFor(new StackPanel
        {
            Spacing = 4, Children = { Text("Default route", 12, Muted), routeName, note }
        }, $"Default route {route}", () => Pick(data.Route, target =>
            Change(new Request(target == null ? "default" : "select").WithTarget(target), Home), Home, true));
        picker.Padding = new(0);
        picker.Margin = new(110, 0, 54, 0);
        header.Children.Add(picker);
        var settings = IconButton("\uE713", "Settings", Settings);
        settings.HorizontalAlignment = HorizontalAlignment.Right;
        settings.VerticalAlignment = VerticalAlignment.Top;
        settings.Margin = new(0, 11, 9, 0);
        settings.Content = Symbol("\uE713", 18, Ink);
        settings.CornerRadius = new(16);
        settings.Background = new SolidColorBrush(Color.FromArgb(150, 19, 20, 28));
        header.Children.Add(settings);
        return header;
    }

    private void Home()
    {
        var header = Header();
        var originalMap = header.Children[0];
        var body = new StackPanel();
        body.Children.Add(header);
        body.Children.Add(new Border { Height = 1, Background = Brush(0x393941) });
        var rows = new StackPanel { Padding = new(12, 0, 12, 0) };
        body.Children.Add(new ScrollViewer { Content = rows, MaxHeight = 260, Margin = new(0, 6, 0, 0),
            HorizontalContentAlignment = HorizontalAlignment.Stretch, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        foreach (var group in data.Rules.GroupBy(r => r.Section).OrderBy(g => g.Key.Length == 0).ThenBy(g => g.Key))
        {
            var key = group.Key;
            if (key.Length > 0)
            {
                var title = Text(key, 13, Relay);
                title.FontWeight = Semibold;
                title.MaxWidth = 184;
                var groupLabel = Horizontal(8, Symbol(folded.Contains(key) ? "\uE76C" : "\uE70D", 11, Relay),
                    title, Text(group.Count().ToString(), 12, Muted));
                if (group.Any(r => r.Blocked)) groupLabel.Children.Add(Symbol("\uE7BA", 14, Danger));
                var heading = ButtonFor(groupLabel, $"{key} {group.Count()}", () =>
                {
                    if (!folded.Add(key)) folded.Remove(key);
                    Home();
                });
                AutomationProperties.SetItemStatus(heading, folded.Contains(key) ? "Collapsed" : "Expanded");
                heading.Height = heading.MinHeight = 34;
                rows.Children.Add(Pair(heading, IconButton("\uE712", "Edit group " + key, () => EditGroup(key))));
                if (folded.Contains(key)) continue;
            }
            foreach (var rule in group.OrderBy(r => r.Name))
            {
                var row = RuleRow(rule);
                if (!rule.Direct && !rule.Blocked)
                {
                    FrameworkElement? preview = null;
                    row.PointerEntered += (_, _) => header.Children[0] = preview ??= AtlasMap.Draw(data.Find(rule.Destination), data.Icon == "on");
                    row.PointerExited += (_, _) => header.Children[0] = originalMap;
                }
                row.Opacity = data.Icon == "on" && data.Tun ? 1 : 0.65;
                rows.Children.Add(row);
            }
        }
        var add = ButtonFor(Horizontal(9, Symbol("\uE710", 15, Relay), Text("Add rule", 14, Relay)), "Add rule", () => Matches(null, (rule, kind) =>
        {
            var existing = data.Rules.Find(r => r.Key == rule.Key);
            if (existing != null) Edit(existing);
            else Edit(rule, kind);
        }, Home));
        add.IsEnabled = data.Revision.Length > 0;
        add.Margin = new(12, 0, 12, 12);
        body.Children.Add(add);
        Show(body);
    }

    private static Grid Tabs(string[] titles, int selected, Action<int> choose)
    {
        var tabs = new Grid { ColumnSpacing = 3 };
        for (int i = 0; i < titles.Length; ++i)
        {
            int index = i;
            tabs.ColumnDefinitions.Add(new());
            var label = Text(titles[i], 13, selected == i ? Ink : Muted);
            label.FontWeight = Semibold;
            label.HorizontalAlignment = HorizontalAlignment.Center;
            var tab = ButtonFor(label, titles[i], () => choose(index), selected == i);
            AutomationProperties.SetItemStatus(tab, selected == i ? "Selected" : "Not selected");
            tab.MinHeight = 32;
            if (selected == i) tab.Background = Brush(0x36344e);
            tab.Padding = new(2);
            Grid.SetColumn(tab, i);
            tabs.Children.Add(tab);
        }
        return tabs;
    }

    private static TextBox Search(string hint)
    {
        var field = Input(hint, true);
        AutomationProperties.SetName(field, hint);
        field.Loaded += (_, _) => field.Focus(FocusState.Programmatic);
        return field;
    }

    private void Pick(Target? selected, Action<Target?> choose, Action previous, bool global = false, bool hasSelection = true)
    {
        var body = Sheet(global ? "Default route" : "Destination", previous);
        var search = Search("Search servers");
        var items = new StackPanel();
        var tabs = new ContentControl { HorizontalContentAlignment = HorizontalAlignment.Stretch };
        int scope = 0;
        if (global) body.Children.Add(new Border { Height = 16, Padding = new(7, 0, 0, 0),
            Child = Text("Applies to traffic without a matching rule.", 12, Muted) });
        var direct = hasSelection && selected == null;
        body.Children.Add(Row("", "Direct", direct ? "✓" : "Bypass the proxy", () => choose(null), direct, icon: DirectIcon(direct ? Relay : Muted)));
        body.Children.Add(SearchBox(search));
        var latency = IconButton("", "Test latency", () => Change(new("ping"), Filter, "Testing servers…"));
        latency.Content = new Microsoft.UI.Xaml.Shapes.Polyline
        {
            Stroke = Brush(Muted), StrokeThickness = 1.5,
            Points = new PointCollection { new(0, 9), new(4, 9), new(7, 1), new(10, 16), new(13, 5), new(15, 9), new(18, 9) }
        };
        latency.IsEnabled = data.Servers.Length > 0;
        body.Children.Add(Pair(tabs, latency));
        body.Children.Add(new ScrollViewer { Content = items, Height = 215, HorizontalContentAlignment = HorizontalAlignment.Stretch });
        Server[] results = [];
        void Filter()
        {
            items.Children.Clear();
            if (global && scope == 0 && search.Text.Length == 0)
            {
                var fastest = Row("\uE945", "Fastest available", "", () => Change(new("fastest"), Home, "Testing servers…"));
                fastest.IsEnabled = data.Servers.Length > 0;
                items.Children.Add(fastest);
            }
            var filtered = data.Servers.Where(s => s.Matches(search.Text));
            results = (scope switch
            {
                1 => filtered.Where(s => s.Saved),
                2 => filtered.Where(s => s.Recent >= 0).OrderBy(s => s.Recent),
                _ => filtered
            }).ToArray();
            foreach (var server in results)
            {
                var current = server.Id == selected;
                var meta = Horizontal(6, Text(server.Latency, 11, Muted));
                if (current) meta.Children.Add(Symbol("\uE73E", 12, Relay));
                var group = Text(server.Group, 11, Muted);
                group.MaxWidth = 72;
                var line = Pair(Text(server.Label), group);
                var content = new Grid { ColumnSpacing = 6 };
                content.ColumnDefinitions.Add(new() { Width = new(19) });
                content.ColumnDefinitions.Add(new());
                content.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
                Grid.SetColumn(line, 1);
                Grid.SetColumn(meta, 2);
                content.Children.Add((UIElement?)Flag(server) ?? Symbol("\uE774", 15, Relay));
                content.Children.Add(line);
                content.Children.Add(meta);
                var row = ButtonFor(content, $"{server.Label}, {server.Group}, {server.Country}, {server.Latency}", () => choose(server.Id), current);
                ToolTipService.SetToolTip(row, $"{server.Group} · {server.Country} · {server.Name}");
                var star = IconButton(server.Saved ? "\uE735" : "\uE734", (server.Saved ? "Unsave " : "Save ") + server.Label,
                    () => Change(new Request("favorite", Enabled: !server.Saved).WithTarget(server.Id), Filter), server.Saved);
                items.Children.Add(Pair(row, star));
            }
            if (results.Length == 0) items.Children.Add(new Border { Height = 50, Child =
                new TextBlock { Text = "No matching servers", FontSize = 14, Foreground = Brush(Muted),
                    HorizontalAlignment = HorizontalAlignment.Center, VerticalAlignment = VerticalAlignment.Center } });
        }
        void SelectScope(int next)
        {
            scope = next;
            tabs.Content = Tabs(["All", "Saved", "Recent"], scope, SelectScope);
            Filter();
        }
        search.TextChanged += (_, _) => Filter();
        search.KeyDown += (_, e) =>
        {
            if (e.Key == VirtualKey.Enter && results.Length == 1) { e.Handled = true; choose(results[0].Id); }
        };
        SelectScope(0);
    }
}
