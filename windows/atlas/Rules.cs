using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Windows.System;

namespace Atlas;

internal sealed partial class AtlasWindow
{
    private void Confirm(string title, string detail, string verb, Action apply, Action cancel, string warning = "")
    {
        var body = Sheet(title, cancel);
        body.Children.Add(Hint(detail));
        if (!string.IsNullOrEmpty(warning))
        {
            var note = Hint(warning);
            note.Foreground = Brush(Danger);
            body.Children.Add(note);
        }
        body.Children.Add(Commit(verb, apply, verb is "Delete" or "Remove"));
        body.Children.Add(Link("Cancel", cancel));
    }

    private static TextBox Field(StackPanel body, string label, string value, string placeholder, Button? accessory = null)
    {
        var input = Input(placeholder, false);
        input.MaxLength = 80;
        input.Text = value;
        AutomationProperties.SetName(input, label);
        body.Children.Add(new StackPanel
        {
            Spacing = 5, Margin = new(0, 7, 0, 0),
            Children = { Text(label, 12, Muted), accessory == null ? input : Pair(input, accessory) }
        });
        return input;
    }

    private void EditGroup(string group)
    {
        var revision = data.Revision;
        var members = data.Rules.Where(r => r.Section == group).ToArray();
        var summary = string.Join("\n", members.Select(r => r.Name));
        string name = group;
        void Render()
        {
            var body = Sheet("Edit group", Home);
            var field = Field(body, "Group name", name, group);
            void Apply(Request request, string title, string verb) =>
                Confirm(title, summary, verb, () => Change(request with
                    { PreviousSection = group, Revision = revision }, Home), Render);
            var rename = Commit("Rename group", () =>
                Apply(new("section", Section: name), $"Rename to {name}?", "Rename"));
            rename.Margin = new(0, 7, 0, 0);
            rename.IsEnabled = name.Length > 0 && name != group;
            field.TextChanged += (_, _) =>
            {
                name = field.Text.Trim();
                rename.IsEnabled = name.Length > 0 && name != group;
            };
            body.Children.Add(rename);
            body.Children.Add(Divider());
            body.Children.Add(Option("\uE8AB", "Change destination", $"{members.Length} rules", () =>
                Pick(members[0].Destination, target => Apply(new Request("sectionTarget").WithTarget(target),
                    $"Route group to {data.Label(target)}?", "Apply to group"), Render)));
            body.Children.Add(Link("Ungroup rules…", () =>
                Apply(new("section"), $"Ungroup {group}?", "Ungroup")));
            body.Children.Add(Hint(summary));
        }
        Render();
    }

    private void Edit(Rule original, string kind = "")
    {
        var revision = data.Revision;
        var key = kind == "" ? original.Key : "";
        var match = original;
        var name = original.Alias;
        var section = original.Section;
        Target? target = original.Destination;
        bool chosen = original.Direct || target != null;
        void Render()
        {
            Button? domainsButton = null;
            if (match.Category == "Preset")
            {
                domainsButton = Link("Domains", () => Perform(async () =>
                {
                    var token = generation;
                    var catalog = await router.Read<Dictionary<string, string[]?>>(new("catalog"));
                    if (!StillHere(token)) return;
                    var domains = catalog.GetValueOrDefault(match.Key) ?? [];
                    var text = Hint(domains.Length == 0 ? "No domains available" : string.Join("\n", domains));
                    text.IsTextSelectionEnabled = true;
                    Sheet("Service domains", Render).Children.Add(text);
                }, "Loading…"));
            }
            var body = Sheet(key == "" ? "New rule" : "Edit rule", Home, domainsButton);
            var alias = Field(body, "Rule name", name, match.Title);
            alias.TextChanged += (_, _) => name = alias.Text;
            var folder = IconButton("\uE8B7", "Choose existing group", () => { });
            folder.Height = 36;
            var group = Field(body, "Group", section, "Ungrouped", folder);
            group.TextChanged += (_, _) => section = group.Text;
            var menu = new MenuFlyout();
            foreach (var item in data.Groups.Prepend(""))
            {
                var option = new MenuFlyoutItem { Text = item == "" ? "Ungrouped" : item };
                option.Click += (_, _) => group.Text = item;
                menu.Items.Add(option);
            }
            folder.Flyout = menu;
            var changeMatch = Option("\uE774", "Match", match.Title, () =>
                Matches(match, (next, category) =>
                {
                    if (next.Key != key && data.Rules.Any(r => r.Key == next.Key))
                        throw new InvalidOperationException("This match already has a rule.");
                    match = next;
                    kind = category;
                    Render();
                }, Render));
            ToolTipService.SetToolTip(changeMatch, match.Value);
            changeMatch.Margin = new(0, 7, 0, 0);
            body.Children.Add(changeMatch);
            var destination = chosen ? data.Label(target) : "Choose…";
            var symbol = (UIElement?)Flag(data.Find(target)) ?? (chosen && target == null ? (UIElement)DirectIcon(Muted) : Symbol("\uE707"));
            body.Children.Add(ButtonFor(OptionContent(symbol, "Destination", destination), $"Destination {destination}", () =>
                Pick(target, next => { target = next; chosen = true; Render(); }, Render, hasSelection: chosen)));
            if (target != null && data.Find(target) == null) body.Children.Add(Hint("Server unavailable. Matching traffic is blocked."));
            var save = Commit(key == "" ? "Add rule" : "Save changes", () =>
                Change(new Request("save", key, kind, match.Value, name.Trim(), section.Trim(),
                    Revision: revision).WithTarget(target), () => { folded.Remove(section.Trim()); Home(); }));
            save.Margin = new(0, 7, 0, 0);
            save.IsEnabled = chosen;
            body.Children.Add(save);
            if (key != "") body.Children.Add(Link("Delete rule…", () =>
                Confirm("Delete rule?", original.Name, "Delete", () =>
                    Change(new("delete", Key: key, Revision: revision), Home), Render), Danger));
        }
        Render();
    }

    private sealed record Choice(string Name, string Value, string Kind, string Detail);

    private void Matches(Rule? current, Action<Rule, string> choose, Action previous)
    {
        string[] kinds = ["Services", "Apps", "CLI", "IP"];
        var body = Sheet(current == null ? "Add rule" : "Change match", previous);
        var tabs = new ContentControl { HorizontalContentAlignment = HorizontalAlignment.Stretch };
        var search = Search("");
        var manual = new ContentControl { HorizontalContentAlignment = HorizontalAlignment.Stretch };
        var items = new StackPanel();
        var list = new ScrollViewer
        {
            Height = 265, Content = items, HorizontalContentAlignment = HorizontalAlignment.Stretch
        };
        var empty = Hint("");
        body.Children.Add(tabs);
        body.Children.Add(SearchBox(search));
        body.Children.Add(manual);
        body.Children.Add(list);
        body.Children.Add(empty);
        var kind = "";
        Choice[] choices = [];
        void Select(string category, string value) => Perform(async () =>
        {
            var token = generation;
            var rule = await router.Read<Rule>(new("validate", Kind: category, Value: value));
            if (StillHere(token)) choose(rule, category);
        }, "Checking match…");
        // A PATH search can return thousands of executables. Create rows
        // in batches as the user approaches the end of the visible results.
        Choice[] filtered = [];
        void More()
        {
            foreach (var choice in filtered.Skip(items.Children.Count).Take(20))
            {
                var key = choice.Kind == "Preset" ? choice.Value : "process:" + choice.Value;
                var rule = data.Rules.Find(r => r.Key == key);
                var route = rule == null ? "" : rule.Blocked ? "Blocked" : data.Label(rule.Destination);
                var content = OptionContent(MatchIcon(kind, choice.Name), choice.Name, route);
                var row = ButtonFor(content, $"{choice.Name} {route}".TrimEnd(), () => Select(choice.Kind, choice.Value));
                if (choice.Value != choice.Name) ToolTipService.SetToolTip(row, choice.Value);
                items.Children.Add(row);
            }
        }
        list.ViewChanged += (_, _) =>
        {
            if (list.ScrollableHeight - list.VerticalOffset < 100 && items.Children.Count < filtered.Length) More();
        };
        void Filter()
        {
            var query = search.Text.Trim();
            var terms = query.Split([' ', '-', '\t'], StringSplitOptions.RemoveEmptyEntries);
            filtered = choices.Where(c => terms.All(word => c.Name.Contains(word, StringComparison.OrdinalIgnoreCase) ||
                c.Detail.Contains(word, StringComparison.OrdinalIgnoreCase))).ToArray();
            list.ChangeView(null, 0, null, true);
            items.Children.Clear();
            More();
            list.Visibility = kind == "IP" || filtered.Length == 0 ? Visibility.Collapsed : Visibility.Visible;
            empty.Text = kind == "IP" ? "Enter an address or CIDR range, then press Enter." : "No matches";
            bool literal = query.Length > 0 && (kind != "Services" || query.Contains('.'));
            empty.Visibility = filtered.Length == 0 && !literal ? Visibility.Visible : Visibility.Collapsed;
            manual.Content = kind == "IP" ? Commit("Use address", () => Select(kind, query)) : !literal ? null : Row("\uE710", query, kind == "Services" ? "Use domain" : "Use match",
                () => Select(kind, query));
            if (manual.Content is Button submit) submit.IsEnabled = query.Length > 0;
            manual.Visibility = manual.Content == null ? Visibility.Collapsed : Visibility.Visible;
        }
        void Switch(int index)
        {
            tabs.Content = Tabs(kinds, index, Switch);
            kind = kinds[index];
            choices = [];
            search.PlaceholderText = index switch
            {
                0 => "Search services or paste a URL",
                1 => "Search installed apps",
                2 => "Search commands or paths",
                _ => "IP address or subnet"
            };
            AutomationProperties.SetName(search, search.PlaceholderText);
            search.Text = current?.Kind == kind && current.Category != "Preset" ? current.Value : "";
            Filter();
            search.Focus(FocusState.Programmatic);
            if (kind == "IP") return;
            Load(kind, generation);
        }
        async void Load(string tab, long token)
        {
            try
            {
                Choice[] found;
                if (tab == "Services")
                {
                    var catalog = await router.Read<Dictionary<string, string[]?>>(new("catalog"));
                    found = catalog.OrderBy(e => e.Key).Select(e => new Choice(e.Key, e.Key, "Preset",
                        string.Join(", ", e.Value ?? []))).ToArray();
                }
                else
                {
                    var apps = await router.Read<ProgramMatch[]>(new(tab == "Apps" ? "apps" : "commands"));
                    if (tab == "Apps" && !router.Preview) apps = await Task.Run(() => InstalledApps.Merge(apps));
                    found = apps.Select(app => new Choice(app.Name, app.Process, tab, app.Process)).ToArray();
                }
                if (!StillHere(token) || tab != kind) return;
                choices = found;
                Filter();
            }
            catch (Exception ex) { if (StillHere(token) && kind == tab) Message(ex.Message, true); }
        }
        search.TextChanged += (_, _) => Filter();
        search.KeyDown += (_, e) =>
        {
            if (e.Key != VirtualKey.Enter || search.Text.Trim().Length == 0) return;
            e.Handled = true;
            var query = search.Text.Trim();
            var exact = filtered.FirstOrDefault(c => c.Name.Equals(query, StringComparison.OrdinalIgnoreCase)
                || c.Value.Equals(query, StringComparison.OrdinalIgnoreCase));
            var selected = exact ?? (filtered.Length == 1 ? filtered[0] : null);
            if (kind == "IP" || kind == "Services" && query.Contains('.')) Select(kind, query);
            else if (selected != null) Select(selected.Kind, selected.Value);
            else if (filtered.Length == 0 && kind != "Services" && Path.IsPathFullyQualified(query)) Select(kind, query);
        };
        Switch(Math.Max(0, Array.IndexOf(kinds, current?.Kind)));
    }
}
