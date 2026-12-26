using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace Atlas;

internal sealed partial class AtlasWindow
{
    private Button SubscriptionsRow()
    {
        var total = data.Subscriptions.Length;
        var failed = data.Subscriptions.Count(sub => sub.Failed);
        var detail = Horizontal(6, Text(total == 0 ? "Add" : total.ToString(), 12, Muted));
        if (failed > 0) detail.Children.Add(Text($"· {failed} failed", 12, Danger));
        detail.Children.Add(Symbol("\uE76C", 11));
        return ButtonFor(OptionContent(Symbol("\uE81E"), "Subscriptions", detail), "Subscriptions", Subscriptions);
    }

    private void Subscriptions()
    {
        var body = Sheet("Subscriptions", Settings, data.Subscriptions.Length == 0 ? null : UpdateAll());
        var list = new StackPanel { Spacing = 5 };
        body.Children.Add(new ScrollViewer { Content = list, MaxHeight = 340,
            HorizontalContentAlignment = HorizontalAlignment.Stretch, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        if (data.Subscriptions.Length == 0) list.Children.Add(EmptySubscriptions());
        for (int i = 0; i < data.Subscriptions.Length; ++i)
        {
            if (i > 0) list.Children.Add(Divider());
            list.Children.Add(SubscriptionRow(data.Subscriptions[i]));
        }
        var add = Commit("Add subscription", AddSubscription);
        add.Margin = new(0, 10, 0, 0);
        body.Children.Add(add);
    }

    private Button UpdateAll()
    {
        var button = ButtonFor(Text("Update all", 13, Relay), "Update all subscriptions",
            () => Change(new("subUpdateAll"), Subscriptions, "Updating subscriptions…"));
        button.MinHeight = button.Height = 32;
        button.Padding = new(6, 0, 6, 0);
        return button;
    }

    private FrameworkElement SubscriptionRow(Subscription sub)
    {
        var mark = new Border
        {
            Width = 34, Height = 34, CornerRadius = new(11), VerticalAlignment = VerticalAlignment.Center,
            Background = new SolidColorBrush(Color.FromArgb(33, 183, 178, 255)), Child = Symbol("\uE71B", 17, Relay)
        };
        var name = Text(sub.Name, 14);
        name.FontWeight = Semibold;
        var count = sub.Servers == 1 ? "1 server" : $"{sub.Servers} servers";
        var updated = sub.Updated;
        if (updated.Length == 0 || updated == "never") updated = "Never updated";
        else updated = char.ToUpperInvariant(updated[0]) + updated[1..];
        var state = sub.Failed ? Text("Update failed", 11, Danger) : Text(updated, 11, Muted);
        var label = new StackPanel { Spacing = 2, VerticalAlignment = VerticalAlignment.Center,
            Children = { name, Horizontal(0, Text($"{count} · ", 11, Muted), state) } };
        var update = IconButton("\uE72C", $"Update {sub.Name}",
            () => Change(new("subUpdate", Name: sub.Name), Subscriptions, $"Updating {sub.Name}…"));
        var remove = IconButton("\uE74D", $"Remove {sub.Name}", () => Remove(sub));
        var grid = new Grid { ColumnSpacing = 4 };
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new());
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        Grid.SetColumn(label, 1);
        Grid.SetColumn(update, 2);
        Grid.SetColumn(remove, 3);
        grid.Children.Add(mark);
        grid.Children.Add(label);
        grid.Children.Add(update);
        grid.Children.Add(remove);
        var block = new StackPanel { Spacing = 6, Margin = new(0, 4, 0, 4), Children = { grid } };
        if (Usage(sub) is { } usage) block.Children.Add(usage);
        return block;
    }

    private static FrameworkElement? Usage(Subscription sub)
    {
        if (string.IsNullOrEmpty(sub.Usage) && string.IsNullOrEmpty(sub.Expires)) return null;
        var line = new Grid();
        line.ColumnDefinitions.Add(new());
        line.ColumnDefinitions.Add(new() { Width = GridLength.Auto });
        var expiry = Text(sub.Expires.Length == 0 ? "" : "Expires " + sub.Expires, 11, Muted);
        Grid.SetColumn(expiry, 1);
        line.Children.Add(Text(sub.Usage, 11, Muted));
        line.Children.Add(expiry);
        if (!sub.Limited) return line;
        var track = new Border { Height = 4, Margin = new(0, 7, 0, 0), CornerRadius = new(2), Background = Brush(0x2c2c35) };
        if (double.IsFinite(sub.Fraction) && sub.Fraction > 0)
        {
            double fraction = Math.Clamp(sub.Fraction, 0, 1);
            var fill = new Grid();
            fill.ColumnDefinitions.Add(new() { Width = new(fraction, GridUnitType.Star) });
            fill.ColumnDefinitions.Add(new() { Width = new(1 - fraction, GridUnitType.Star) });
            fill.Children.Add(new Border { CornerRadius = new(2), Background = Brush(Relay) });
            track.Child = fill;
        }
        return new StackPanel { Children = { line, track } };
    }

    private static FrameworkElement EmptySubscriptions()
    {
        var icon = Symbol("\uE71B", 26, Relay);
        icon.HorizontalAlignment = HorizontalAlignment.Center;
        var title = Text("No subscriptions", 16);
        title.HorizontalAlignment = HorizontalAlignment.Center;
        var hint = Hint("Add an HTTPS link to load servers from your provider.");
        hint.HorizontalAlignment = HorizontalAlignment.Center;
        return new StackPanel { Spacing = 8, Margin = new(0, 26, 0, 26), Children = { icon, title, hint } };
    }

    private void AddSubscription()
    {
        var body = Sheet("Add subscription", Subscriptions);
        var url = Secret("https://…");
        AutomationProperties.SetName(url, "Subscription URL");
        var name = Input("Use the provider name", false);
        AutomationProperties.SetName(name, "Name");
        var problem = Text("", 12, Danger);
        problem.TextWrapping = TextWrapping.Wrap;
        problem.Visibility = Visibility.Collapsed;
        body.Children.Add(Labeled("Subscription URL", url));
        body.Children.Add(Labeled("Name (optional)", name));
        body.Children.Add(problem);
        body.Children.Add(Hint("Atlas loads the servers from this link. The link stays in your config folder."));
        void Fail(string text)
        {
            problem.Text = text;
            problem.Visibility = Visibility.Visible;
            url.Focus(FocusState.Programmatic);
        }
        void Submit()
        {
            var link = url.Password.Trim();
            if (!Uri.TryCreate(link, UriKind.Absolute, out var parsed) || parsed.Scheme != Uri.UriSchemeHttps || parsed.Host.Length == 0)
            {
                Fail("Enter a valid link that starts with https://");
                return;
            }
            problem.Visibility = Visibility.Collapsed;
            Change(new("subAdd", Value: link, Name: name.Text.Trim()), Subscriptions, "Adding subscription…");
        }
        url.Loaded += (_, _) => url.Focus(FocusState.Programmatic);
        foreach (var field in new Control[] { url, name })
            field.KeyDown += (_, e) =>
            {
                if (e.Key != Windows.System.VirtualKey.Enter) return;
                e.Handled = true;
                Submit();
            };
        var add = Commit("Add subscription", Submit);
        add.Margin = new(0, 9, 0, 0);
        body.Children.Add(add);
        body.Children.Add(Link("Cancel", Subscriptions));
    }

    private void Remove(Subscription sub)
    {
        var servers = sub.Servers == 1 ? "1 server" : $"{sub.Servers} servers";
        Confirm($"Remove {sub.Name}?", $"This removes {servers} from Atlas. Your plan with the provider stays active.",
            "Remove", () => Change(new("subRemove", Name: sub.Name), Subscriptions, "Removing subscription…"), Subscriptions, sub.Warning);
    }

    private static StackPanel Labeled(string label, FrameworkElement field) => new()
    {
        Spacing = 5, Margin = new(0, 7, 0, 0), Children = { Text(label, 12, Muted), field }
    };

    // Subscription links are bearer tokens. Mask the field and keep the value
    // in the request only, never in a message, tooltip or snapshot.
    private static PasswordBox Secret(string placeholder)
    {
        var field = new PasswordBox
        {
            PlaceholderText = placeholder, FontSize = 14, Foreground = Brush(Ink), CornerRadius = new(10), Height = 36,
            Padding = new(10, 6, 7, 0), VerticalContentAlignment = VerticalAlignment.Center,
            PasswordRevealMode = PasswordRevealMode.Hidden,
            BorderThickness = new(1), Background = Brush(0x14151a), BorderBrush = Brush(0x292a30)
        };
        field.Resources["PasswordBoxBackgroundFocused"] = Brush(0x14151a);
        field.Resources["PasswordBoxForegroundFocused"] = Brush(Ink);
        field.Resources["PasswordBoxBorderBrushFocused"] = Brush(Relay);
        field.Resources["PasswordBoxBackgroundPointerOver"] = Brush(0x181920);
        field.Resources["PasswordBoxBorderBrushPointerOver"] = Brush(0x50515c);
        field.Resources["PasswordBoxForegroundPointerOver"] = Brush(Ink);
        return field;
    }
}
