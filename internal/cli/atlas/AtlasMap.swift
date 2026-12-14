import SwiftUI

// Original Atlas study. These are stylized European coastlines in a
// 340 x 270 design grid, not a geolocation or exit-IP lookup.
struct AtlasMap: View {
    let server: Server?
    private static let dots: [CGPoint] = {
        let coast: [[CGFloat]] = [
            [0, 245, 45, 236, 57, 210, 88, 209, 110, 194, 108, 173, 83, 152, 108, 149, 124, 142, 142, 136, 151, 121, 173, 120, 175, 100, 185, 92, 183, 118, 201, 114, 222, 108, 238, 92, 229, 84, 268, 78, 248, 68, 261, 33, 244, 0, 340, 0, 340, 255, 290, 248, 274, 227, 299, 209, 264, 202, 250, 224, 227, 218, 231, 244, 205, 219, 189, 193, 174, 189, 192, 219, 207, 230, 193, 232, 193, 245, 177, 218, 151, 194, 132, 191, 113, 209, 118, 220, 96, 233, 89, 260, 30, 267, 22, 254],
            [163, 86, 155, 65, 187, 42, 204, 10, 213, 0, 240, 0, 230, 26, 215, 43, 232, 74, 214, 86, 205, 103, 190, 96, 187, 70, 179, 82],
            [83, 129, 99, 117, 88, 103, 78, 82, 92, 56, 113, 57, 104, 77, 119, 92, 118, 108, 133, 119, 129, 130, 106, 129, 83, 137],
            [52, 116, 61, 94, 79, 91, 78, 115, 56, 124],
            [132, 218, 141, 213, 145, 236, 135, 241],
            [0, 37, 24, 25, 37, 37, 12, 49, 1, 45],
        ]
        var path = Path()
        for polygon in coast {
            for i in stride(from: 0, to: polygon.count, by: 2) {
                let p = CGPoint(x: polygon[i], y: polygon[i+1])
                if i == 0 { path.move(to: p) } else { path.addLine(to: p) }
            }
            path.closeSubpath()
        }
        var result: [CGPoint] = []
        for y in stride(from: 1, to: 270, by: 5) {
            for x in stride(from: 0, to: 340, by: 5) {
                let p = CGPoint(x: x, y: y)
                if path.contains(p) { result.append(p) }
            }
        }
        return result
    }()

    private var location: CGPoint? {
        guard let server else { return nil }
        let places: [(String, String, Int, Int)] = [
            ("Frankfurt", "🇩🇪", 170, 146), ("Amsterdam", "🇳🇱", 153, 129),
            ("Warsaw", "🇵🇱", 228, 132), ("Paris", "🇫🇷", 138, 152),
            ("Stockholm", "🇸🇪", 221, 77), ("Helsinki", "🇫🇮", 252, 65),
            ("London", "🇬🇧", 116, 121), ("Vienna", "🇦🇹", 201, 164),
            ("Zurich", "🇨🇭", 166, 173), ("Madrid", "🇪🇸", 80, 232),
            ("Milan", "🇮🇹", 175, 186), ("Berlin", "", 195, 126),
            ("Prague", "🇨🇿", 196, 146), ("Riga", "🇱🇻", 243, 97),
            ("Tallinn", "🇪🇪", 250, 83), ("Vilnius", "🇱🇹", 250, 111)
        ]
        let words = server.Label.lowercased().split { !$0.isLetter }
        let city = places.first { words.contains(Substring($0.0.lowercased())) }
        let country = places.first { !$0.1.isEmpty && $0.1 == server.Flag }
        guard let point = city ?? country else { return nil }
        return CGPoint(x: point.2, y: point.3)
    }

    var body: some View {
        let pin = location
        let origin = pin ?? CGPoint(x: 183, y: 120)
        Canvas { context, _ in
            context.scaleBy(x: 141/265, y: 141/265)
            context.translateBy(x: 167 - origin.x, y: 129 - origin.y)
            var field = Path()
            for point in AtlasMap.dots {
                field.addEllipse(in: CGRect(x: point.x-1.35, y: point.y-1.35, width: 2.7, height: 2.7))
            }
            context.fill(field, with: .color(Color(rgb: 0x8981c9)))
            if let pin {
                let rings: [(CGFloat, Color)] = [(19, Color(rgb: 0xb4a5ff).opacity(0.19)),
                    (11, Color(rgb: 0x998aff).opacity(0.42)), (7, .white)]
                for (radius, color) in rings {
                    let rect = CGRect(x: pin.x-radius, y: pin.y-radius, width: radius*2, height: radius*2)
                    context.fill(Path(ellipseIn: rect), with: .color(color))
                }
            }
        }
        .frame(width: 141, height: 112)
        .mask(LinearGradient(stops: [.init(color: .clear, location: 0.06),
                                     .init(color: .white, location: 0.60)],
                             startPoint: .leading, endPoint: .trailing))
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}
