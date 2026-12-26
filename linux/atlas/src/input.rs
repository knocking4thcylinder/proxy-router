use super::*;
use crate::view::{MUTED, RELAY, row};
use std::{cell::RefCell, ops::Range, rc::Rc};
use unicode_segmentation::UnicodeSegmentation;

#[derive(Clone, Copy, PartialEq)]
pub enum Field {
    Server,
    Match,
    Name,
    Group,
    SubscriptionUrl,
    SubscriptionName,
}

// Keep the shaped line's UTF-8 byte offsets and UTF-16 input ranges aligned
// with the original while hiding the URL from rendering and accessibility.
fn display_text(field: Field, text: &str) -> String {
    if field != Field::SubscriptionUrl {
        return text.to_owned();
    }
    text.chars()
        .map(|c| match c.len_utf8() {
            1 => '*',
            2 => '·',
            3 => '•',
            _ => '🔒',
        })
        .collect()
}

#[derive(Default, Clone, Copy)]
struct Selection {
    anchor: usize,
    head: usize,
}
impl Selection {
    fn range(self) -> Range<usize> {
        self.head.min(self.anchor)..self.head.max(self.anchor)
    }
    fn move_to(&mut self, pos: usize, extend: bool) {
        self.head = pos;
        if !extend {
            self.anchor = pos;
        }
    }
    fn replace(&mut self, text: &mut String, insert: &str) {
        let start = self.range().start;
        text.replace_range(self.range(), insert);
        self.move_to(start + insert.len(), false);
    }
}

fn step(text: &str, at: usize, right: bool, word: bool) -> usize {
    if right {
        let tail = &text[at..];
        if word {
            tail.unicode_word_indices()
                .next()
                .map_or(text.len(), |(i, w)| at + i + w.len())
        } else {
            at + tail.graphemes(true).next().map_or(0, str::len)
        }
    } else {
        let prefix = &text[..at];
        if word {
            prefix
                .unicode_word_indices()
                .next_back()
                .map_or(0, |(i, _)| i)
        } else {
            prefix
                .grapheme_indices(true)
                .next_back()
                .map_or(0, |(i, _)| i)
        }
    }
}

// GPUI reports platform input ranges in UTF-16. Rust and the shaped line use byte offsets.
fn bytes(text: &str, range: Range<usize>) -> Range<usize> {
    let offset = |n| {
        let mut units = 0;
        for (i, c) in text.char_indices() {
            units += c.len_utf16();
            if units > n {
                return i;
            }
        }
        text.len()
    };
    offset(range.start)..offset(range.end.max(range.start))
}
fn units(text: &str, range: Range<usize>) -> Range<usize> {
    text[..range.start].encode_utf16().count()..text[..range.end].encode_utf16().count()
}

struct Layout {
    line: ShapedLine,
    origin: Point<Pixels>,
    scroll: Pixels,
}
impl Layout {
    fn index(&self, x: Pixels) -> usize {
        if self.line.text.is_empty() {
            return 0;
        }
        self.line.closest_index_for_x(x - self.origin.x)
    }
    fn x(&self, index: usize) -> Pixels {
        self.origin.x + self.line.x_for_index(index)
    }
}
#[derive(Default)]
pub struct Input {
    field: Option<Field>,
    selection: Selection,
    marked: Option<Range<usize>>,
    layout: Rc<RefCell<Option<Layout>>>,
    dragging: bool,
    undo: Vec<(String, Selection)>,
    redo: Vec<(String, Selection)>,
}

impl Atlas {
    pub(super) fn focus_page(&self, window: &mut Window, cx: &mut Context<Self>) {
        let handle = self
            .active_field()
            .map(|f| &self.fields[f as usize])
            .unwrap_or(&self.focus);
        window.focus(handle, cx);
    }
    fn field_focus(&self) -> &FocusHandle {
        self.input
            .field
            .map(|f| &self.fields[f as usize])
            .unwrap_or(&self.focus)
    }
    fn active_field(&self) -> Option<Field> {
        match self.page {
            Page::AddSubscription if self.settings.add.name_focus => Some(Field::SubscriptionName),
            Page::AddSubscription => Some(Field::SubscriptionUrl),
            Page::Editor if !self.draft.section_focus => Some(Field::Name),
            Page::Group | Page::Editor => Some(Field::Group),
            Page::Add | Page::Match => Some(Field::Match),
            Page::Servers | Page::Destination | Page::GroupRoute => Some(Field::Server),
            _ => None,
        }
    }
    fn contents(&self, field: Field) -> &str {
        match field {
            Field::SubscriptionUrl => &self.settings.add.url,
            Field::SubscriptionName => &self.settings.add.name,
            Field::Server => &self.picker.query,
            Field::Match => &self.draft.query,
            Field::Name => &self.draft.alias,
            Field::Group => &self.draft.section,
        }
    }
    fn editing(&mut self) -> Option<(&mut String, &mut Input)> {
        let text = match self.input.field? {
            Field::SubscriptionUrl => &mut self.settings.add.url,
            Field::SubscriptionName => &mut self.settings.add.name,
            Field::Server => &mut self.picker.query,
            Field::Match => &mut self.draft.query,
            Field::Name => &mut self.draft.alias,
            Field::Group => &mut self.draft.section,
        };
        Some((text, &mut self.input))
    }
    pub fn sync_input(&mut self) {
        let field = self.active_field();
        if self.input.field != field {
            self.input = Input {
                field,
                ..Default::default()
            };
            if let Some(field) = field {
                self.input
                    .selection
                    .move_to(self.contents(field).len(), false);
            }
        }
    }
    fn insert(
        &mut self,
        range: Option<Range<usize>>,
        new: &str,
        mark: bool,
        selected: Option<Range<usize>>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some((text, input)) = self.editing() else {
            return;
        };
        let insert: String = new.chars().filter(|c| !c.is_control()).collect();
        if input.marked.is_none() {
            if input.undo.len() >= 100 {
                input.undo.remove(0);
            }
            input.undo.push((text.clone(), input.selection));
            input.redo.clear();
        }
        if let Some(range) = range.map(|r| bytes(text, r)).or(input.marked.take()) {
            input.selection = Selection {
                anchor: range.start,
                head: range.end,
            };
        }
        let start = input.selection.range().start;
        input.selection.replace(text, &insert);
        if mark && !insert.is_empty() {
            input.marked = Some(start..start + insert.len());
            if let Some(r) = selected {
                let r = bytes(&insert, r);
                input.selection = Selection {
                    anchor: start + r.start,
                    head: start + r.end,
                };
            }
        }
        window.notify_text_input_changed(self.field_focus());
        cx.notify();
    }
    pub fn input_key(&mut self, k: &Keystroke, window: &mut Window, cx: &mut Context<Self>) {
        self.sync_input();
        let Some((text, input)) = self.editing() else {
            return;
        };
        let ctrl = k.modifiers.control;
        let shift = k.modifiers.shift;
        let s = &mut input.selection;
        let range = s.range();
        match k.key.as_str() {
            "a" if ctrl => {
                s.anchor = 0;
                s.head = text.len();
            }
            "x" | "c" if ctrl => {
                if range.is_empty() || input.field == Some(Field::SubscriptionUrl) {
                    return;
                }
                cx.write_to_clipboard(ClipboardItem::new_string(text[range].to_owned()));
                if k.key == "x" {
                    self.insert(None, "", false, None, window, cx);
                }
            }
            "v" if ctrl => {
                if let Some(t) = cx.read_from_clipboard().and_then(|i| i.text()) {
                    self.insert(None, &t, false, None, window, cx);
                }
            }
            "z" | "y" if ctrl => {
                let (from, to) = if shift || k.key == "y" {
                    (&mut input.redo, &mut input.undo)
                } else {
                    (&mut input.undo, &mut input.redo)
                };
                if let Some((old, sel)) = from.pop() {
                    to.push((std::mem::replace(text, old), *s));
                    *s = sel;
                    input.marked = None;
                    window.notify_text_input_changed(self.field_focus());
                }
            }
            "home" | "end" => s.move_to(if k.key == "home" { 0 } else { text.len() }, shift),
            "left" | "right" => {
                let right = k.key == "right";
                let pos = if !shift && !range.is_empty() && !ctrl {
                    if right { range.end } else { range.start }
                } else {
                    step(text, s.head, right, ctrl)
                };
                s.move_to(pos, shift)
            }
            "backspace" | "delete" | "u" if k.key != "u" || ctrl => {
                if k.key == "u" {
                    s.anchor = 0;
                    s.head = text.len();
                } else if range.is_empty() {
                    s.anchor = step(text, s.head, k.key == "delete", ctrl);
                }
                if !s.range().is_empty() {
                    self.insert(None, "", false, None, window, cx);
                }
            }
            _ => return, // Printable keys and IME commits go through EntityInputHandler.
        }
        cx.stop_propagation();
        window.notify_text_selection_changed(self.field_focus());
        cx.notify();
    }
}

impl Atlas {
    pub fn text_field(&self, field: Field, hint: &str, cx: &mut Context<Self>) -> Stateful<Div> {
        let active = self.input.field == Some(field) && self.field_focused;
        let search = matches!(field, Field::Server | Field::Match);
        let value = display_text(field, self.contents(field));
        let hint = hint.to_owned();
        let layout = if active {
            self.input.layout.clone()
        } else {
            Default::default()
        };
        let hit = layout.clone();
        let selection = self.input.selection;
        let entity = cx.entity();
        let focus = self.fields[field as usize].clone();
        let caption = match field {
            Field::SubscriptionUrl => "Subscription URL",
            Field::SubscriptionName => "Subscription name (optional)",
            Field::Name => "Rule name",
            Field::Group => "Group",
            _ => &hint,
        }
        .to_owned();
        let aria = value.clone();
        let marked = self.input.marked.clone();
        let content = canvas(
            |_, _, _| (),
            move |bounds, _, window, cx| {
                if active {
                    window.handle_input(&focus, ElementInputHandler::new(bounds, entity), cx);
                }
                let style = window.text_style();
                let font_size = style.font_size.to_pixels(window.rem_size());
                let shape = |text: &str, color: Hsla| {
                    window.text_system().shape_line(
                        text.to_owned().into(),
                        font_size,
                        &[TextRun {
                            len: text.len(),
                            font: style.font(),
                            color,
                            background_color: None,
                            underline: None,
                            strikethrough: None,
                        }],
                        None,
                    )
                };
                let line = shape(&value, style.color);
                let placeholder = value.is_empty().then(|| shape(&hint, rgb(MUTED).into()));
                let caret = line.x_for_index(selection.head);
                let width = (bounds.size.width - px(2.)).max(px(0.));
                let previous = layout.borrow().as_ref().map_or(px(0.), |l| l.scroll);
                let scroll = if active {
                    previous
                        .min(caret)
                        .max(caret - width)
                        .min((line.width - width).max(px(0.)))
                } else {
                    px(0.)
                };
                let origin = bounds.origin - point(scroll, px(0.));
                let l = Layout {
                    line,
                    origin,
                    scroll,
                };
                if active {
                    let r = selection.range();
                    let x = l.x(r.start)
                        + if r.is_empty() && r.start > 0 {
                            px(1.)
                        } else {
                            px(0.)
                        };
                    let w = if r.is_empty() {
                        px(1.5)
                    } else {
                        l.x(r.end) - x
                    };
                    let color = if r.is_empty() {
                        rgb(RELAY)
                    } else {
                        rgba(0x9285ff70)
                    };
                    window.paint_quad(fill(
                        Bounds::new(
                            point(x, origin.y + px(2.)),
                            size(w, bounds.size.height - px(4.)),
                        ),
                        color,
                    ));
                    if let Some(r) = marked {
                        window.paint_quad(fill(
                            Bounds::new(
                                point(l.x(r.start), bounds.bottom() - px(1.)),
                                size(l.x(r.end) - l.x(r.start), px(1.)),
                            ),
                            rgb(RELAY),
                        ));
                    }
                }
                let _ = placeholder.as_ref().unwrap_or(&l.line).paint(
                    origin,
                    bounds.size.height,
                    TextAlign::Left,
                    None,
                    window,
                    cx,
                );
                *layout.borrow_mut() = Some(l);
            },
        )
        .size_full();
        row()
            .id(("input", field as usize))
            .track_focus(&self.fields[field as usize])
            .role(if field == Field::SubscriptionUrl {
                Role::PasswordInput
            } else if search {
                Role::SearchInput
            } else {
                Role::TextInput
            })
            .aria_label(caption)
            .aria_value(aria)
            .when(!search, |d| d.flex_1().min_w_0())
            .h(px(if search { 38. } else { 36. }))
            .bg(rgb(0x14151a))
            .border_1()
            .border_color(if active { rgb(RELAY) } else { rgba(0xffffff19) })
            .cursor_text()
            .when(search, |d| d.child(picker::icon("search", 16., MUTED)))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .h(px(20.))
                    .overflow_hidden()
                    .child(content),
            )
            .when(search && !self.contents(field).is_empty(), |d| {
                d.child(
                    picker::button("clear")
                        .size(px(22.))
                        .px_0()
                        .justify_center()
                        .aria_label("Clear search")
                        .child(picker::icon("clear", 15., MUTED))
                        .on_click(cx.listener(move |this, _, window, cx| {
                            window.focus(&this.fields[field as usize], cx);
                            this.sync_input();
                            this.input.selection = Selection {
                                anchor: 0,
                                head: this.contents(field).len(),
                            };
                            this.insert(None, "", false, None, window, cx)
                        })),
                )
            })
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                    if this.page == Page::AddSubscription {
                        this.settings.add.name_focus = field == Field::SubscriptionName;
                    }
                    if matches!(field, Field::Name | Field::Group) {
                        this.draft.section_focus = field == Field::Group;
                    }
                    window.focus(&this.fields[field as usize], cx);
                    this.sync_input();
                    this.input.layout = hit.clone();
                    let Some((text, input)) = this.editing() else {
                        return;
                    };
                    let pos = hit
                        .borrow()
                        .as_ref()
                        .map_or(0, |l| l.index(event.position.x))
                        .min(text.len());
                    input.dragging = event.click_count == 1;
                    if event.click_count >= 3 {
                        input.selection = Selection {
                            anchor: 0,
                            head: text.len(),
                        };
                    } else if event.click_count == 2 {
                        let (i, word) = text
                            .split_word_bound_indices()
                            .find(|(i, w)| *i + w.len() > pos)
                            .unwrap_or((pos, ""));
                        input.selection = Selection {
                            anchor: i,
                            head: i + word.len(),
                        };
                    } else {
                        input.selection.move_to(pos, event.modifiers.shift);
                    }
                    window.request_virtual_keyboard();
                    window.notify_text_selection_changed(this.field_focus());
                    cx.notify()
                }),
            )
            .on_mouse_move(
                cx.listener(move |this, event: &MouseMoveEvent, window, cx| {
                    if this.input.field == Some(field)
                        && this.input.dragging
                        && event.dragging()
                        && let Some(l) = this.input.layout.borrow().as_ref()
                    {
                        this.input.selection.head =
                            l.index(event.position.x).min(this.contents(field).len());
                        window.notify_text_selection_changed(this.field_focus());
                        cx.notify()
                    }
                }),
            )
            .on_mouse_up(
                MouseButton::Left,
                cx.listener(|this, _, _, _| this.input.dragging = false),
            )
            .on_mouse_up_out(
                MouseButton::Left,
                cx.listener(|this, _, _, _| this.input.dragging = false),
            )
    }
}

impl EntityInputHandler for Atlas {
    fn text_for_range(
        &mut self,
        range: Range<usize>,
        actual: &mut Option<Range<usize>>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<String> {
        let text = self.contents(self.input.field?);
        let r = bytes(text, range);
        *actual = Some(units(text, r.clone()));
        Some(display_text(self.input.field?, &text[r]))
    }
    fn selected_text_range(
        &mut self,
        _: bool,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<UTF16Selection> {
        let s = self.input.selection;
        Some(UTF16Selection {
            range: units(self.contents(self.input.field?), s.range()),
            reversed: s.head < s.anchor,
        })
    }
    fn set_selected_text_range(
        &mut self,
        range: Range<usize>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if let Some((text, input)) = self.editing() {
            let r = bytes(text, range);
            input.selection = Selection {
                anchor: r.start,
                head: r.end,
            };
            window.notify_text_selection_changed(self.field_focus());
            cx.notify();
        }
    }
    fn text_length_utf16(&mut self, _: &mut Window, _: &mut Context<Self>) -> Option<usize> {
        Some(self.contents(self.input.field?).encode_utf16().count())
    }
    fn marked_text_range(&self, _: &mut Window, _: &mut Context<Self>) -> Option<Range<usize>> {
        Some(units(
            self.contents(self.input.field?),
            self.input.marked.clone()?,
        ))
    }
    fn unmark_text(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.input.marked = None;
        window.notify_text_input_changed(self.field_focus());
        cx.notify();
    }
    fn replace_text_in_range(
        &mut self,
        r: Option<Range<usize>>,
        s: &str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.insert(r, s, false, None, window, cx)
    }
    fn replace_and_mark_text_in_range(
        &mut self,
        r: Option<Range<usize>>,
        s: &str,
        sel: Option<Range<usize>>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.insert(r, s, true, sel, window, cx)
    }
    fn bounds_for_range(
        &mut self,
        r: Range<usize>,
        bounds: Bounds<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<Bounds<Pixels>> {
        let layout = self.input.layout.borrow();
        let l = layout.as_ref()?;
        let r = bytes(self.contents(self.input.field?), r);
        Some(Bounds::new(
            point(l.x(r.start), bounds.top()),
            size((l.x(r.end) - l.x(r.start)).max(px(1.)), bounds.size.height),
        ))
    }
    fn character_index_for_point(
        &mut self,
        p: Point<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<usize> {
        let layout = self.input.layout.borrow();
        let l = layout.as_ref()?;
        Some(l.line.text[..l.index(p.x)].encode_utf16().count())
    }
}

#[cfg(test)]
mod tests {
    use super::{Selection, bytes, step, units};

    #[test]
    fn subscription_link_mask_preserves_selection_offsets() {
        let link = "https://例.net/π🔑?key=secret";
        let masked = super::display_text(super::Field::SubscriptionUrl, link);
        assert!(!masked.contains("secret"));
        assert_eq!(link.len(), masked.len());
        for (i, _) in link.char_indices() {
            assert_eq!(
                link[..i].encode_utf16().count(),
                masked[..i].encode_utf16().count()
            );
        }
    }

    #[test]
    fn reverse_selection_and_middle_insertion() {
        let mut text = String::from("preset");
        let mut s = Selection { anchor: 3, head: 0 };
        s.replace(&mut text, "re");
        assert_eq!(text, "reset");
        assert_eq!(s.range(), 2..2);
        s.replace(&mut text, "-");
        assert_eq!(text, "re-set");
        s.move_to(2, true);
        s.replace(&mut text, "");
        assert_eq!(text, "reset");
    }

    #[test]
    fn step_over_graphemes_and_words() {
        let text = "é👩‍💻e\u{301}";
        let mut at = 0;
        for g in ["é", "👩‍💻", "e\u{301}"] {
            let next = step(text, at, true, false);
            assert_eq!(&text[at..next], g);
            assert_eq!(step(text, next, false, false), at);
            at = next;
        }
        assert_eq!(step(text, at, true, false), text.len());
        assert_eq!(step(text, 0, false, false), 0);
        assert_eq!(step("two words", 9, false, true), 4);
        assert_eq!(step("two words", 3, true, true), 9);
    }

    #[test]
    fn platform_ranges_do_not_split_surrogate_pairs() {
        let text = "я🌐x";
        assert_eq!(bytes(text, 1..3), 2..6);
        assert_eq!(units(text, 2..6), 1..3);
        assert_eq!(bytes(text, 2..100), 2..text.len());
    }
}
