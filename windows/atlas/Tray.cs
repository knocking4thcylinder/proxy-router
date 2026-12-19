using System.Drawing;
using System.Runtime.InteropServices;
using Forms = System.Windows.Forms;

namespace Atlas;

internal sealed class Tray : IDisposable
{
    [DllImport("user32.dll")]
    private static extern bool DestroyIcon(nint icon);

    private readonly Forms.NotifyIcon icon;
    private readonly Forms.ContextMenuStrip menu;
    private readonly Dictionary<string, Icon> icons = [];
    private readonly Forms.ToolStripItem power;

    public Tray(Action toggle, Action show, Action connect, Action settings, Action quit)
    {
        // Keep the WinUI DispatcherQueue synchronization context for async actions.
        Forms.WindowsFormsSynchronizationContext.AutoInstall = false;
        icon = new();
        menu = new();
        menu.Items.Add("Open Proxy Router", null, (_, _) => show());
        power = menu.Items.Add("Connect", null, (_, _) => connect());
        menu.Items.Add("Settings", null, (_, _) => settings());
        menu.Items.Add(new Forms.ToolStripSeparator());
        menu.Items.Add("Quit Proxy Router", null, (_, _) => quit());
        icon.ContextMenuStrip = menu;
        icon.MouseClick += (_, e) => { if (e.Button == Forms.MouseButtons.Left) toggle(); };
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
        var tip = "Proxy Router · " + (busy ? "Working…" : data.Note);
        icon.Text = tip[..Math.Min(tip.Length, 63)];
        power.Text = data.Connected ? "Disconnect" : "Connect";
        power.Enabled = !busy;
    }

    public void Dispose()
    {
        icon.Visible = false;
        icon.Dispose();
        menu.Dispose();
        foreach (var image in icons.Values) image.Dispose();
    }
}
