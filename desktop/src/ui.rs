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

use crate::app::{DesktopApp, Menu, SessionInfo, Status, View, Workspace};
use crate::motion;
use crate::scale::{
    CONTROL, CONTROL_SM, DOT, LOGO, ROW, TextScale as _, icon_button, icon_md, icon_sm, nav_button,
};
use crate::state::{Block, Item, Tone, ToolStatus, ToolView};

// A neutral, slightly cool dark palette with one accent: a softened Go blue.
// Surfaces step up in lightness from the window background to popovers.
pub(crate) const BG: u32 = 0x141416;
pub(crate) const SIDEBAR: u32 = 0x19191c;
pub(crate) const PANEL: u32 = 0x1f1f23;
pub(crate) const RAISED: u32 = 0x28282e;
pub(crate) const HOVER: u32 = 0x25252a;
pub(crate) const SELECTED: u32 = 0x303038;
pub(crate) const BORDER: u32 = 0x2b2b31;
pub(crate) const BORDER_STRONG: u32 = 0x3d3d46;
pub(crate) const TEXT: u32 = 0xededf0;
pub(crate) const MUTED: u32 = 0xa0a0a9;
pub(crate) const FAINT: u32 = 0x74747d;
pub(crate) const ACCENT: u32 = 0x4cc3ec;
pub(crate) const ACCENT_FG: u32 = 0x05171e;
pub(crate) const OK: u32 = 0x5ad19a;
pub(crate) const WARN: u32 = 0xf2a65a;
pub(crate) const DANGER: u32 = 0xf07272;

/// `color` with the given alpha, for tinted backgrounds and borders.
pub(crate) fn tint(color: u32, alpha: u8) -> Rgba {
    rgba((color << 8) | alpha as u32)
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
        k.background = solid(BG);
        k.foreground = solid(TEXT);
        k.border = solid(BORDER);
        k.window_border = solid(BORDER);
        k.input = solid(BORDER_STRONG);
        k.ring = alpha(ACCENT, 0x99);
        k.caret = solid(ACCENT);
        k.selection = alpha(ACCENT, 0x48);
        k.accent = solid(SELECTED);
        k.accent_foreground = solid(TEXT);
        k.muted = solid(PANEL);
        k.muted_foreground = solid(MUTED);
        k.popover = solid(RAISED);
        k.popover_foreground = solid(TEXT);
        k.primary = solid(ACCENT);
        k.primary_hover = alpha(ACCENT, 0xe0);
        k.primary_active = alpha(ACCENT, 0xc8);
        k.primary_foreground = solid(ACCENT_FG);
        k.secondary = solid(PANEL);
        k.secondary_hover = solid(HOVER);
        k.secondary_active = solid(SELECTED);
        k.secondary_foreground = solid(TEXT);
        k.danger = solid(DANGER);
        k.warning = solid(WARN);
        k.success = solid(OK);
        k.link = solid(ACCENT);
        k.link_hover = alpha(ACCENT, 0xd0);
        k.link_active = alpha(ACCENT, 0xb0);
        k.list_hover = solid(HOVER);
        k.list_active = solid(SELECTED);
        k.list_active_border = solid(ACCENT);
        k.progress_bar = solid(ACCENT);
        k.scrollbar = alpha(0x000000, 0);
        k.scrollbar_thumb = alpha(0xffffff, 0x1c);
        k.scrollbar_thumb_hover = alpha(0xffffff, 0x36);
        k.title_bar = solid(BG);
        k.title_bar_border = solid(BORDER);
        k.overlay = alpha(0x000000, 0x99);
        t.radius = px(8.);
        t.radius_lg = px(12.);
    });
}

#[derive(Clone, Copy)]
struct ChatLayout {
    compact: bool,
    max_width: f32,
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
        .px_2()
        .rounded_md()
        .text_label()
        .text_color(rgb(MUTED))
        .cursor_pointer()
        .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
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
/// primary button.
pub(crate) fn outline(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .min_h(CONTROL)
        .px_3()
        .rounded_md()
        .border_1()
        .border_color(rgb(BORDER_STRONG))
        .text_label()
        .cursor_pointer()
        .hover(|s| s.bg(rgb(HOVER)))
        .child(label.into())
}

pub(crate) fn primary(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .min_h(CONTROL)
        .px_3()
        .rounded_md()
        .text_label()
        .font_weight(FontWeight::SEMIBOLD)
        .bg(rgb(ACCENT))
        .text_color(rgb(ACCENT_FG))
        .cursor_pointer()
        .hover(|s| s.opacity(0.88))
        .child(label.into())
}

pub(crate) fn status_dot(color: u32) -> Div {
    div().flex_none().size(DOT).rounded_full().bg(rgb(color))
}

/// A short keyboard hint such as `Ctrl N`.
pub(crate) fn kbd(keys: &'static str) -> Div {
    div()
        .flex_none()
        .px_1()
        .rounded_sm()
        .border_1()
        .border_color(rgb(BORDER))
        .text_meta()
        .text_color(rgb(FAINT))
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
        .rounded_lg()
        .bg(tint(color, 0x16))
        .border_1()
        .border_color(tint(color, 0x3a))
        .text_label()
        .child(icon_sm(icon).text_color(rgb(color)).flex_none())
}

/// The goPi mark: the π glyph on the accent color.
pub(crate) fn logo(size: Rems) -> Div {
    div()
        .flex_none()
        .size(size)
        .rounded_md()
        .bg(rgb(ACCENT))
        .text_color(rgb(ACCENT_FG))
        .font_weight(FontWeight::BOLD)
        .flex()
        .items_center()
        .justify_center()
        .child("π")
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
            .bg(rgb(BG))
            .text_color(rgb(TEXT))
            .text_body()
            .child(zoom)
            .child(self.render_title_bar(window, cx))
            .child(
                div()
                    .flex_1()
                    .min_h_0()
                    .flex()
                    .when(self.view == View::Chat, |d| {
                        d.child(self.render_sidebar(cx))
                    })
                    .child(main),
            )
    }
}

impl DesktopApp {
    fn render_title_bar(&self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let controls = 3. * f32::from(gpui_kit::component::TITLE_BAR_HEIGHT);
        let collapsed = self.view == View::Chat && self.config.sidebar_collapsed;
        let left_w = self.metrics.left(collapsed);
        let right_w = (f32::from(window.viewport_size().width) - left_w - controls).max(0.);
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
            motion::fade(
                SharedString::from(format!("feedback-{text}")),
                div()
                    .flex_none()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .px_2()
                    .py_0p5()
                    .rounded_full()
                    .bg(rgb(RAISED))
                    .whitespace_nowrap()
                    .text_label()
                    .text_color(rgb(TEXT))
                    .child(text),
            )
        });
        if self.view == View::Settings {
            right = right
                .child(div().font_weight(FontWeight::MEDIUM).child("设置"))
                .child(div().flex_1())
                .children(feedback);
        } else if let Some(w) = self.current_ws() {
            let title = w
                .session_name
                .clone()
                .or_else(|| {
                    w.sessions
                        .iter()
                        .find(|s| w.is_open(s))
                        .map(|s| s.title.clone())
                })
                .unwrap_or_else(|| "新会话".into());
            let waiting = w.view.retry.is_some() || w.view.approval_pending();
            let state = if w.view.approval_pending() {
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
            right = right
                .child(
                    div()
                        .flex_none()
                        .max_w(px((right_w * 0.32).min(160. + self.metrics.extra * 18.)))
                        .truncate()
                        .text_color(rgb(MUTED))
                        .child(w.entry.name.clone()),
                )
                .child(icon_sm(IconName::ChevronRight).text_color(rgb(FAINT)))
                .child(
                    div()
                        .min_w_0()
                        .font_weight(FontWeight::MEDIUM)
                        .truncate()
                        .child(title),
                )
                .child(div().flex_1())
                .children(feedback)
                .when(!state.is_empty(), |d| {
                    let dot = status_dot(if waiting { WARN } else { ACCENT });
                    d.child(
                        div()
                            .id("title-state")
                            .flex_none()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .px_2()
                            .py_0p5()
                            .rounded_full()
                            .bg(tint(if waiting { WARN } else { ACCENT }, 0x18))
                            .whitespace_nowrap()
                            .text_label()
                            .text_color(rgb(if waiting { WARN } else { TEXT }))
                            .map(|d| {
                                if waiting {
                                    d.child(dot)
                                } else {
                                    d.child(motion::pulse("title-pulse", dot))
                                }
                            })
                            .child(state),
                    )
                });
        } else {
            right = right.child(div().flex_1()).children(feedback);
        }
        TitleBar::new()
            .on_close_window(cx.listener(|app, _, window, cx| {
                if app.request_exit(window.window_handle(), cx) {
                    window.remove_window();
                }
            }))
            .h(px(40. + self.metrics.extra * 2.))
            .pl(px(0.))
            .bg(rgb(BG))
            .border_color(rgb(BORDER))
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
                    .bg(rgb(SIDEBAR))
                    .border_r_1()
                    .border_color(rgb(BORDER))
                    .child(logo(LOGO).text_meta())
                    .when(!collapsed, |d| {
                        d.child(div().font_weight(FontWeight::SEMIBOLD).child("goPi"))
                    }),
            )
            .child(right)
            .into_any_element()
    }

    fn render_main(&mut self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let Some(w) = self.current_ws() else {
            return div()
                .flex_1()
                .flex()
                .flex_col()
                .items_center()
                .justify_center()
                .gap_3()
                .child(logo(rems(3.)).rounded_xl().text_title().mb_2())
                .child(
                    div()
                        .text_title()
                        .font_weight(FontWeight::SEMIBOLD)
                        .child("欢迎使用 goPi"),
                )
                .child(
                    div()
                        .max_w(rems(26.))
                        .text_center()
                        .text_color(rgb(MUTED))
                        .child("添加一个文件夹作为工作区，goPi 会在里面读写文件、运行命令。"),
                )
                .child(
                    primary("empty-add", "添加文件夹")
                        .mt_2()
                        .child(icon_sm(IconName::FolderPlus))
                        .on_click(cx.listener(|this, _, _, cx| this.add_folder(cx))),
                )
                .into_any_element();
        };
        let id = w.id;
        let sidebar = self.metrics.left(self.config.sidebar_collapsed);
        let layout = ChatLayout {
            max_width: self
                .metrics
                .column
                .min((f32::from(window.rem_size()) * 60.).max(860.)),
            compact: f32::from(window.viewport_size().width) - sidebar
                < f32::from(window.rem_size()) * 32.,
        };
        let mut banners = layout.column().flex().flex_col();
        if w.slow_open() {
            banners = banners.child(
                callout(WARN, IconName::TriangleAlert)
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
                                    cx.notify();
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
            let opening = |key: &'static str| {
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child(motion::spinner(key, MUTED))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .child(format!("正在打开会话… {title}")),
                    )
            };
            if w.view.items.is_empty() && (w.show_open_hint() || w.slow_open()) {
                return div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .items_center()
                    .justify_center()
                    .gap_2()
                    .when(w.show_open_hint(), |d| {
                        d.child(opening("open-spinner-empty"))
                    })
                    .child(banners)
                    .into_any_element();
            }
            if w.show_open_hint() {
                banners = banners.child(
                    opening("open-spinner")
                        .mt_2()
                        .px_3()
                        .py_1p5()
                        .rounded_lg()
                        .bg(rgb(PANEL)),
                );
            }
        }
        if let Some(s) = w.sessions.iter().find(|s| s.archived && w.is_open(s)) {
            let sid = s.id.clone();
            banners = banners.child(
                callout(MUTED, IconName::Archive)
                    .child(
                        div()
                            .flex_1()
                            .text_color(rgb(MUTED))
                            .child("当前会话已归档"),
                    )
                    .child(ghost("restore-session", "恢复会话").on_click(
                        cx.listener(move |app, _, _, cx| app.archive(id, &sid, false, cx)),
                    )),
            );
        }
        if let Status::Failed(msg) = &w.status {
            banners = banners.child(
                callout(DANGER, IconName::CircleAlert)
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
                            cx.notify();
                        },
                    ))),
            );
        }
        if let Some(err) = &w.error {
            banners =
                banners.child(
                    callout(DANGER, IconName::CircleAlert)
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
                                    cx.notify();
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
                                cx.notify();
                            }),
                        )),
                );
        }

        if w.composer.recoveries() > 0 {
            let count = w.composer.recoveries();
            banners = banners.child(
                callout(ACCENT, IconName::Info)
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
                                        cx.notify();
                                        return;
                                    }
                                    this.sync_editor(window, cx);
                                }
                                cx.notify();
                            },
                        )),
                    ),
            );
        }
        if w.composer.expanded {
            return div()
                .flex_1()
                .flex()
                .flex_col()
                .min_w_0()
                .child(banners)
                .child(self.render_composer(layout, window, cx))
                .into_any_element();
        }
        let thread = self.render_thread(layout, cx);
        let composer = self.render_composer(layout, window, cx);
        div()
            .flex_1()
            .h_full()
            .flex()
            .flex_col()
            .min_w_0()
            .child(banners)
            .child(thread)
            .child(composer)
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
