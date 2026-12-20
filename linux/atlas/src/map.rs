// Port of AtlasMap.swift's 340 × 270 illustration. Never infer an exit IP.
use gpui::{prelude::*, *};
use std::sync::LazyLock;
const COAST: &[&[i32]] = &[
    &[
        0, 245, 45, 236, 57, 210, 88, 209, 110, 194, 108, 173, 83, 152, 108, 149, 124, 142, 142,
        136, 151, 121, 173, 120, 175, 100, 185, 92, 183, 118, 201, 114, 222, 108, 238, 92, 229, 84,
        268, 78, 248, 68, 261, 33, 244, 0, 340, 0, 340, 255, 290, 248, 274, 227, 299, 209, 264,
        202, 250, 224, 227, 218, 231, 244, 205, 219, 189, 193, 174, 189, 192, 219, 207, 230, 193,
        232, 193, 245, 177, 218, 151, 194, 132, 191, 113, 209, 118, 220, 96, 233, 89, 260, 30, 267,
        22, 254,
    ],
    &[
        163, 86, 155, 65, 187, 42, 204, 10, 213, 0, 240, 0, 230, 26, 215, 43, 232, 74, 214, 86,
        205, 103, 190, 96, 187, 70, 179, 82,
    ],
    &[
        83, 129, 99, 117, 88, 103, 78, 82, 92, 56, 113, 57, 104, 77, 119, 92, 118, 108, 133, 119,
        129, 130, 106, 129, 83, 137,
    ],
    &[52, 116, 61, 94, 79, 91, 78, 115, 56, 124],
    &[132, 218, 141, 213, 145, 236, 135, 241],
    &[0, 37, 24, 25, 37, 37, 12, 49, 1, 45],
];
const PLACES: &[(&str, &str, i32, i32)] = &[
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

static DOTS: LazyLock<Vec<(i32, i32)>> = LazyLock::new(|| {
    let mut dots = Vec::new();
    for y in (1..270).step_by(5) {
        for x in (0..340).step_by(5) {
            if COAST.iter().any(|polygon| {
                let mut inside = false;
                let mut prev = &polygon[polygon.len() - 2..];
                for next in polygon.chunks_exact(2) {
                    if (prev[1] > y) != (next[1] > y)
                        && ((x - prev[0]) as f32)
                            < (next[0] - prev[0]) as f32 * (y - prev[1]) as f32
                                / (next[1] - prev[1]) as f32
                    {
                        inside = !inside;
                    }
                    prev = next;
                }
                inside
            }) {
                dots.push((x, y));
            }
        }
    }
    dots
});

pub fn location(label: &str, flag: &str) -> Option<(i32, i32)> {
    PLACES
        .iter()
        .find(|(city, ..)| {
            label
                .split(|c: char| !c.is_alphabetic())
                .any(|w| w.eq_ignore_ascii_case(city))
        })
        .or_else(|| {
            PLACES
                .iter()
                .find(|(_, country, ..)| !flag.is_empty() && *country == flag)
        })
        .map(|&(_, _, x, y)| (x, y))
}

pub fn map(pin: Option<(i32, i32)>, on: bool) -> impl IntoElement {
    canvas(
        |_, _, _| (),
        move |bounds, _, window, _| {
            let (ox, oy) = pin.unwrap_or((183, 120));
            let scale = 141. / 265.;
            let dpi = window.scale_factor();
            let mut dot = |x: f32, y: f32, r: f32, color: Rgba| {
                let center = bounds.origin + point(px(x - r), px(y - r));
                window.paint_quad(
                    fill(Bounds::new(center, size(px(r * 2.), px(r * 2.))), color)
                        .corner_radii(px(r)),
                );
            };
            for &(x, y) in DOTS.iter() {
                let x = (x + 167 - ox) as f32 * scale;
                let y = (y + 129 - oy) as f32 * scale;
                if x < 8. || x > 141. || y < 0. || y > 112. {
                    continue;
                }
                let mut color = rgb(0x8981c9);
                color.a = ((x / 141. - 0.06) / 0.54).clamp(0., 1.);
                let snap = |v: f32| ((v * dpi).floor() + 0.5) / dpi;
                dot(
                    snap(x),
                    snap(y),
                    (1.35 * scale * dpi).round().max(0.5) / dpi * 0.8,
                    color,
                );
            }
            if pin.is_some() {
                for (r, color) in [(19., 0xb4a5ff30), (11., 0x998aff6b), (7., 0xffffffff)] {
                    dot(167. * scale, 129. * scale, r * scale, rgba(color));
                }
            }
        },
    )
    .absolute()
    .right_0()
    .top_0()
    .w(px(141.))
    .h(px(112.))
    .opacity(if on { 0.92 } else { 0.23 })
}

#[cfg(test)]
#[core::prelude::v1::test]
fn city_precedes_country() {
    assert_eq!(location("Berlin 04", "🇫🇷"), Some((195, 126)));
    assert_eq!(location("unknown", "🇫🇷"), Some((138, 152)));
    assert_eq!(location("unknown", ""), None);
    assert!(DOTS.len() > 500);
}
