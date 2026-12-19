using System.Diagnostics;
using System.Text;
using System.Text.Json;
using Microsoft.Win32;

namespace Atlas;

internal sealed class Router : IDisposable
{
    public readonly string Directory;
    private readonly string cli;
    private readonly Demo? demo;
    private readonly SemaphoreSlim pipe = new(1, 1);
    private Process? bridge, worker;
    private EventWaitHandle? stop;
    private bool? mode;
    public bool Preview => demo != null;
    public bool OwnsWorker => worker is { HasExited: false };
    public bool RestartRequired { get; private set; }
    private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
    private const string LoginName = "Proxy Router Atlas";

    public Router(string exe, string directory, bool preview)
    {
        cli = exe;
        Directory = directory;
        if (preview) demo = new();
    }

    public bool Login => !Preview && Registry.GetValue(@"HKEY_CURRENT_USER\" + RunKey, LoginName, null) is string;
    public void SetLogin(bool enabled)
    {
        if (Preview) return;
        using var key = Registry.CurrentUser.CreateSubKey(RunKey);
        if (enabled)
        {
            var command = $"\"{cli}\" --dir \"{Path.TrimEndingDirectorySeparator(Directory)}\" tray";
            if (command.Length > 260) throw new InvalidOperationException("The startup command exceeds the Windows Run key limit.");
            key.SetValue(LoginName, command);
        }
        else key.DeleteValue(LoginName, false);
    }

    private ProcessStartInfo Command(params string[] args)
    {
        var start = new ProcessStartInfo(cli) { WorkingDirectory = Path.GetDirectoryName(cli)!, CreateNoWindow = true };
        foreach (var arg in new[] { "--dir", Directory }.Concat(args)) start.ArgumentList.Add(arg);
        return start;
    }

    private Process Connect()
    {
        var start = Command("panel", "bridge");
        start.RedirectStandardInput = start.RedirectStandardOutput = start.RedirectStandardError = true;
        start.StandardInputEncoding = new UTF8Encoding(false);
        start.StandardOutputEncoding = Encoding.UTF8;
        var child = Process.Start(start) ?? throw new IOException("Unable to start the Atlas bridge.");
        child.BeginErrorReadLine();
        return child;
    }

    // One request and one reply per line. A broken pipe is discarded, never
    // replayed, since the backend may already have committed a mutation.
    public async Task<T> Read<T>(Request request)
    {
        if (demo != null) return (T)demo.Run(request)!;
        await pipe.WaitAsync();
        try
        {
            bridge ??= Connect();
            await bridge.StandardInput.WriteLineAsync(JsonSerializer.Serialize(request));
            var line = await bridge.StandardOutput.ReadLineAsync() ?? throw new IOException("Atlas bridge closed. Check the CLI version.");
            using var doc = JsonDocument.Parse(line);
            var result = doc.RootElement;
            if (result.ValueKind == JsonValueKind.Object && result.TryGetProperty("Error", out var error))
                throw new InvalidOperationException(error.GetString());
            return result.Deserialize<T>()!;
        }
        catch (Exception ex) when (ex is IOException or JsonException)
        {
            bridge?.Dispose();
            bridge = null;
            throw;
        }
        finally { pipe.Release(); }
    }

    public async Task<Snapshot> Refresh()
    {
        var snapshot = await Read<Snapshot>(new("state"));
        if (!snapshot.Connected && mode.HasValue) snapshot.Tun = mode.Value;
        if (worker is { HasExited: true })
        {
            var exit = worker.ExitCode;
            ReleaseWorker();
            if (exit != 0) throw new InvalidOperationException("Routing stopped unexpectedly. Open Settings → Files and logs → Service log.");
        }
        return snapshot;
    }

    public async Task Change(Request request, Snapshot state)
    {
        if (!Preview && request.Action is "power" or "mode" or "restart")
        {
            if (state.Connected && !OwnsWorker)
                throw new InvalidOperationException("Stop the routing session in its terminal first.");
            bool running = OwnsWorker;
            bool tunnel = request.Action == "mode" ? request.Enabled : mode ?? state.Tun;
            bool start = request.Action == "restart" || (request.Action == "power" ? !running : running);
            if (start && tunnel && !File.Exists(Path.Combine(Path.GetDirectoryName(cli)!, "wintun.dll"))
                && !File.Exists(Path.Combine(Environment.SystemDirectory, "wintun.dll")))
                throw new FileNotFoundException("All traffic requires wintun.dll beside proxy-router.exe.");
            if (running) await Stop();
            if (request.Action == "mode") mode = request.Enabled;
            if (start) Start(tunnel);
            return;
        }
        await Read<object?>(request);
        if (request.Action == "update") RestartRequired = true;
    }

    private void Start(bool tunnel)
    {
        var name = @"Local\ProxyRouter.Stop." + Guid.NewGuid().ToString("N");
        stop = new EventWaitHandle(false, EventResetMode.ManualReset, name);
        var start = Command("panel", "worker", name, "--parent", Environment.ProcessId.ToString());
        if (tunnel)
        {
            start.ArgumentList.Add("--tun");
            start.UseShellExecute = true;
            start.Verb = "runas";
            start.WindowStyle = ProcessWindowStyle.Hidden;
        }
        try { worker = Process.Start(start) ?? throw new IOException("Could not start routing."); }
        catch { ReleaseWorker(); throw; }
    }

    private async Task Stop()
    {
        stop!.Set();
        await worker!.WaitForExitAsync().WaitAsync(TimeSpan.FromSeconds(20));
        ReleaseWorker();
    }

    private void ReleaseWorker()
    {
        worker?.Dispose();
        worker = null;
        stop?.Dispose();
        stop = null;
    }

    public void Dispose()
    {
        stop?.Set();
        ReleaseWorker();
        if (bridge != null)
        {
            try { bridge.StandardInput.Close(); }
            catch (IOException) { /* Bridge already exited. */ }
            bridge.Dispose();
        }
    }
}
