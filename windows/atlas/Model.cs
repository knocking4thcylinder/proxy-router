using System.Text.Json;

namespace Atlas;

internal sealed record Target(string Group, string Name);
internal sealed record Server(string Group, string Name, string Label, string Country, string Latency,
    bool Saved = false, int Recent = -1, string Flag = "")
{
    public Target Id => new(Group, Name);
    public bool Matches(string query) => query.Split(' ', StringSplitOptions.RemoveEmptyEntries)
        .All(word => $"{Name} {Label} {Group} {Country}".Contains(word, StringComparison.OrdinalIgnoreCase));
}

// Display data only. The subscription link never leaves the CLI config.
internal sealed record Subscription(string Name = "", int Servers = 0, string Updated = "", bool Failed = false,
    string Usage = "", double Fraction = 0, string Expires = "", string Warning = "", bool Limited = false);

internal sealed record Rule(string Key, string Title, string Kind, string Value,
    string Section = "", string Alias = "", string Group = "", string Server = "",
    bool Direct = false, bool Blocked = false)
{
    public string Name => string.IsNullOrWhiteSpace(Alias) ? Title : Alias;
    public Target? Destination => Direct || Server.Length == 0 ? null : new(Group, Server);
    public string Category => Kind == "Services" && !Key.StartsWith("domain:", StringComparison.Ordinal) ? "Preset" : Kind;
}

internal sealed record ProgramMatch(string Name, string Process);

internal sealed class Snapshot
{
    // A bridge that omits or nulls the array must not break Settings.
    private Subscription[] subscriptions = [];
    public Target Current { get; set; } = new("", "");
    public Server[] Servers { get; set; } = [];
    public Subscription[] Subscriptions { get => subscriptions; set => subscriptions = value ?? []; }
    public List<Rule> Rules { get; init; } = [];
    public Dictionary<string, string> Addresses { get; init; } = [];
    public long UpdateSeconds { get; init; }
    public bool Tun { get; set; }
    public bool Connected { get; set; }
    public string Default { get; set; } = "proxy";
    public string Icon { get; set; } = "off";
    public string Note { get; set; } = "";
    public string ProxyError { get; init; } = "";
    public string Problem { get; init; } = "";
    public string Revision { get; init; } = "";
    public bool Auto { get; set; }
    public bool Experimental { get; set; }
    public Target? Route => Default == "direct" ? null : Current;
    public Server? Find(Target? id) => Servers.FirstOrDefault(s => s.Id == id);
    public string Label(Target? id) => id is null ? "Direct" :
        id.Name.Length == 0 ? "Choose server" : Find(id)?.Label ?? id.Name;
    public IEnumerable<string> Groups => Rules.Select(r => r.Section).Where(s => s != "").Distinct().Order();
}

internal sealed record Request(string Action, string Key = "", string Kind = "", string Value = "",
    string Alias = "", string Section = "", string PreviousSection = "", string Revision = "",
    bool Direct = false, string Group = "", string Name = "", bool Enabled = false)
{
    public Request WithTarget(Target? target) => this with
    {
        Direct = target is null, Group = target?.Group ?? "", Name = target?.Name ?? ""
    };
}
