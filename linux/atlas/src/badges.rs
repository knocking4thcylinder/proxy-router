use super::*;
use std::sync::Arc;
include!(concat!(env!("OUT_DIR"), "/badges.rs"));
const _FLAG_LICENSE: &str = include_str!("../../../internal/cli/flags/LICENSE.md");

fn badge(key: &str, fallback: &str, width: f32) -> Div {
    let container = div()
        .flex()
        .flex_shrink_0()
        .size(px(width))
        .items_center()
        .justify_center();
    if let Some(data) = bytes(key) {
        container.child(
            img(Arc::new(Image::from_bytes(ImageFormat::Png, data.to_vec())))
                .size_full()
                .rounded_full(),
        )
    } else {
        container.child(picker::icon(fallback, width, view::MUTED))
    }
}

pub fn service(name: &str, fallback: &str) -> Div {
    let key = name.trim_end_matches(".exe").to_lowercase();
    badge(&format!("app-{key}"), fallback, 17.)
}

pub fn country(flag: &str) -> Div {
    let key: String = flag
        .chars()
        .filter(|c| ('🇦'..='🇿').contains(c))
        .map(|c| (b'a' + (c as u32 - '🇦' as u32) as u8) as char)
        .collect();
    badge(&key, "globe", 16.)
}

#[derive(Default)]
pub struct DesktopIcons(std::collections::HashMap<String, Arc<Image>>);
impl DesktopIcons {
    pub fn load(&mut self, data: &Value) {
        use base64::prelude::*;
        if let Some(icons) = data.as_object() {
            for (name, value) in icons {
                if let Some(bytes) = value.as_str().and_then(|s| BASE64_STANDARD.decode(s).ok()) {
                    let format = if bytes.starts_with(b"\x89PNG") {
                        ImageFormat::Png
                    } else {
                        ImageFormat::Svg
                    };
                    self.0
                        .insert(name.clone(), Arc::new(Image::from_bytes(format, bytes)));
                }
            }
        }
    }

    pub fn badge(&self, process: &str, title: &str, fallback: &str) -> Div {
        if fallback == "app"
            && let Some(image) = self.0.get(process)
        {
            return div()
                .flex_shrink_0()
                .size(px(17.))
                .child(img(image.clone()).size_full());
        }
        service(title, fallback)
    }
}
