using System.Drawing;
using System.Runtime.InteropServices;
using Forms = System.Windows.Forms;

namespace Atlas;

internal sealed class Tray : IDisposable
{
    [DllImport("user32.dll")]
    private static extern bool DestroyIcon(nint icon);

    private readonly Forms.NotifyIcon icon;
    private bool proxyDown;
    private readonly Forms.ContextMenuStrip menu;
    private readonly Dictionary<string, Icon> icons = [];
    public Point? Anchor { get; private set; }

    public Tray(Action toggle, Action show, Action quit)
    {
        // Keep the WinUI DispatcherQueue synchronization context for async actions.
        Forms.WindowsFormsSynchronizationContext.AutoInstall = false;
        icon = new();
        menu = new() { ShowImageMargin = false };
        menu.Opening += (_, _) => Anchor = Forms.Cursor.Position;
        menu.Items.Add(new Forms.ToolStripMenuItem("Open", null, (_, _) => show(),
            Forms.Keys.Control | Forms.Keys.O));
        menu.Items.Add(new Forms.ToolStripMenuItem("Quit Proxy Router", null, (_, _) => quit(),
            Forms.Keys.Control | Forms.Keys.Q));
        icon.ContextMenuStrip = menu;
        icon.MouseClick += (_, e) => { if (e.Button == Forms.MouseButtons.Left) { Anchor = Forms.Cursor.Position; toggle(); } };
        Update(new(), false);
        icon.Visible = true;
    }

    public void Update(Snapshot data, bool busy)
    {
        string state = busy ? "waiting" : data.Problem.Length > 0 ? "alert" : data.Icon;
        if (!icons.TryGetValue(state, out var image))
        {
            using var png = new Bitmap(Path.Combine(AppContext.BaseDirectory, "Assets", state + ".png"));
            var handle = png.GetHicon();
            try { icons[state] = image = (Icon)Icon.FromHandle(handle).Clone(); }
            finally { DestroyIcon(handle); }
        }
        icon.Icon = image;
        if (!proxyDown && data.ProxyError.Length > 0)
            icon.ShowBalloonTip(10000, "Proxy unavailable · TUN is still on",
                data.ProxyError + ". Check or switch servers.", Forms.ToolTipIcon.Warning);
        proxyDown = data.ProxyError.Length > 0;
        var tip = "Proxy Router · " + (busy ? "Working…" : data.Note);
        icon.Text = tip[..Math.Min(tip.Length, 63)];
    }

    public void Dispose()
    {
        icon.Visible = false;
        icon.Dispose();
        menu.Dispose();
        foreach (var image in icons.Values) image.Dispose();
    }
}
