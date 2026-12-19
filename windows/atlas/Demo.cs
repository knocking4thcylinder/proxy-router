using System.Text.Json;

namespace Atlas;

internal sealed record Target(string Group, string Name);
internal sealed record Server(string Group, string Name, string Label, string Country, string Latency)
{
    public Target Id => new(Group, Name);
    public bool Matches(string query) => query.Split(' ', StringSplitOptions.RemoveEmptyEntries)
        .All(word => $"{Label} {Group} {Country}".Contains(word, StringComparison.OrdinalIgnoreCase));
}

internal sealed record Rule(string Title, string Kind, string Section = "", string Alias = "",
    string Group = "", string Server = "", bool Direct = false)
{
    public string Name => string.IsNullOrWhiteSpace(Alias) ? Title : Alias;
    public Target? Destination => Direct ? null : new(Group, Server);
}

internal sealed class Demo
{
    public required Target Current { get; set; }
    public required Server[] Servers { get; init; }
    public required List<Rule> Rules { get; init; }
    public required Dictionary<string, string> Addresses { get; init; }
    public required bool Tun { get; set; }
    public bool Connected { get; set; } = true;
    public bool Direct { get; set; }
    public bool Auto { get; set; }
    public Target? Route => Direct ? null : Current;

    public static Demo Load()
    {
        using var stream = typeof(Demo).Assembly.GetManifestResourceStream("demo.json")!;
        return JsonSerializer.Deserialize<Demo>(stream)!;
    }
}
