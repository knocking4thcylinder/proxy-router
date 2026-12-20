using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.Foundation;
using Windows.UI;
using ShapePath = Microsoft.UI.Xaml.Shapes.Path;

namespace Atlas;

internal static class AtlasMap
{
    // Same 340 × 270 illustration as AtlasMap.swift.
    private static readonly int[][] Coast =
    [
        [0, 245, 45, 236, 57, 210, 88, 209, 110, 194, 108, 173, 83, 152, 108, 149, 124, 142,
         142, 136, 151, 121, 173, 120, 175, 100, 185, 92, 183, 118, 201, 114, 222, 108, 238, 92,
         229, 84, 268, 78, 248, 68, 261, 33, 244, 0, 340, 0, 340, 255, 290, 248, 274, 227,
         299, 209, 264, 202, 250, 224, 227, 218, 231, 244, 205, 219, 189, 193, 174, 189, 192, 219,
         207, 230, 193, 232, 193, 245, 177, 218, 151, 194, 132, 191, 113, 209, 118, 220, 96, 233,
         89, 260, 30, 267, 22, 254],
        [163, 86, 155, 65, 187, 42, 204, 10, 213, 0, 240, 0, 230, 26, 215, 43, 232, 74,
         214, 86, 205, 103, 190, 96, 187, 70, 179, 82],
        [83, 129, 99, 117, 88, 103, 78, 82, 92, 56, 113, 57, 104, 77, 119, 92, 118, 108,
         133, 119, 129, 130, 106, 129, 83, 137],
        [52, 116, 61, 94, 79, 91, 78, 115, 56, 124],
        [132, 218, 141, 213, 145, 236, 135, 241],
        [0, 37, 24, 25, 37, 37, 12, 49, 1, 45],
    ];

    private static bool Inside(int[] polygon, int x, int y)
    {
        bool inside = false;
        for (int i = 0, j = polygon.Length - 2; i < polygon.Length; j = i, i += 2)
        {
            if ((polygon[i + 1] > y) != (polygon[j + 1] > y) &&
                x < polygon[j] + (polygon[i] - polygon[j]) * (double)(y - polygon[j + 1]) / (polygon[i + 1] - polygon[j + 1]))
                inside = !inside;
        }
        return inside;
    }

    private static EllipseGeometry Dot(double x, double y, double radius) =>
        new() { Center = new Point(x, y), RadiusX = radius, RadiusY = radius };

    private static readonly (string City, string Flag, int X, int Y)[] Places =
    [
        ("Frankfurt", "🇩🇪", 170, 146),
        ("Amsterdam", "🇳🇱", 153, 129),
        ("Warsaw", "🇵🇱", 228, 132),
        ("Paris", "🇫🇷", 138, 152),
        ("Stockholm", "🇸🇪", 221, 77),
        ("Helsinki", "🇫🇮", 252, 65),
        ("London", "🇬🇧", 116, 121),
        ("Vienna", "🇦🇹", 201, 164),
        ("Zurich", "🇨🇭", 166, 173),
        ("Madrid", "🇪🇸", 80, 232),
        ("Milan", "🇮🇹", 175, 186),
        ("Berlin", "", 195, 126),
        ("Prague", "🇨🇿", 196, 146),
        ("Riga", "🇱🇻", 243, 97),
        ("Tallinn", "🇪🇪", 250, 83),
        ("Vilnius", "🇱🇹", 250, 111),
    ];

    public static FrameworkElement Draw(Server? server, bool connected)
    {
        var words = System.Text.RegularExpressions.Regex.Split(server?.Label ?? "", @"[^\p{L}]+");
        var pin = Places.FirstOrDefault(p => words.Contains(p.City, StringComparer.OrdinalIgnoreCase));
        if (pin.City == null && !string.IsNullOrEmpty(server?.Flag))
            pin = Places.FirstOrDefault(p => p.Flag == server.Flag);
        var (ox, oy) = pin.City == null ? (183, 120) : (pin.X, pin.Y);
        var layer = new Microsoft.UI.Xaml.Controls.Grid
        {
            Width = 141, Height = 112, HorizontalAlignment = HorizontalAlignment.Right,
            IsHitTestVisible = false, Opacity = connected ? 0.92 : 0.23
        };
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetAccessibilityView(layer, Microsoft.UI.Xaml.Automation.Peers.AccessibilityView.Raw);
        var dots = new GeometryGroup();
        const double scale = 141.0 / 265;
        for (int y = 1; y < 270; y += 5)
        for (int x = 0; x < 340; x += 5)
        {
            double left = (x + 167 - ox) * scale, top = (y + 129 - oy) * scale;
            if (left is < 8 or > 140 || top is < 1 or > 111) continue;
            if (Coast.Any(p => Inside(p, x, y))) dots.Children.Add(Dot(left, top, 0.72));
        }
        var fade = new LinearGradientBrush { StartPoint = new(0, 0), EndPoint = new(1, 0) };
        fade.GradientStops.Add(new() { Color = Color.FromArgb(0, 137, 129, 201), Offset = 0.06 });
        fade.GradientStops.Add(new() { Color = Color.FromArgb(255, 137, 129, 201), Offset = 0.60 });
        layer.Children.Add(new ShapePath { Data = dots, Fill = fade });
        if (pin.City != null)
        {
            foreach (double radius in new[] { 10.1, 5.85, 3.72 })
                layer.Children.Add(new ShapePath
                {
                    Data = Dot(167 * scale, 129 * scale, radius),
                    Fill = new SolidColorBrush(radius < 4 ? Colors.White : radius < 7 ? Color.FromArgb(107, 153, 138, 255) : Color.FromArgb(48, 180, 165, 255))
                });
        }
        return layer;
    }
}
