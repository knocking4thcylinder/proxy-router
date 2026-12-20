using System.Runtime.InteropServices;
using System.Xml.Linq;
using Windows.Management.Deployment;

namespace Atlas;

internal static class InstalledApps
{
    // Match executable names only. Never invoke a shortcut or its arguments.
    public static ProgramMatch[] Merge(ProgramMatch[] registered)
    {
        var items = new Dictionary<string, ProgramMatch>(StringComparer.OrdinalIgnoreCase);
        foreach (var app in registered) items[app.Process] = app;
        void Add(string? path, string? title = null)
        {
            if (string.IsNullOrEmpty(path) || !path.EndsWith(".exe", StringComparison.OrdinalIgnoreCase)) return;
            var exe = Path.GetFileName(path);
            items.TryAdd(exe, new(title ?? Path.GetFileNameWithoutExtension(exe), exe));
        }
        try
        {
            var manager = new PackageManager();
            foreach (var package in manager.FindPackagesForUser(""))
            {
                if (package.IsFramework || package.IsResourcePackage) continue;
                try
                {
                    var file = Path.Combine(package.InstalledLocation.Path, "AppxManifest.xml");
                    foreach (var app in XDocument.Load(file).Descendants().Where(n => n.Name.LocalName == "Application"))
                        Add(app.Attribute("Executable")?.Value);
                }
                catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or COMException or System.Xml.XmlException) { }
            }
        }
        catch (Exception ex) when (ex is COMException or UnauthorizedAccessException) { }
        try
        {
            if (Type.GetTypeFromProgID("WScript.Shell") is Type shellType && Activator.CreateInstance(shellType) is object shell)
            {
                var options = new EnumerationOptions { RecurseSubdirectories = true, IgnoreInaccessible = true,
                    AttributesToSkip = FileAttributes.ReparsePoint };
                foreach (var folder in new[] { Environment.SpecialFolder.Programs, Environment.SpecialFolder.CommonPrograms })
                {
                    var root = Environment.GetFolderPath(folder);
                    if (!Path.IsPathFullyQualified(root) || root.StartsWith(@"\\")) continue;
                    foreach (var link in Directory.EnumerateFiles(root, "*.lnk", options))
                    {
                        try { Add(((dynamic)shell).CreateShortcut(link).TargetPath, Path.GetFileNameWithoutExtension(link)); }
                        catch (COMException) { }
                    }
                }
            }
        }
        catch (Exception ex) when (ex is COMException or IOException or UnauthorizedAccessException) { }
        return items.Values.OrderBy(app => app.Name, StringComparer.CurrentCultureIgnoreCase).ToArray();
    }
}
