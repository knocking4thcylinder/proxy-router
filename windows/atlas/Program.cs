using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using System.Security.Cryptography;
using System.Text;

namespace Atlas;

public sealed partial class AtlasApp : Application
{
    private AtlasWindow? panel;
    private static EventWaitHandle? reveal;
    private RegisteredWaitHandle? listener;
    private static Router router = null!;
    private static bool hidden;

    [STAThread]
    static void Main(string[] args)
    {
        string? Argument(string key) => Array.IndexOf(args, key) is var i && i >= 0 && i + 1 < args.Length ? args[i + 1] : null;
        var cli = Argument("--cli") ?? Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "proxy-router.exe"));
        var dir = Path.GetFullPath(Argument("--dir") ?? Environment.GetEnvironmentVariable("PROXY_ROUTER_HOME")
            ?? Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "proxy-router"));
        bool preview = args.Contains("--demo");
        hidden = args.Contains("--tray");
        if (!preview)
        {
            var id = Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(Path.TrimEndingDirectorySeparator(dir).ToUpperInvariant())));
            reveal = new EventWaitHandle(false, EventResetMode.AutoReset, @"Local\ProxyRouter.Show." + id, out var first);
            if (!first)
            {
                if (!hidden) reveal.Set();
                reveal.Dispose();
                return;
            }
        }
        using var session = new Router(cli, dir, preview);
        router = session;
        WinRT.ComWrappersSupport.InitializeComWrappers();
        Application.Start(_ =>
        {
            SynchronizationContext.SetSynchronizationContext(
                new DispatcherQueueSynchronizationContext(DispatcherQueue.GetForCurrentThread()));
            new AtlasApp();
        });
        reveal?.Dispose();
        if (router.RestartRequired) router.Relaunch(hidden);
    }

    public AtlasApp()
    {
        InitializeComponent();
    }

    protected override void OnLaunched(LaunchActivatedEventArgs args)
    {
        panel = new AtlasWindow(router);
        if (reveal != null)
        {
            var queue = panel.DispatcherQueue;
            listener = ThreadPool.RegisterWaitForSingleObject(reveal, (_, _) =>
                queue.TryEnqueue(panel.Reveal), null, Timeout.Infinite, false);
            panel.Closed += (_, _) => listener.Unregister(null);
        }
        if (!hidden) panel.Reveal();
    }
}
