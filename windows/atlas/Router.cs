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
    private bool stopping;
    public Action<string>? Progress { get; set; }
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
            if (worker is { HasExited: true }) ReleaseWorker();
            bool running = OwnsWorker;
            bool tunnel = request.Action == "mode" ? request.Enabled : state.Tun;
            bool start = request.Action == "restart" || (request.Action == "power" ? !running : running);
            if (start && RestartRequired) throw new InvalidOperationException("Reopen Proxy Router to finish the update first.");
            if (start && tunnel && !File.Exists(Path.Combine(Path.GetDirectoryName(cli)!, "wintun.dll"))
                && !File.Exists(Path.Combine(Environment.SystemDirectory, "wintun.dll")))
                throw new FileNotFoundException("All traffic requires wintun.dll beside proxy-router.exe.");
            if (start)
            {
                // Surface the proxy diagnostic before UAC or stopping a working proxy.
                if (tunnel && (!running || !state.Tun)) await Read<object?>(new("checkTUN"));
                try { await Start(tunnel); }
                catch (Exception failure) when (running && worker == null)
                {
                    // A post-handoff failure can still occur while binding the new listeners.
                    try { await Start(state.Tun); }
                    catch (Exception rollback) { throw new IOException($"{failure.Message} Could not restore routing. {rollback.Message}", rollback); }
                    throw;
                }
            }
            else if (running) await Stop();
            if (request.Action == "mode") await Read<object?>(request);
            return;
        }
        if (!Preview && request.Action == "update")
        {
            if (RestartRequired) throw new InvalidOperationException("The update is already installed.");
            var channel = await Read<string>(new("channel"));
            var start = Command("update", "--password-dialog");
            if (channel.Length > 0) { start.ArgumentList.Add("--channel"); start.ArgumentList.Add(channel); }
            start.RedirectStandardOutput = start.RedirectStandardError = true;
            using var child = Process.Start(start) ?? throw new IOException("Could not start the updater.");
            var errors = child.StandardError.ReadToEndAsync();
            while (await child.StandardOutput.ReadLineAsync() is string line)
                if (line.StartsWith("Downloading ") || line.StartsWith("verifying ")) Progress?.Invoke(line);
            await child.WaitForExitAsync();
            var reason = (await errors).Trim();
            if (child.ExitCode != 0) throw new IOException(reason.Length > 0 ? reason : $"Update exited with code {child.ExitCode}.");
            RestartRequired = true;
            return;
        }
        await Read<object?>(request);
    }

    public void Relaunch(bool hidden) => Process.Start(Command(hidden ? "tray" : "panel"))?.Dispose();

    private async Task Start(bool tunnel)
    {
        if (stopping) throw new InvalidOperationException("The previous worker is still stopping.");
        var name = @"Local\ProxyRouter.Stop." + Guid.NewGuid().ToString("N");
        using var ready = new EventWaitHandle(false, EventResetMode.ManualReset, name + ".Ready");
        using var begin = new EventWaitHandle(false, EventResetMode.ManualReset, name + ".Start");
        var cancel = new EventWaitHandle(false, EventResetMode.ManualReset, name);
        var start = Command("panel", "worker", name, "--staged", "--parent", Environment.ProcessId.ToString());
        if (tunnel)
        {
            start.ArgumentList.Add("--tun");
            start.UseShellExecute = true;
            start.Verb = "runas";
            start.WindowStyle = ProcessWindowStyle.Hidden;
        }
        Process? next = null;
        try
        {
            next = Process.Start(start) ?? throw new IOException("Could not start routing.");
            var until = Environment.TickCount64 + 20000;
            while (!ready.WaitOne(0))
            {
                if (next.HasExited || Environment.TickCount64 > until)
                    throw new IOException("Worker could not prepare. Check the service log.");
                await Task.Delay(50);
            }
            if (worker != null) await Stop();
            begin.Set();
            until = Environment.TickCount64 + 30000;
            while (!next.HasExited && Environment.TickCount64 < until)
            {
                var state = await Read<Snapshot>(new("state"));
                if (state.Connected && state.Tun == tunnel && !next.HasExited)
                {
                    worker = next;
                    stop = cancel;
                    return;
                }
                await Task.Delay(150);
            }
            throw new IOException("Routing did not start. Check the service log.");
        }
        catch
        {
            cancel.Set();
            if (next != null)
            {
                if (!await Task.Run(() => next.WaitForExit(5000)) && worker == null)
                {
                    // A timed-out startup may still hold the tunnel. Keep its
                    // handles until it exits so rollback cannot race it.
                    worker = next;
                    stop = cancel;
                    stopping = true;
                    throw new IOException("Routing failed to start and is still stopping. Check the service log.");
                }
                next.Dispose();
            }
            cancel.Dispose();
            throw;
        }
    }

    private async Task Stop()
    {
        if (stopping) throw new InvalidOperationException("Waiting for routing to stop. Check the service log.");
        stopping = true;
        stop!.Set();
        try { await worker!.WaitForExitAsync().WaitAsync(TimeSpan.FromSeconds(20)); }
        catch (TimeoutException)
        {
            // Keep ownership until exit. A second worker must never race a live tunnel.
            throw new IOException("Routing has not stopped after 20 seconds. Check the service log before retrying.");
        }
        finally { if (worker is { HasExited: true }) ReleaseWorker(); }
    }

    private void ReleaseWorker()
    {
        stopping = false;
        worker?.Dispose();
        worker = null;
        stop?.Dispose();
        stop = null;
    }

    public void Dispose()
    {
        stop?.Set();
        worker?.WaitForExit(20000);
        ReleaseWorker();
        if (bridge != null)
        {
            try { bridge.StandardInput.Close(); }
            catch (IOException) { /* Bridge already exited. */ }
            bridge.Dispose();
        }
    }
}
