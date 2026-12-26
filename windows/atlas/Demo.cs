using System.Text.Json;

namespace Atlas;

// Demo changes stay in this process and never launch the CLI.
internal sealed class Demo
{
    private readonly Snapshot state;
    private readonly Dictionary<string, string[]> domains = new()
    {
        ["GitHub"] = ["github.com", "githubusercontent.com"], ["YouTube"] = ["youtube.com", "googlevideo.com"],
        ["Telegram"] = ["telegram.org", "t.me"], ["Discord"] = ["discord.com"]
    };

    public Demo()
    {
        using var stream = typeof(Demo).Assembly.GetManifestResourceStream("demo.json")!;
        state = JsonSerializer.Deserialize<Snapshot>(stream)!;
        state.Connected = true;
    }

    private static Rule Match(Request q)
    {
        string prefix = q.Kind switch { "IP" => "ip:", "Preset" => "", "Services" => "domain:", _ => "process:" };
        return new(prefix + q.Value, q.Value, q.Kind == "Preset" ? "Services" : q.Kind, q.Value);
    }

    public object? Run(Request q)
    {
        var rules = state.Rules;
        void Refresh(Func<Subscription, bool> match)
        {
            for (int i = 0; i < state.Subscriptions.Length; ++i)
                if (match(state.Subscriptions[i]))
                    state.Subscriptions[i] = state.Subscriptions[i] with { Updated = "Just now", Failed = false };
        }
        switch (q.Action)
        {
            case "state":
                state.Icon = state.Connected ? "on" : "off";
                state.Note = !state.Connected ? "Disconnected" : state.Tun ? $"{rules.Count} rules live" : "Proxy only · Rules paused";
                return state;
            case "power": state.Connected = !state.Connected; break;
            case "mode": state.Tun = q.Enabled; break;
            case "experimental":
                state.Experimental = q.Enabled;
                if (!state.Experimental) state.Auto = false;
                break;
            case "auto": state.Auto = q.Enabled; break;
            case "catalog": return domains;
            case "apps": return new[] { new ProgramMatch("Telegram", "telegram.exe"), new ProgramMatch("Edge", "msedge.exe") };
            case "commands": return new[] { new ProgramMatch("curl", @"C:\Windows\System32\curl.exe") };
            case "validate": return Match(q);
            case "delete": rules.RemoveAll(r => r.Key == q.Key); break;
            case "save":
                var rule = q.Kind == "" ? rules.Single(r => r.Key == q.Key) : Match(q);
                rules.RemoveAll(r => r.Key == q.Key);
                rules.Add(rule with { Alias = q.Alias, Section = q.Section, Group = q.Group, Server = q.Name, Direct = q.Direct });
                break;
            case "section":
            case "sectionTarget":
                for (int i = 0; i < rules.Count; i++)
                    if (rules[i].Section == q.PreviousSection)
                        rules[i] = q.Action == "section" ? rules[i] with { Section = q.Section } :
                            rules[i] with { Group = q.Group, Server = q.Name, Direct = q.Direct };
                break;
            case "default": state.Default = "direct"; break;
            case "fastest":
            case "select":
                state.Default = "proxy";
                state.Current = q.Action == "fastest" ? state.Servers[0].Id : new(q.Group, q.Name);
                for (int i = 0; i < state.Servers.Length; i++)
                {
                    var item = state.Servers[i];
                    state.Servers[i] = item with { Recent = item.Id == state.Current ? 0 : item.Recent < 0 ? -1 : item.Recent + 1 };
                }
                break;
            case "favorite":
                int index = Array.FindIndex(state.Servers, s => s.Id == new Target(q.Group, q.Name));
                state.Servers[index] = state.Servers[index] with { Saved = q.Enabled };
                break;
            case "ping": break;
            case "subAdd":
                var name = string.IsNullOrEmpty(q.Name) ? new Uri(q.Value).Host : q.Name;
                if (state.Subscriptions.Any(s => string.Equals(name, s.Name, StringComparison.OrdinalIgnoreCase)))
                    throw new InvalidOperationException("Choose another subscription name.");
                state.Subscriptions = [.. state.Subscriptions, new(name, 1, "just now")];
                var server = new Server(name, "Paris", "Paris", "France", "", Flag: "🇫🇷");
                state.Servers = [.. state.Servers, server];
                if (state.Current.Name == "") state.Current = server.Id;
                break;
            case "subUpdate":
                Refresh(sub => sub.Name == q.Name);
                break;
            case "subUpdateAll":
                Refresh(_ => true);
                break;
            case "subRemove":
                state.Subscriptions = state.Subscriptions.Where(sub => sub.Name != q.Name).ToArray();
                state.Servers = state.Servers.Where(s => s.Group != q.Name).ToArray();
                if (state.Current.Group == q.Name) { state.Current = new("", ""); state.Auto = false; }
                for (int i = 0; i < rules.Count; ++i)
                    if (rules[i].Group == q.Name) rules[i] = rules[i] with { Blocked = true };
                break;
            default: throw new InvalidOperationException("Open the live panel for this action.");
        }
        return null;
    }
}
