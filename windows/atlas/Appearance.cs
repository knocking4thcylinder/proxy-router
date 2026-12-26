using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Microsoft.UI.Xaml.Shapes;
using System.Runtime.InteropServices;
using Windows.UI;

namespace Atlas;

internal sealed partial class AtlasWindow
{
    private const uint Danger = 0xff939e;
    private static readonly Windows.UI.Text.FontWeight Semibold = Microsoft.UI.Text.FontWeights.SemiBold;

    // Clip the whole HWND, including the non-client frame left by the
    // overlapped presenter. The region uses physical pixels, not XAML DIPs.
    [DllImport("gdi32.dll")]
    private static extern nint CreateRoundRectRgn(int left, int top, int right, int bottom, int width, int height);
    [DllImport("user32.dll")]
    private static extern int SetWindowRgn(nint hwnd, nint region, bool redraw);
    [DllImport("gdi32.dll")]
    private static extern bool DeleteObject(nint handle);
    [DllImport("user32.dll")]
    private static extern bool ClientToScreen(nint hwnd, ref System.Drawing.Point point);
    private (int, int, int, int, int) lastRegion;

    private void RoundPanel(double scale)
    {
        if (router.Preview) return;
        var size = AppWindow.ClientSize;
        var hwnd = WinRT.Interop.WindowNative.GetWindowHandle(this);
        var offset = new System.Drawing.Point();
        if (!ClientToScreen(hwnd, ref offset)) return;
        int left = offset.X - AppWindow.Position.X, top = offset.Y - AppWindow.Position.Y;
        int diameter = (int)Math.Round(40 * scale);
        var region = (left, top, size.Width, size.Height, diameter);
        if (lastRegion == region || size.Width <= 0 || size.Height <= 0) return;
        var mask = CreateRoundRectRgn(left, top, left + size.Width + 1, top + size.Height + 1, diameter, diameter);
        if (mask == 0) return;
        // SetWindowRgn takes ownership on success.
        if (SetWindowRgn(hwnd, mask, true) == 0)
            DeleteObject(mask);
        else lastRegion = region;
    }

    private static Grid DirectIcon(uint color)
    {
        var ink = Brush(color);
        return new Grid
        {
            Width = 16, Height = 16, VerticalAlignment = VerticalAlignment.Center,
            Children = {
                new Polyline { Stroke = ink, StrokeThickness = 1.5, Points = new PointCollection {
                    new(1, 8), new(11, 8), new(6, 3), new(11, 8), new(6, 13) } },
                new Line { X1 = 14, X2 = 14, Y1 = 2, Y2 = 14, Stroke = ink, StrokeThickness = 1.5 }
            }
        };
    }

    private static FontIcon Symbol(string glyph, double size = 15, uint color = Muted) =>
        new() { Glyph = glyph, FontSize = size, Foreground = Brush(color) };

    private static StackPanel Horizontal(double gap, params UIElement[] elements)
    {
        var line = new StackPanel { Orientation = Orientation.Horizontal, Spacing = gap,
            VerticalAlignment = VerticalAlignment.Center };
        foreach (var element in elements) line.Children.Add(element);
        return line;
    }

    private static Button Commit(string title, Action action, bool destructive = false)
    {
        var text = Text(title, 14, 0x1c1a26);
        text.FontWeight = Semibold;
        text.HorizontalAlignment = HorizontalAlignment.Center;
        var button = ButtonFor(text, title, action);
        button.MinHeight = button.Height = 38;
        button.Background = Brush(destructive ? Danger : Relay);
        button.Resources["ButtonBackgroundPointerOver"] = Brush(destructive ? 0xffb0b8u : 0xc3bfffu);
        button.Resources["ButtonBackgroundPressed"] = Brush(destructive ? 0xe87c88u : 0x958ee8u);
        button.Resources["ButtonBackgroundDisabled"] = Brush(0x36344e);
        button.IsEnabledChanged += (_, _) => text.Foreground = Brush(button.IsEnabled ? 0x1c1a26 : Muted);
        return button;
    }

    private static TextBox Input(string placeholder, bool search)
    {
        var field = new TextBox
        {
            PlaceholderText = placeholder, PlaceholderForeground = Brush(0x92929f), FontSize = 14, Foreground = Brush(Ink),
            CornerRadius = new(10), Height = search ? 38 : 36,
            Padding = new(search ? 33 : 10, search ? 7 : 6, 7, 0), VerticalContentAlignment = VerticalAlignment.Center,
            BorderThickness = new(1), Background = Brush(0x14151a), BorderBrush = Brush(0x292a30)
        };
        field.Resources["TextControlBackgroundFocused"] = Brush(0x14151a);
        field.Resources["TextControlForegroundFocused"] = Brush(Ink);
        field.Resources["TextControlBorderBrushFocused"] = Brush(Relay);
        field.Resources["TextControlBackgroundPointerOver"] = Brush(0x181920);
        field.Resources["TextControlBorderBrushPointerOver"] = Brush(0x50515c);
        field.Resources["TextControlForegroundPointerOver"] = Brush(Ink);
        field.Resources["TextControlButtonForeground"] = Brush(Muted);
        field.Resources["TextControlButtonForegroundPointerOver"] = Brush(Ink);
        return field;
    }

    private static Grid SearchBox(TextBox field)
    {
        var glass = Symbol("\uE721", 14);
        glass.HorizontalAlignment = HorizontalAlignment.Left;
        glass.Margin = new(11, 0, 0, 0);
        glass.IsHitTestVisible = false;
        return new Grid { Children = { field, glass } };
    }

    private static Border Divider() => new() { Height = 1, Margin = new(0, 4, 0, 4), Background = Brush(0x35363e) };

    private static Button Link(string label, Action click, uint color = Relay)
    {
        var button = ButtonFor(Text(label, 14, color), label, click);
        button.HorizontalContentAlignment = HorizontalAlignment.Center;
        button.MinHeight = 32;
        return button;
    }

    private static Grid OptionContent(UIElement icon, string title, string detail)
    {
        var value = Text(detail, 12, Muted);
        value.MaxWidth = 158;
        return OptionContent(icon, title, Horizontal(8, value, Symbol("\uE76C", 11)));
    }

    private static Grid OptionContent(UIElement icon, string title, FrameworkElement side)
    {
        var grid = new Grid { ColumnSpacing = 8 };
        grid.ColumnDefinitions.Add(new() { Width = new(19) });
        grid.ColumnDefinitions.Add(new());
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        var label = Text(title);
        Grid.SetColumn(label, 1);
        grid.Children.Add(icon);
        grid.Children.Add(label);
        Grid.SetColumn(side, 2);
        grid.Children.Add(side);
        return grid;
    }

    private static Button Option(string glyph, string title, string detail, Action click) =>
        ButtonFor(OptionContent(Symbol(glyph), title, detail), $"{title} {detail}".TrimEnd(), click);

    private static UIElement MatchIcon(string kind, string title)
    {
        if (kind == "Apps") title = System.IO.Path.GetFileNameWithoutExtension(title);
        if (kind is "Services" or "Apps" && title is "ChatGPT" or "Claude" or "Discord" or "Gemini" or "Telegram" or "YouTube")
            return new Image { Width = 19, Height = 19,
                Source = new BitmapImage(new Uri($"ms-appx:///Assets/app-{title.ToLowerInvariant()}.png")) };
        return Symbol(kind switch { "CLI" => "\uE756", "IP" => "\uE968", "Apps" => "\uE71D", _ => "\uE774" }, 17);
    }

    private Button RuleRow(Rule rule)
    {
        var detail = rule.Blocked ? "Blocked" : data.Label(rule.Destination);
        var name = Text(rule.Name);
        var destination = Text(detail, 13, rule.Blocked ? Danger : Ink);
        var mark = rule.Direct ? DirectIcon(Ink) : rule.Blocked ? Symbol("\uE7BA", 14, Danger)
            : (UIElement?)Flag(data.Find(rule.Destination)) ?? Symbol("\uE774", 14, Relay);
        var target = Horizontal(5, mark, destination);
        var line = new Line { X2 = 1, Stretch = Stretch.Fill, Stroke = Brush(rule.Blocked ? Danger : 0x504e63),
            StrokeThickness = 1, Height = 1, Margin = new(0, 0, 4, 0), VerticalAlignment = VerticalAlignment.Center };
        if (rule.Direct) line.StrokeDashArray = new DoubleCollection { 3, 3 };
        var dot = new Ellipse { Width = 6, Height = 6, HorizontalAlignment = HorizontalAlignment.Right,
            Stroke = Brush(rule.Direct ? Muted : rule.Blocked ? Danger : Relay),
            Fill = rule.Direct ? null : Brush(rule.Blocked ? Danger : Relay) };
        var link = new Grid { MinWidth = 18, Children = { line, dot } };
        var grid = new Grid { ColumnSpacing = 8 };
        grid.ColumnDefinitions.Add(new() { Width = new(19) });
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new());
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        grid.Children.Add(MatchIcon(rule.Kind, rule.Title));
        name.Measure(new Windows.Foundation.Size(1000, 36));
        target.Measure(new Windows.Foundation.Size(1000, 36));
        if (name.DesiredSize.Width + target.DesiredSize.Width > 239)
        {
            name.MaxWidth = 270;
            destination.MaxWidth = 244;
            var stacked = new StackPanel { Spacing = 2, Children = { name, target } };
            Grid.SetColumn(stacked, 1);
            Grid.SetColumnSpan(stacked, 3);
            grid.Children.Add(stacked);
        }
        else
        {
            Grid.SetColumn(name, 1);
            Grid.SetColumn(link, 2);
            Grid.SetColumn(target, 3);
            grid.Children.Add(name);
            grid.Children.Add(link);
            grid.Children.Add(target);
        }
        var row = ButtonFor(grid, $"{rule.Name} {detail}", () => Edit(rule));
        row.Height = 48;
        ToolTipService.SetToolTip(row, $"{rule.Value} → {detail}");
        return row;
    }
}
