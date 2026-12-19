mod composer;
mod sidebar;
mod thread;

use gpui_kit::assets::IconName;
use gpui_kit::component::button::ButtonVariant;
use gpui_kit::component::input::{Input, InputState, Textarea};
use gpui_kit::component::menu::{DropdownMenu, PopupMenuItem};
use gpui_kit::component::tooltip::Tooltip;
use gpui_kit::component::{Icon, Sizable, TitleBar, WindowExt};
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;

use crate::app::{DesktopApp, Dirty, Menu, SessionInfo, Status, View, Workspace};
use crate::line_field::{self, Surface};
use crate::scale::{
    CONTROL, CONTROL_SM, DOT, LOGO, MONO, ROW, TextScale as _, icon_button, icon_md, icon_sm,
    nav_button,
};
use crate::state::{Block, Item, Tone, ToolStatus, Question, ToolView};
pub(crate) use crate::theme::{
    LIGHT_GREY, SYS_BLUE_ACTIVE, SYS_BLUE_HOVER, Shape as _, card_radius, hairline,
    hairline_subtle, input_radius, is_dark, pal, panel_radius, segment_track_bg, selected_bg,
    sidebar_bg, sidebar_hover_bg, with_alpha,
};

/// `color` with the given alpha, for tinted backgrounds and borders.
pub(crate) fn tint(color: u32, alpha: u8) -> Rgba {
    with_alpha(color, alpha)
}

/// Aligns the component library (inputs, menus, tooltips, dialogs, scrollbars)
/// with the palette above. Call after the theme mode is loaded: switching mode
/// reloads the stock colors.
pub(crate) fn apply_theme(cx: &mut App) {
    use gpui_kit::component::theme::Theme;
    let solid = |c: u32| -> Hsla { rgb(c).into() };
    let alpha = |c: u32, a: u8| -> Hsla { tint(c, a).into() };
    Theme::update(cx, |t| {
        let k = &mut t.colors;
        let dark = is_dark();
        let line: Hsla = hairline().into();
        let hover_fill: Hsla = sidebar_hover_bg().into();
        let sel_fill: Hsla = selected_bg().into();
        k.background = solid(pal().bg);
        k.foreground = solid(pal().text);
        k.border = line;
        k.window_border = line;
        k.input = line;
        k.ring = solid(pal().focus);
        k.caret = solid(if dark { pal().accent } else { pal().text });
        k.selection = alpha(pal().accent, if dark { 0x2e } else { 0x30 });
        k.accent = hover_fill;
        k.accent_foreground = solid(pal().text);
        k.muted = solid(pal().panel);
        k.muted_foreground = solid(pal().muted);
        k.popover = solid(pal().raised);
        k.popover_foreground = solid(pal().text);
        k.primary = solid(pal().accent);
        k.primary_hover = if dark {
            solid(SYS_BLUE_HOVER)
        } else {
            alpha(pal().accent, 0xe6)
        };
        k.primary_active = if dark {
            solid(SYS_BLUE_ACTIVE)
        } else {
            alpha(pal().accent, 0xcc)
        };
        k.primary_foreground = solid(pal().accent_fg);
        k.button_primary = solid(pal().accent);
        k.button_primary_hover = k.primary_hover;
        k.button_primary_active = k.primary_active;
        k.button_primary_foreground = solid(pal().accent_fg);
        k.secondary = solid(if dark { pal().panel } else { pal().bg });
        k.secondary_hover = hover_fill;
        k.secondary_active = sel_fill;
        k.secondary_foreground = solid(pal().text);
        k.button = solid(if dark { pal().panel } else { pal().bg });
        k.button_hover = hover_fill;
        k.button_active = sel_fill;
        k.button_foreground = solid(pal().text);
        k.danger = solid(pal().danger);
        k.danger_hover = alpha(pal().danger, 0xe6);
        k.danger_active = alpha(pal().danger, 0xcc);
        k.danger_foreground = solid(0xffffff);
        k.button_danger = solid(pal().danger);
        k.button_danger_hover = alpha(pal().danger, 0xe6);
        k.button_danger_active = alpha(pal().danger, 0xcc);
        k.button_danger_foreground = solid(0xffffff);
        k.warning = solid(pal().warn);
        k.success = solid(pal().ok);
        k.info = solid(pal().accent);
        k.link = solid(pal().accent);
        k.link_hover = alpha(pal().accent, 0xd0);
        k.link_active = alpha(pal().accent, 0xb0);
        k.list = solid(pal().bg);
        k.list_hover = hover_fill;
        k.list_active = sel_fill;
        k.list_active_border = solid(pal().focus);
        k.list_even = solid(pal().bg);
        k.list_head = solid(pal().panel);
        k.table = solid(pal().bg);
        k.table_head = solid(pal().panel);
        k.table_head_foreground = solid(pal().muted);
        k.table_even = solid(pal().bg);
        k.table_hover = hover_fill;
        k.table_row_border = if dark {
            hairline_subtle().into()
        } else {
            line
        };
        k.switch = solid(pal().border_strong);
        k.switch_thumb = solid(0xffffff);
        k.slider_bar = solid(pal().accent);
        k.slider_thumb = solid(0xffffff);
        k.progress_bar = solid(pal().accent);
        k.skeleton = solid(pal().panel);
        k.tab_bar = solid(pal().bg);
        k.tab_active = solid(if dark { LIGHT_GREY } else { pal().bg });
        k.tab_active_foreground = solid(pal().text);
        k.tab_foreground = solid(pal().muted);
        k.group_box = solid(pal().panel);
        k.group_box_foreground = solid(pal().text);
        k.description_list_label = solid(pal().panel);
        k.description_list_label_foreground = solid(pal().muted);
        k.drag_border = solid(pal().focus);
        k.drop_target = alpha(pal().accent, if dark { 0x2e } else { 0x14 });
        k.scrollbar = alpha(0x000000, 0);
        k.scrollbar_thumb = alpha(pal().contrast, if dark { 0x24 } else { 0x26 });
        k.scrollbar_thumb_hover = alpha(pal().contrast, if dark { 0x40 } else { 0x45 });
        k.title_bar = solid(pal().bg);
        k.title_bar_border = if dark {
            hairline_subtle().into()
        } else {
            line
        };
        k.overlay = if dark {
            alpha(0x000000, 0x80)
        } else {
            alpha(pal().text, 0x52)
        };
        t.radius = input_radius();
        t.radius_lg = if dark { panel_radius() } else { card_radius() };
        t.mono_font_family = MONO.into();
        t.focus_ring = true;
    });
}

#[derive(Clone, Copy)]
struct ChatLayout {
    compact: bool,
    max_width: f32,
    /// Height for the empty conversation's line field card; below 160 px the
    /// card is left out so the starters stay on screen.
    field_h: f32,
}

impl ChatLayout {
    fn column(self) -> Div {
        div()
            .w_full()
            .max_w(px(self.max_width))
            .mx_auto()
            .min_w_0()
            .when(self.compact, |d| d.px_3())
            .when(!self.compact, |d| d.px_6())
    }
}

#[derive(Clone)]
pub(crate) enum Removal {
    Workspace(u64),
    Session(u64, String),
}

fn ghost_base(id: impl Into<ElementId>) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .min_h(CONTROL_SM)
        .px_2p5()
        .r_button()
        .text_label()
        .text_color(rgb(pal().muted))
        .cursor_pointer()
        .hover(|s| s.bg(sidebar_hover_bg()).text_color(rgb(pal().text)))
}

pub(crate) fn ghost(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    ghost_base(id).child(label.into())
}

/// A ghost button with a leading icon.
pub(crate) fn ghost_icon(
    id: impl Into<ElementId>,
    icon: IconName,
    label: impl Into<SharedString>,
) -> Stateful<Div> {
    ghost_base(id).child(icon_sm(icon)).child(label.into())
}

/// A secondary action with a visible outline, for choices that sit next to a
/// primary button. Light: the style's Source Button, a transparent pill whose
/// hairline turns Detection Blue on hover with no fill change.
pub(crate) fn outline(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    let dark = is_dark();
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .min_h(CONTROL)
        .px_4()
        .r_button()
        .border_1()
        .border_color(if dark {
            with_alpha(0xffffff, 0x1f)
        } else {
            rgb(pal().border)
        })
        .text_label()
        .cursor_pointer()
        .hover(move |s| {
            if dark {
                s.bg(sidebar_hover_bg())
            } else {
                s.border_color(rgb(pal().focus))
            }
        })
        .child(label.into())
}

pub(crate) fn primary(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    let dark = is_dark();
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .map(|d| {
            if dark {
                d.px(px(14.)).py(px(6.)).font_weight(FontWeight::MEDIUM)
            } else {
                d.min_h(CONTROL).px_4().strong()
            }
        })
        .r_button()
        .text_label()
        .bg(rgb(pal().accent))
        .text_color(rgb(pal().accent_fg))
        .cursor_pointer()
        .hover(move |s| {
            if dark {
                s.bg(rgb(SYS_BLUE_HOVER))
            } else {
                s.opacity(0.9)
            }
        })
        .active(move |s| {
            if dark {
                s.bg(rgb(SYS_BLUE_ACTIVE))
            } else {
                s.opacity(0.8)
            }
        })
        .child(label.into())
}

pub(crate) fn status_dot(color: u32) -> Div {
    div().flex_none().size(DOT).rounded_full().bg(rgb(color))
}

/// A hollow ring: "waiting for you". Light uses 2 px Detection Blue; dark stays
/// strictly 1 px to follow macOS Vibrancy's hairline rule.
pub(crate) fn status_ring() -> Div {
    div()
        .flex_none()
        .size(DOT)
        .rounded_full()
        .map(|d| if is_dark() { d.border_1() } else { d.border_2() })
        .border_color(rgb(pal().waiting))
}

/// A short keyboard hint such as `Ctrl N`.
pub(crate) fn kbd(keys: &'static str) -> Div {
    div()
        .flex_none()
        .px_1()
        .rounded_sm()
        .border_1()
        .border_color(rgb(pal().border))
        .coord()
        .text_color(rgb(pal().faint))
        .child(keys)
}

/// A tinted message strip with a leading icon.
fn callout(color: u32, icon: IconName) -> Div {
    div()
        .mt_2()
        .flex()
        .items_center()
        .gap_2()
        .px_3()
        .py_2()
        .r_input()
        .map(|d| {
            if is_dark() {
                // Every tone tints its strip.
                d.bg(tint(color, 0x16)).border_color(tint(color, 0x3a))
            } else if color == pal().danger {
                d.bg(tint(color, 0x0c)).border_color(tint(color, 0x66))
            } else {
                d.bg(rgb(pal().panel)).border_color(rgb(pal().border))
            }
        })
        .border_1()
        .text_label()
        .child(icon_sm(icon).text_color(rgb(color)).flex_none())
}

/// The small goPi mark: π on the accent color, serif in the light style. Large
/// light marks are drawn as a line field instead (`hero_card`).
pub(crate) fn logo(size: Rems) -> Div {
    div()
        .flex_none()
        .size(size)
        .r_button()
        .bg(rgb(pal().accent))
        .text_color(rgb(pal().accent_fg))
        .serif()
        .flex()
        .items_center()
        .justify_center()
        .child("π")
}

/// A static Line Field Card: the π mark rebuilt from quantized vertical lines
/// on one of the three card surfaces, at the style's fixed 0.70 aspect ratio.
pub(crate) fn hero_card(
    id: &'static str,
    surface: Surface,
    height: f32,
    label: impl Into<SharedString>,
) -> Stateful<Div> {
    let fg = surface.ink();
    div()
        .id(id)
        .relative()
        .flex_none()
        .w(px((height * 0.7).round()))
        .h(px(height))
        .rounded(line_field::RADIUS)
        .overflow_hidden()
        .bg(rgb(surface.bg()))
        .child(line_field::field(surface))
        .child(
            div()
                .absolute()
                .top(px(20.))
                .left(px(20.))
                .px_2()
                .py_0p5()
                .rounded_full()
                .bg(rgb(surface.bg()))
                .text_meta()
                .font_weight(FontWeight::MEDIUM)
                .text_color(rgb(fg))
                .child(label.into()),
        )
}

fn disclosure(open: bool) -> Icon {
    icon_sm(if open {
        IconName::ChevronDown
    } else {
        IconName::ChevronRight
    })
}

fn clip(s: &str, max: usize) -> String {
    if s.len() <= max {
        return s.to_string();
    }
    let mut indices = s.char_indices();
    let Some((cut, _)) = indices.nth(max) else {
        return s.to_string();
    };
    let rest = 1 + indices.count();
    format!("{}\n…（还有 {rest} 个字符）", &s[..cut])
}

/// Thin subview for the left workspace/session sidebar so streaming deltas,
/// typing, and popovers do not re-render it.
pub(crate) struct SidebarView {
    app: Entity<DesktopApp>,
}

impl SidebarView {
    pub(crate) fn new(app: Entity<DesktopApp>) -> Self {
        Self { app }
    }
}

impl Render for SidebarView {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.app.update(cx, |app, cx| app.render_sidebar(cx))
    }
}

/// Thin subview for the conversation timeline so typing, popovers, and sidebar
/// filtering do not re-render it.
pub(crate) struct ThreadView {
    app: Entity<DesktopApp>,
}

impl ThreadView {
    pub(crate) fn new(app: Entity<DesktopApp>) -> Self {
        Self { app }
    }
}

impl Render for ThreadView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.app
            .update(cx, |app, cx| app.render_thread_pane(window, cx))
    }
}

/// Thin subview for the bottom composer and its popovers so streaming deltas
/// and sidebar updates do not re-render it.
pub(crate) struct ComposerView {
    app: Entity<DesktopApp>,
}

impl ComposerView {
    pub(crate) fn new(app: Entity<DesktopApp>) -> Self {
        Self { app }
    }
}

impl Render for ComposerView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.app
            .update(cx, |app, cx| app.render_composer_pane(window, cx))
    }
}

/// Thin subview for the running phase/elapsed/retry strip so the 650 ms
/// elapsed-time tick does not re-render the entire conversation list.
pub(crate) struct StatusBarView {
    app: Entity<DesktopApp>,
}

impl StatusBarView {
    pub(crate) fn new(app: Entity<DesktopApp>) -> Self {
        Self { app }
    }
}

impl Render for StatusBarView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.app
            .update(cx, |app, cx| app.render_status_bar_pane(window, cx))
    }
}

impl Render for DesktopApp {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.ensure_input(window, cx);
        let owner = cx.weak_entity();
        let zoom = canvas(
            |_, _, _| (),
            move |_, _, window, _| {
                window.on_mouse_event(move |ev: &ScrollEvent, phase, window, cx| {
                    if phase != DispatchPhase::Capture || !ev.modifiers.control {
                        return;
                    }
                    let lines = f32::from(ev.delta.pixel_delta(px(16.)).y) / 16.;
                    if lines == 0. {
                        return;
                    }
                    let _ = owner.update(cx, |app, cx| app.zoom_wheel(lines, cx));
                    window.prevent_default();
                    cx.stop_propagation();
                });
            },
        )
        .absolute()
        .size_full();
        let main = match self.view {
            View::Settings => self.render_settings(window, cx),
            View::Chat => self.render_main(window, cx),
        };
        div()
            .size_full()
            .flex()
            .flex_col()
            // Leave the root transparent in dark mode so the blurred window
            // backdrop shows through the translucent sidebar; the content pane
            // paints its own opaque `pal().bg`.
            .when(!is_dark(), |d| d.bg(rgb(pal().bg)))
            .text_color(rgb(pal().text))
            .text_body()
            .child(zoom)
            .child(self.render_title_bar(window, cx))
            .child(
                div()
                    .flex_1()
                    .min_h_0()
                    .flex()
                    .when(self.view == View::Chat, |d| {
                        d.child(self.sidebar_view.clone())
                    })
                    .child(main),
            )
    }
}

impl DesktopApp {
    /// Sidebar width: 240 px base in dark mode (macOS Vibrancy), 260 px base in
    /// light mode (from `Metrics`).
    pub(crate) fn sidebar_width(&self) -> f32 {
        if is_dark() {
            240. + self.metrics.extra * 20.
        } else {
            self.metrics.sidebar
        }
    }

    pub(crate) fn left_width(&self, collapsed: bool) -> f32 {
        if collapsed {
            self.metrics.rail
        } else {
            self.sidebar_width()
        }
    }

    fn render_title_bar(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let dark = is_dark();
        let controls = 3. * f32::from(gpui_kit::component::TITLE_BAR_HEIGHT);
        let collapsed = self.view == View::Chat && self.config.sidebar_collapsed;
        let left_w = self.left_width(collapsed);
        let bar_h = 40. + self.metrics.extra * 2.;
        let main_w = (f32::from(window.viewport_size().width) - left_w).max(0.);
        let right_w = (main_w - controls).max(0.);
        let center_title = dark && main_w >= 540.;
        let mut centered: Option<(SharedString, bool)> = None;
        let mut right = div()
            .w(px(right_w))
            .flex_none()
            .overflow_hidden()
            .h_full()
            .px_4()
            .flex()
            .items_center()
            .gap_2();
        let feedback = self.feedback.clone().map(|text| {
            div()
                .flex_none()
                .flex()
                .items_center()
                .gap_1p5()
                .px_2p5()
                .py_0p5()
                .rounded_full()
                .border_1()
                .border_color(hairline())
                .bg(rgb(if dark { pal().panel } else { pal().raised }))
                .whitespace_nowrap()
                .text_label()
                .text_color(rgb(pal().text))
                .child(text)
        });
        let has_feedback = feedback.is_some();
        if self.view == View::Settings {
            if center_title {
                centered = Some(("设置".into(), has_feedback));
                right = right.child(div().flex_1()).children(feedback);
            } else if dark {
                right = right
                    .child(div().text_label().font_weight(FontWeight::MEDIUM).child("设置"))
                    .child(div().flex_1())
                    .children(feedback);
            } else {
                right = right
                    .child(div().heading_sm().child("设置"))
                    .child(div().flex_1())
                    .children(feedback);
            }
        } else if let Some(w) = self.current_ws() {
            let title: SharedString = w
                .session_name
                .clone()
                .or_else(|| {
                    w.sessions
                        .iter()
                        .find(|s| w.is_open(s))
                        .map(|s| s.title.clone())
                })
                .unwrap_or_else(|| "新会话".into())
                .into();
            let waiting = w.view.retry.is_some() || w.view.approval_pending();
            let state = if w.view.question.is_some() {
                "等待你回答".into()
            } else if w.view.approval_pending() {
                "等待审批".into()
            } else if w.view.compacting.is_some() {
                "正在压缩上下文…".to_string()
            } else if let Some(r) = &w.view.retry {
                format!("等待重试（第 {}/{} 次）", r.attempt, r.max_attempts)
            } else if w.view.running {
                format!("运行中 · 第 {} 轮", w.view.turn.max(1))
            } else {
                String::new()
            };
            let has_badge = has_feedback || !state.is_empty();
            let state_pill = (!state.is_empty()).then(|| {
                let retry = w.view.retry.is_some() && !w.view.approval_pending();
                div()
                    .id("title-state")
                    .flex_none()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .px_2p5()
                    .py_0p5()
                    .rounded_full()
                    .border_1()
                    .border_color(hairline())
                    .whitespace_nowrap()
                    .text_label()
                    .text_color(rgb(if retry { pal().warn } else { pal().text }))
                    .map(|d| {
                        if retry {
                            d.child(status_dot(pal().warn))
                        } else if waiting {
                            d.child(status_ring())
                        } else {
                            d.child(self.indicators.pulse_dot("title-pulse", pal().accent, cx))
                        }
                    })
                    .child(state)
            });
            if center_title {
                centered = Some((title, has_badge));
                right = right
                    .child(
                        div()
                            .flex_none()
                            .max_w(px((main_w * 0.22).min(160.)))
                            .truncate()
                            .text_label()
                            .text_color(rgb(pal().faint))
                            .child(w.entry.name.clone()),
                    )
                    .child(div().flex_1())
                    .children(feedback)
                    .children(state_pill);
            } else {
                right = right
                    .child(
                        div()
                            .flex_none()
                            .max_w(px((right_w * 0.32).min(160. + self.metrics.extra * 18.)))
                            .truncate()
                            .text_color(rgb(pal().muted))
                            .child(w.entry.name.clone()),
                    )
                    .child(icon_sm(IconName::ChevronRight).text_color(rgb(pal().faint)))
                    .child(
                        div()
                            .min_w_0()
                            .font_weight(FontWeight::MEDIUM)
                            .truncate()
                            .child(title),
                    )
                    .child(div().flex_1())
                    .children(feedback)
                    .children(state_pill);
            }
        } else {
            right = right.child(div().flex_1()).children(feedback);
        }
        let bar = TitleBar::new()
            .on_close_window(cx.listener(|app, _, window, cx| {
                if app.request_exit(window.window_handle(), cx) {
                    window.remove_window();
                }
            }))
            .h(px(bar_h))
            .pl(px(0.))
            .map(|b| {
                if dark {
                    b.bg(with_alpha(0x000000, 0)).border_b_0()
                } else {
                    b.bg(rgb(pal().bg)).border_color(rgb(pal().border))
                }
            })
            .child(
                div()
                    .w(px(left_w))
                    .h_full()
                    .flex_shrink_0()
                    .when(!collapsed, |d| d.px_4())
                    .when(collapsed, |d| d.justify_center())
                    .flex()
                    .items_center()
                    .gap_2()
                    .when(!dark, |d| d.bg(rgb(pal().sidebar)))
                    .border_r_1()
                    .border_color(hairline())
                    .child(logo(LOGO).text_label())
                    .when(!collapsed, |d| d.child(div().wordmark().child("goPi"))),
            )
            .child(right);
        if !dark {
            return bar.into_any_element();
        }
        let show_bottom_line = self.view == View::Settings || self.current_ws().is_some();
        // Unified backdrop strip behind the transparent TitleBar: left merges
        // with the translucent vibrancy sidebar, right sits seamlessly on
        // `pal().bg` with an 8% hairline so there is no harsh grey slab.
        div()
            .relative()
            .flex_shrink_0()
            .w_full()
            .h(px(bar_h))
            .child(
                div()
                    .absolute()
                    .inset_0()
                    .flex()
                    .child(div().w(px(left_w)).h_full().bg(sidebar_bg()))
                    .child(
                        div()
                            .relative()
                            .flex_1()
                            .h_full()
                            .bg(rgb(pal().bg))
                            .when(show_bottom_line, |d| {
                                d.border_b_1().border_color(hairline_subtle())
                            })
                            .when_some(centered, |d, (title, has_badge)| {
                                // Geometrically centered across the full main
                                // pane, bounded so it never touches the left
                                // workspace label or right status/window controls.
                                let reserve = if has_badge { 260. } else { 190. };
                                let max_w = (main_w - 2. * reserve).max(80.);
                                d.flex().items_center().justify_center().child(
                                    div()
                                        .max_w(px(max_w))
                                        .truncate()
                                        .text_label()
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(rgb(pal().text))
                                        .child(title),
                                )
                            }),
                    ),
            )
            .child(bar)
            .into_any_element()
    }

    /// The screen before any workspace exists. Light: an Electric Blue line
    /// field card beside a serif headline, stacked when the window is narrow.
    /// Dark: the logo above a centered headline.
    fn render_first_run(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        if is_dark() {
            return div()
                .flex_1()
                .h_full()
                .bg(rgb(pal().bg))
                .flex()
                .flex_col()
                .items_center()
                .justify_center()
                .gap_3()
                .child(logo(rems(3.)).r_panel().text_title().mb_2())
                .child(div().heading().child("欢迎使用 goPi"))
                .child(
                    div()
                        .max_w(rems(30.))
                        .text_center()
                        .text_color(rgb(pal().muted))
                        .child("添加一个文件夹作为工作区，goPi 会在里面读写文件、运行命令。"),
                )
                .child(
                    primary("empty-add", "添加文件夹")
                        .mt_2()
                        .child(icon_sm(IconName::FolderPlus))
                        .on_click(cx.listener(|this, _, _, cx| this.add_folder(cx))),
                )
                .into_any_element();
        }
        let viewport = window.viewport_size();
        let main_w = f32::from(viewport.width) - self.metrics.left(self.config.sidebar_collapsed);
        let wide = main_w >= 720.;
        // 460 px is the style's card height; short windows scale it down so
        // the card never crops and keeps its 0.70 ratio.
        let avail = f32::from(viewport.height) - if wide { 120. } else { 330. };
        let card_h = avail.clamp(180., 460.).round();
        let text = div()
            .flex()
            .flex_col()
            .gap_4()
            .max_w(rems(24.))
            .when(!wide, |d| d.items_center().text_center())
            .child(div().heading_lg().child("欢迎使用 goPi"))
            .child(
                div()
                    .text_color(rgb(pal().muted))
                    .line_height(relative(1.6))
                    .child("添加一个文件夹作为工作区，goPi 会在里面读写文件、运行命令。"),
            )
            .child(
                div().flex().child(
                    primary("empty-add", "添加文件夹")
                        .child(icon_sm(IconName::FolderPlus))
                        .on_click(cx.listener(|this, _, _, cx| this.add_folder(cx))),
                ),
            );
        div()
            .id("first-run")
            .flex_1()
            .min_w_0()
            .overflow_hidden()
            .flex()
            .items_center()
            .justify_center()
            .gap(px(48.))
            .p_6()
            .map(|d| if wide { d.flex_row() } else { d.flex_col() })
            .child(hero_card(
                "hero-first-run",
                Surface::Electric,
                card_h,
                "goPi",
            ))
            .child(text)
            .into_any_element()
    }

    fn chat_layout(&self, window: &Window) -> ChatLayout {
        let sidebar = self.left_width(self.config.sidebar_collapsed);
        ChatLayout {
            max_width: self
                .metrics
                .column
                .min((f32::from(window.rem_size()) * 60.).max(860.)),
            compact: f32::from(window.viewport_size().width) - sidebar
                < f32::from(window.rem_size()) * 32.,
            // Line field cards belong to the light style.
            field_h: if is_dark() {
                0.
            } else {
                (f32::from(window.viewport_size().height) - 520.).clamp(0., 300.)
            },
        }
    }

    pub(crate) fn render_thread_pane(
        &mut self,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if self.current_ws().is_none() {
            return div().into_any_element();
        }
        let layout = self.chat_layout(window);
        self.render_thread(layout, cx)
    }

    pub(crate) fn render_status_bar_pane(
        &self,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if self.current_ws().is_none() {
            return div().into_any_element();
        }
        let layout = self.chat_layout(window);
        self.render_status_bar(layout, cx)
    }

    pub(crate) fn render_composer_pane(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if self.current_ws().is_none() {
            return div().into_any_element();
        }
        self.ensure_input(window, cx);
        let layout = self.chat_layout(window);
        self.render_composer(layout, window, cx)
    }

    fn render_main(&mut self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let Some(w) = self.current_ws() else {
            return self.render_first_run(window, cx);
        };
        let id = w.id;
        let layout = self.chat_layout(window);
        let mut banners = layout.column().flex().flex_col();
        if w.slow_open() {
            banners = banners.child(
                callout(pal().warn, IconName::TriangleAlert)
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .child("会话加载已超过 15 秒，可继续等待或重启工作区重试。"),
                    )
                    .child(
                        ghost("retry-slow-session", "重启工作区").on_click(cx.listener(
                            move |this, _, _, cx| {
                                if this.ws(id).is_some_and(|w| w.slow_open()) {
                                    this.restart(id, cx);
                                    this.notify(Dirty::ALL, cx);
                                }
                            },
                        )),
                    ),
            );
        }
        if let Some(path) = w
            .opening_path()
            .filter(|_| matches!(w.status, Status::Starting | Status::Ready))
        {
            let title = w
                .sessions
                .iter()
                .find(|s| s.path == path)
                .map(|s| clip(&s.title, 48))
                .unwrap_or_default();
            let opening = |key: &'static str, cx: &mut Context<Self>| {
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .child(self.indicators.spinner(key, pal().muted, cx))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .child(format!("正在打开会话… {title}")),
                    )
            };
            if w.view.items.is_empty() && (w.show_open_hint() || w.slow_open()) {
                let spinner = w.show_open_hint().then(|| opening("open-spinner-empty", cx));
                return div()
                    .flex_1()
                    .h_full()
                    .min_w_0()
                    .bg(rgb(pal().bg))
                    .flex()
                    .flex_col()
                    .items_center()
                    .justify_center()
                    .gap_2()
                    .children(spinner)
                    .child(banners)
                    .into_any_element();
            }
            if w.show_open_hint() {
                banners = banners.child(
                    opening("open-spinner", cx)
                        .mt_2()
                        .px_3()
                        .py_1p5()
                        .r_input()
                        .bg(rgb(pal().panel)),
                );
            }
        }
        if let Some(s) = w.sessions.iter().find(|s| s.archived && w.is_open(s)) {
            let sid = s.id.clone();
            banners = banners.child(
                callout(pal().muted, IconName::Archive)
                    .child(
                        div()
                            .flex_1()
                            .text_color(rgb(pal().muted))
                            .child("当前会话已归档"),
                    )
                    .child(ghost("restore-session", "恢复会话").on_click(
                        cx.listener(move |app, _, _, cx| app.archive(id, &sid, false, cx)),
                    )),
            );
        }
        if let Status::Failed(msg) = &w.status {
            banners = banners.child(
                callout(pal().danger, IconName::CircleAlert)
                    .gap_3()
                    .child(
                        div()
                            .id("process-error")
                            .flex_1()
                            .min_w_0()
                            .max_h(rems(5.25))
                            .overflow_y_scroll()
                            .child(msg.clone()),
                    )
                    .child(copy_error("process", msg, cx))
                    .child(primary("restart", "重启").on_click(cx.listener(
                        move |this, _, _, cx| {
                            this.restart(id, cx);
                            this.notify(Dirty::ALL, cx);
                        },
                    ))),
            );
        }
        if let Some(err) = &w.error {
            banners =
                banners.child(
                    callout(pal().danger, IconName::CircleAlert)
                        .child(
                            div()
                                .id("error-message")
                                .flex_1()
                                .min_w_0()
                                .max_h(rems(5.25))
                                .overflow_y_scroll()
                                .child(err.clone()),
                        )
                        .when_some(w.failed_open().map(str::to_owned), |d, path| {
                            d.child(ghost("retry-open", "重试打开").on_click(cx.listener(
                                move |app, _, _, cx| {
                                    app.open_session(id, path.clone(), cx);
                                    app.notify(Dirty::ALL, cx);
                                },
                            )))
                        })
                        .child(copy_error("request", err, cx))
                        .child(icon_button("dismiss", IconName::Close, "关闭").on_click(
                            cx.listener(move |this, _, _, cx| {
                                if let Some(w) = this.workspaces.iter_mut().find(|w| w.id == id) {
                                    w.error = None;
                                    w.dismiss_open_error();
                                }
                                this.notify(Dirty::CHROME, cx);
                            }),
                        )),
                );
        }

        if w.composer.recoveries() > 0 {
            let count = w.composer.recoveries();
            banners = banners.child(
                callout(pal().accent, IconName::Info)
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .child(format!("有 {count} 条消息未确认送达")),
                    )
                    .child(
                        ghost("restore-unsent", "恢复到输入框").on_click(cx.listener(
                            move |this, _, window, cx| {
                                if let Some(w) = this.ws_mut(id) {
                                    if let Err(e) = w.composer.restore() {
                                        w.error = Some(e);
                                        this.notify(Dirty::CHROME, cx);
                                        return;
                                    }
                                    this.sync_editor(window, cx);
                                }
                                this.notify(Dirty::CHROME | Dirty::COMPOSER, cx);
                            },
                        )),
                    ),
            );
        }
        if w.composer.expanded {
            return div()
                .flex_1()
                .h_full()
                .bg(rgb(pal().bg))
                .flex()
                .flex_col()
                .min_w_0()
                .child(banners)
                .child(self.composer_view.clone())
                .into_any_element();
        }
        div()
            .flex_1()
            .h_full()
            .bg(rgb(pal().bg))
            .flex()
            .flex_col()
            .min_w_0()
            .child(banners)
            .child(self.thread_view.clone())
            .child(self.composer_view.clone())
            .into_any_element()
    }
}

fn copy_error(key: &str, text: &str, cx: &mut Context<DesktopApp>) -> impl IntoElement {
    let text = text.to_owned();
    ghost(SharedString::from(format!("copy-error-{key}")), "复制错误")
        .flex_none()
        .on_click(cx.listener(move |app, _, _, cx| {
            cx.write_to_clipboard(ClipboardItem::new_string(text.clone()));
            app.flash("已复制错误", cx);
        }))
}
