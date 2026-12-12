//! 渲染：标题栏（和侧栏、对话区连成一体）/ 侧栏（工作区 ▸ 会话）│ 对话 │ 输入栏（docs/desktop-prototype.md 第 3 节）。
//! 设置页在 settings.rs，换掉对话区的位置。
//!
//! 界面全由 `DesktopApp` 的状态算出来，事件只改状态（app.rs），这里不改任何东西，只把点击转成 app.rs 的方法。
//! 配色照原型：深色底，强调色是素白（#e8e8e8，上面的字用深色）。
//! 遵守 UI Hub `agent-workspace` 配方的两条约束：工具卡片只往前走（活动只追加）；每块区域只有一个实心主按钮
//! （输入栏的发送、审批卡片的"允许"）。

use gpui_kit::assets::IconName;
use gpui_kit::component::button::ButtonVariant;
use gpui_kit::component::input::{Input, InputState, Textarea};
use gpui_kit::component::menu::{DropdownMenu, PopupMenuItem};
use gpui_kit::component::tooltip::Tooltip;
use gpui_kit::component::{Icon, Sizable, TitleBar, WindowExt};
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;

use crate::app::{DesktopApp, Menu, SessionInfo, Status, View, Workspace};
use crate::scale::{
    CONTROL, CONTROL_SM, DOT, LOGO, ROW, TextScale as _, icon_button, icon_md, icon_sm, nav_button,
};
use crate::state::{Block, Item, Tone, ToolStatus, ToolView};

// 配色（原型的深色主题，强调色素白）。
pub(crate) const BG: u32 = 0x141414;
pub(crate) const SIDEBAR: u32 = 0x1a1a1a;
pub(crate) const PANEL: u32 = 0x1f1f1f;
pub(crate) const HOVER: u32 = 0x262626;
pub(crate) const BORDER: u32 = 0x2c2c2c;
pub(crate) const TEXT: u32 = 0xe8e8e8;
pub(crate) const MUTED: u32 = 0xa6a6a6;
pub(crate) const FAINT: u32 = 0x828282;
pub(crate) const ACCENT: u32 = 0xe8e8e8;
pub(crate) const ACCENT_FG: u32 = 0x141414;
pub(crate) const OK: u32 = 0x6fcf97;
pub(crate) const WARN: u32 = 0xf0a35e;
pub(crate) const DANGER: u32 = 0xef6b6b;

// 整个聊天区共用同一套宽度和留白。可用宽度由父容器决定，不用窗口坐标推算水平偏移。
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

/// 一个可点击的文字按钮（次要样式）。
pub(crate) fn ghost(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .min_h(CONTROL_SM)
        .px_2()
        .rounded_md()
        .text_label()
        .text_color(rgb(MUTED))
        .cursor_pointer()
        .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
        .child(label.into())
}

/// 实心主按钮（每块区域只有一个）。
pub(crate) fn primary(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .min_h(CONTROL)
        .px_3()
        .rounded_md()
        .text_label()
        .font_weight(FontWeight::SEMIBOLD)
        .bg(rgb(ACCENT))
        .text_color(rgb(ACCENT_FG))
        .cursor_pointer()
        .hover(|s| s.opacity(0.85))
        .child(label.into())
}

pub(crate) fn status_dot(color: u32) -> Div {
    div().size(DOT).rounded_full().bg(rgb(color))
}

fn disclosure(open: bool) -> Icon {
    icon_sm(if open {
        IconName::ChevronDown
    } else {
        IconName::ChevronRight
    })
}

fn fmt_ms(ms: u64) -> String {
    if ms < 60_000 {
        format!("{:.1} 秒", ms as f64 / 1000.0)
    } else {
        format!("{} 分 {} 秒", ms / 60_000, (ms % 60_000) / 1000)
    }
}

fn fmt_tokens(n: u64) -> String {
    if n >= 1000 {
        format!("{:.1}k", n as f64 / 1000.0)
    } else {
        n.to_string()
    }
}

/// 截断过长的文字（工具结果默认只显示开头，展开也最多这么多，避免一次排版几万行）。
fn clip(s: &str, max: usize) -> String {
    if s.chars().count() <= max {
        return s.to_string();
    }
    let head: String = s.chars().take(max).collect();
    format!("{head}\n…（还有 {} 个字符）", s.chars().count() - max)
}

/// 工具卡片标题里的一句话摘要：路径、命令或搜索词。
fn tool_summary(t: &ToolView) -> String {
    for k in ["path", "command", "pattern"] {
        if let Some(v) = t.args.get(k).and_then(|v| v.as_str()) {
            return v.lines().next().unwrap_or("").chars().take(80).collect();
        }
    }
    String::new()
}

impl Render for DesktopApp {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.ensure_input(window, cx);
        let owner = cx.weak_entity();
        // 在滚动列表之前捕获 Ctrl+滚轮，缩放时保持阅读位置。
        let zoom = canvas(
            |_, _, _| (),
            move |_, _, window, _| {
                window.on_mouse_event(move |ev: &ScrollEvent, phase, window, cx| {
                    if phase != DispatchPhase::Capture || !ev.modifiers.control {
                        return;
                    }
                    let dy = f32::from(ev.delta.pixel_delta(px(16.)).y);
                    if dy == 0. {
                        return;
                    }
                    let _ = owner.update(cx, |app, cx| app.zoom(if dy > 0. { 1 } else { -1 }, cx));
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
            .capture_key_down(
                cx.listener(|this, ev: &KeyDownEvent, window, cx| this.shortcut(ev, window, cx)),
            )
            .child(zoom)
            .child(self.render_title_bar(window))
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
    // ---- 标题栏 ----

    /// 自己画的标题栏：左边一段和侧栏同宽同色（品牌），右边是"工作区 › 会话"和运行状态，最右是系统的窗口按钮。
    /// 整条都是拖动区（Windows 的标题栏命中测试会吃掉点击），所以这里不放任何按钮。
    ///
    /// gpui-component 的 `TitleBar` 把我们的内容放进一个 `flex_shrink_0` 的容器，它会按内容撑宽，
    /// `min_w_0` / `truncate` 在这一层不起作用：会话标题一长，最小化、最大化、关闭按钮就被挤出窗口。
    /// 所以右段按窗口宽度给定宽度（减去侧栏和三个窗口按钮），标题在里面截断。
    fn render_title_bar(&self, window: &Window) -> AnyElement {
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
        if self.view == View::Settings {
            right = right.child(div().font_weight(FontWeight::MEDIUM).child("设置"));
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
                .child(div().flex_none().text_color(rgb(FAINT)).child("›"))
                .child(
                    div()
                        .min_w_0()
                        .font_weight(FontWeight::MEDIUM)
                        .truncate()
                        .child(title),
                )
                .child(div().flex_1())
                .when_some(self.feedback.clone(), |d, text| {
                    d.child(
                        div()
                            .flex_none()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child(text),
                    )
                })
                .when(!state.is_empty(), |d| {
                    d.child(
                        div()
                            .flex_none()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .whitespace_nowrap()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child(status_dot(
                                if w.view.retry.is_some() || w.view.approval_pending() {
                                    WARN
                                } else {
                                    OK
                                },
                            ))
                            .child(state),
                    )
                });
        }
        TitleBar::new()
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
                    .child(
                        div()
                            .size(LOGO)
                            .rounded_md()
                            .bg(rgb(ACCENT))
                            .text_color(rgb(ACCENT_FG))
                            .text_meta()
                            .font_weight(FontWeight::BOLD)
                            .flex()
                            .items_center()
                            .justify_center()
                            .child("π"),
                    )
                    .when(!collapsed, |d| {
                        d.child(div().font_weight(FontWeight::SEMIBOLD).child("goPi"))
                    }),
            )
            .child(right)
            .into_any_element()
    }

    // ---- 侧栏 ----

    fn render_sidebar(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let current = self.current;
        let collapsed = self.config.sidebar_collapsed;
        let toggle = nav_button(
            "toggle-sidebar",
            if collapsed {
                IconName::PanelLeftOpen
            } else {
                IconName::PanelLeftClose
            },
            if collapsed {
                "展开侧栏  Ctrl+B"
            } else {
                "收起侧栏  Ctrl+B"
            },
        )
        .on_click(cx.listener(|app, _, _, cx| {
            app.config.sidebar_collapsed = !app.config.sidebar_collapsed;
            app.save_config();
            cx.notify();
        }));
        if collapsed {
            return div()
                .w(px(self.metrics.rail))
                .flex_none()
                .bg(rgb(SIDEBAR))
                .h_full()
                .border_r_1()
                .border_color(rgb(BORDER))
                .py_3()
                .flex()
                .flex_col()
                .items_center()
                .gap_3()
                .child(toggle)
                .when_some(current, |d, id| {
                    d.child(
                        nav_button("rail-new", IconName::SquarePen, "新建会话  Ctrl+N").on_click(
                            cx.listener(move |app, _, _, cx| {
                                app.new_session(id, cx);
                                cx.notify();
                            }),
                        ),
                    )
                })
                .child(div().flex_1())
                .child(
                    nav_button("rail-settings", IconName::Settings, "设置").on_click(cx.listener(
                        |app, _, _, cx| {
                            app.open_settings(cx);
                            cx.notify();
                        },
                    )),
                )
                .into_any_element();
        }
        let mut list = div()
            .id("ws-list")
            .flex()
            .flex_col()
            .flex_1()
            .overflow_y_scroll()
            .px_2()
            .gap_1();
        for w in &self.workspaces {
            list = list.child(self.render_workspace(w, current == Some(w.id), cx));
        }
        if let Some(e) = &self.config_error {
            list = list.child(
                div()
                    .px_2()
                    .py_2()
                    .text_label()
                    .text_color(rgb(DANGER))
                    .child(format!(
                        "{e}（修好或删掉这个文件后重启；在此之前不会写入它）"
                    )),
            );
        }
        if self.workspaces.is_empty() {
            list = list.child(
                div()
                    .px_2()
                    .py_4()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("点击上方的文件夹图标添加工作区。"),
            );
        }
        div()
            .w(px(self.metrics.sidebar))
            .flex_shrink_0()
            .h_full()
            .flex()
            .flex_col()
            .bg(rgb(SIDEBAR))
            .border_r_1()
            .border_color(rgb(BORDER))
            .child(
                div()
                    .pl_3()
                    .pr_2()
                    .py_2()
                    .flex()
                    .items_center()
                    .gap_1()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child(div().flex_1().font_weight(FontWeight::MEDIUM).child(
                        if self.show_archived {
                            "已归档会话"
                        } else {
                            "工作区"
                        },
                    ))
                    .child(
                        nav_button(
                            "archive-list",
                            if self.show_archived {
                                IconName::ArrowLeft
                            } else {
                                IconName::Archive
                            },
                            if self.show_archived {
                                "返回会话列表"
                            } else {
                                "查看归档会话"
                            },
                        )
                        .on_click(cx.listener(|app, _, _, cx| {
                            app.show_archived = !app.show_archived;
                            app.rename = None;
                            cx.notify();
                        })),
                    )
                    .child(
                        nav_button("add-folder", IconName::FolderPlus, "添加工作区")
                            .on_click(cx.listener(|app, _, _, cx| app.add_folder(cx))),
                    )
                    .child(toggle),
            )
            .child(
                div()
                    .px_2()
                    .pb_2()
                    .child(Input::new(&self.search).small().h(CONTROL).cleanable(true)),
            )
            .when_some(self.rename.as_ref(), |d, (id, path, input)| {
                let (id, path, input) = (*id, path.clone(), input.clone());
                d.child(
                    div()
                        .px_2()
                        .pb_2()
                        .child(Input::new(&input).small().h(CONTROL))
                        .child(
                            div()
                                .flex()
                                .justify_end()
                                .child(ghost("cancel-name", "取消").on_click(cx.listener(
                                    |app, _, _, cx| {
                                        app.rename = None;
                                        cx.notify();
                                    },
                                )))
                                .child(ghost("save-name", "保存名称").on_click(cx.listener(
                                    move |app, _, _, cx| {
                                        app.session_action(
                                            id,
                                            &path,
                                            Some(input.read(cx).value().to_string()),
                                            cx,
                                        );
                                    },
                                ))),
                        ),
                )
            })
            .child(list)
            .child(
                div()
                    .px_2()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .child(
                        div()
                            .id("open-settings")
                            .flex()
                            .items_center()
                            .gap_2()
                            .px_2()
                            .min_h(ROW)
                            .rounded_md()
                            .cursor_pointer()
                            .text_color(rgb(MUTED))
                            .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                            .child(icon_md(IconName::Settings))
                            .child("设置")
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.open_settings(cx);
                                cx.notify();
                            })),
                    ),
            )
            .into_any_element()
    }

    fn render_workspace(
        &self,
        w: &Workspace,
        is_current: bool,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let id = w.id;
        let missing = w.status == Status::Missing;
        let status = match &w.status {
            Status::Starting => Some((WARN, "正在启动")),
            Status::Missing => Some((DANGER, "文件夹不存在")),
            Status::Failed(_) => Some((DANGER, "进程已退出")),
            Status::Ready if !w.expanded && w.view.running => Some((OK, "运行中")),
            _ => None,
        };
        let path = w.entry.path.display().to_string();
        let tip = match status {
            Some((_, label)) => format!("{label}\n{path}"),
            None => path,
        };
        let group_name = SharedString::from(format!("workspace-{id}"));
        let owner = cx.weak_entity();
        let folder = w.entry.path.clone();
        let can_up = self.workspaces.first().is_some_and(|w| w.id != id);
        let can_down = self.workspaces.last().is_some_and(|w| w.id != id);
        let actions = icon_button("workspace-actions", IconName::Ellipsis, "工作区操作")
            .dropdown_menu_with_anchor(Anchor::TopRight, move |menu, _, _| {
                let owner = owner.clone();
                let folder = folder.clone();
                let mut menu = menu.item(PopupMenuItem::new("打开工作区目录").on_click(
                    move |_, _, cx| {
                        if folder.is_dir() {
                            cx.open_with_system(&folder);
                        }
                    },
                ));
                for (label, step, enabled) in [("上移", -1, can_up), ("下移", 1, can_down)] {
                    if enabled {
                        let reorder = owner.clone();
                        menu = menu.item(PopupMenuItem::new(label).on_click(move |_, _, cx| {
                            let _ = reorder.update(cx, |app, cx| app.reorder(id, step, cx));
                        }));
                    }
                }
                menu.item(PopupMenuItem::new("移除工作区").danger().on_click(
                    move |_, window, cx| {
                        let _ = owner.update(cx, |app, cx| {
                            app.confirm_removal(Removal::Workspace(id), window, cx);
                        });
                    },
                ))
            });
        let header = div()
            .id(group_name.clone())
            .group(group_name.clone())
            .flex()
            .items_center()
            .min_h(ROW)
            .px_1()
            .rounded_md()
            .when(is_current, |d| d.bg(rgb(PANEL)))
            .hover(|s| s.bg(rgb(HOVER)))
            .child(
                icon_button(
                    "disclosure",
                    if w.expanded {
                        IconName::ChevronDown
                    } else {
                        IconName::ChevronRight
                    },
                    if w.expanded {
                        "折叠会话"
                    } else {
                        "展开会话"
                    },
                )
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.toggle_expanded(id);
                    cx.notify();
                })),
            )
            .child(
                div()
                    .id("workspace-name")
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .items_center()
                    .gap_2()
                    .py_1()
                    .cursor_pointer()
                    .text_color(rgb(if is_current { TEXT } else { MUTED }))
                    .font_weight(FontWeight::MEDIUM)
                    .child(div().truncate().child(w.entry.name.clone()))
                    .when_some(status, |d, (color, _)| {
                        d.child(status_dot(color).flex_shrink_0())
                    })
                    .tooltip(move |window, cx| Tooltip::new(tip.clone()).build(window, cx))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.select(id, cx);
                        cx.notify();
                    })),
            )
            .when(!missing && !self.show_archived, |d| {
                d.child(
                    icon_button("new-session", IconName::Plus, "新建会话").on_click(cx.listener(
                        move |this, _, _, cx| {
                            this.new_session(id, cx);
                            cx.notify();
                        },
                    )),
                )
            })
            .child(
                div()
                    .flex_shrink_0()
                    .when(!is_current, |d| {
                        d.invisible().group_hover(group_name, |s| s.visible())
                    })
                    .child(actions),
            );
        let mut group = div().flex().flex_col().gap_1().child(header);
        let query = self.search.read(cx).value().trim().to_lowercase();
        if (w.expanded || !query.is_empty()) && !missing {
            let mut sessions = div()
                .flex()
                .flex_col()
                .ml_2()
                .pl_1()
                .border_l_1()
                .border_color(rgb(BORDER))
                .gap_0p5();
            if !self.show_archived
                && query.is_empty()
                && w.status == Status::Ready
                && w.session_file.is_none()
                && !w.sessions.iter().any(|s| w.is_open(s))
            {
                sessions = sessions.child(self.session_row(w, None, true, cx));
            }
            let visible = visible_sessions(
                &w.sessions,
                &query,
                &self.config.pinned_sessions,
                self.show_archived,
            );
            if visible.is_empty() && (!query.is_empty() || self.show_archived) {
                sessions = sessions.child(div().text_label().text_color(rgb(FAINT)).child(
                    if query.is_empty() {
                        "暂无归档会话"
                    } else {
                        "无匹配会话"
                    },
                ));
            }
            for s in visible {
                let active = w.is_open(s);
                sessions = sessions.child(self.session_row(w, Some(s), active, cx));
            }
            group = group.child(sessions);
        }
        group
    }

    fn session_row(
        &self,
        workspace: &Workspace,
        session: Option<&SessionInfo>,
        active: bool,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let ws = workspace.id;
        let running = active && workspace.phase().is_some();
        let selected = active && self.current == Some(ws);
        let pinned = session.is_some_and(|s| self.config.pinned_sessions.contains(&s.path));
        let mut title = session.map_or("新会话", |s| s.title.as_str()).to_owned();
        if pinned {
            title.insert_str(0, "★ ");
        }
        let finished = workspace
            .view
            .last_settled
            .as_ref()
            .filter(|_| active && !selected && !running)
            .map(|s| {
                if s.aborted {
                    ("已停止", MUTED)
                } else if s.error_message.is_some() {
                    ("出错", DANGER)
                } else {
                    ("已完成", OK)
                }
            });
        let path = session.map(|s| s.path.clone());
        let key = SharedString::from(format!(
            "s-{ws}-{}",
            session.map_or("new", |s| s.id.as_str())
        ));
        div()
            .id(key.clone())
            .group(key.clone())
            .flex()
            .items_center()
            .pr_1()
            .min_h(CONTROL)
            .rounded_md()
            .text_label()
            .text_color(rgb(if selected { TEXT } else { MUTED }))
            .when(selected, |d| d.bg(rgb(HOVER)))
            .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
            .child(
                div()
                    .id("open")
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_2()
                    .py_1()
                    .cursor_pointer()
                    .when(running, |d| {
                        d.child(
                            status_dot(if workspace.view.approval_pending() {
                                WARN
                            } else {
                                OK
                            })
                            .flex_shrink_0(),
                        )
                        .child(
                            div()
                                .text_color(rgb(MUTED))
                                .whitespace_nowrap()
                                .child(workspace.phase().unwrap_or_default()),
                        )
                    })
                    .when_some(finished, |d, (label, color)| {
                        d.child(
                            div()
                                .text_color(rgb(color))
                                .whitespace_nowrap()
                                .child(label),
                        )
                    })
                    .tooltip({
                        let full = title.clone();
                        move |window, cx| Tooltip::new(full.clone()).build(window, cx)
                    })
                    .child(div().flex_1().min_w_0().truncate().child(title))
                    .when_some(session.filter(|s| !running && s.modified > 0), |d, s| {
                        d.child(
                            div()
                                .flex_none()
                                .text_color(rgb(FAINT))
                                .text_meta()
                                .child(crate::display::modified(s.modified)),
                        )
                    })
                    .on_click(cx.listener(move |this, _, _, cx| {
                        if let Some(path) = &path {
                            this.open_session(ws, path.clone(), cx);
                        } else {
                            this.select(ws, cx);
                        }
                        cx.notify();
                    })),
            )
            .when_some(session, |row, s| {
                let target = Removal::Session(ws, s.id.clone());
                let path = s.path.clone();
                let title = s.title.clone();
                let sid = s.id.clone();
                let archived = s.archived;
                let owner = cx.weak_entity();
                let actions = icon_button("session-actions", IconName::Ellipsis, "会话操作")
                    .dropdown_menu_with_anchor(Anchor::TopRight, move |menu, _, _| {
                        let pin = owner.clone();
                        let p = path.clone();
                        let menu = menu.item(
                            PopupMenuItem::new(if pinned { "取消置顶" } else { "置顶" }).on_click(
                                move |_, _, cx| {
                                    let _ = pin.update(cx, |app, cx| {
                                        if !app.config.pinned_sessions.remove(&p) {
                                            app.config.pinned_sessions.insert(p.clone());
                                        }
                                        app.save_config();
                                        cx.notify();
                                    });
                                },
                            ),
                        );
                        if running {
                            return menu;
                        }
                        let menu = if selected {
                            let archive = owner.clone();
                            let target_id = sid.clone();
                            let rename = owner.clone();
                            let export = owner.clone();
                            let p = path.clone();
                            let q = path.clone();
                            let title = title.clone();
                            menu.item(PopupMenuItem::new("重命名").on_click(
                                move |_, window, cx| {
                                    let _ = rename.update(cx, |app, cx| {
                                        let input = cx.new(|cx| {
                                            InputState::new(window, cx).default_value(title.clone())
                                        });
                                        app.rename = Some((ws, p.clone(), input));
                                        cx.on_next_frame(window, |app, window, cx| {
                                            if let Some((_, _, input)) = &app.rename {
                                                input.update(cx, |s, cx| {
                                                    s.focus(window, cx);
                                                    s.select_all(window, cx);
                                                });
                                            }
                                        });
                                        cx.notify();
                                    });
                                },
                            ))
                            .item(
                                PopupMenuItem::new("导出 Markdown").on_click(move |_, _, cx| {
                                    let _ = export
                                        .update(cx, |app, cx| app.session_action(ws, &q, None, cx));
                                }),
                            )
                            .item(
                                PopupMenuItem::new(if archived {
                                    "恢复会话"
                                } else {
                                    "归档会话"
                                })
                                .on_click(move |_, _, cx| {
                                    let _ = archive.update(cx, |app, cx| {
                                        app.archive(ws, &target_id, !archived, cx)
                                    });
                                }),
                            )
                        } else {
                            menu
                        };
                        let remove = owner.clone();
                        let target = target.clone();
                        menu.item(PopupMenuItem::new("删除会话").danger().on_click(
                            move |_, window, cx| {
                                let _ = remove.update(cx, |app, cx| {
                                    app.confirm_removal(target.clone(), window, cx)
                                });
                            },
                        ))
                    });
                row.child(
                    div()
                        .flex_shrink_0()
                        .when(!selected, |d| {
                            d.invisible().group_hover(key, |s| s.visible())
                        })
                        .child(actions),
                )
            })
    }

    pub(crate) fn confirm_removal(
        &self,
        target: Removal,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let (id, title, action) = match &target {
            Removal::Workspace(id) => (*id, "移除工作区？", "移除工作区"),
            Removal::Session(id, _) => (*id, "删除会话？", "永久删除"),
        };
        let Some(workspace) = self.ws(id) else { return };
        let detail = match &target {
            Removal::Workspace(_) => {
                let name = &workspace.entry.name;
                let path = workspace.entry.path.display();
                let note = if workspace.view.running || workspace.view.compacting.is_some() {
                    "移除后会停止当前任务。你可以随时再次添加此文件夹。"
                } else {
                    "这会将该目录移出工作区列表。你可以随时再次添加。"
                };
                format!("{name}\n{path}\n\n{note}")
            }
            Removal::Session(_, session_id) => {
                let Some(session) = workspace.sessions.iter().find(|s| &s.id == session_id) else {
                    return;
                };
                let name = clip(session.title.lines().next().unwrap_or("会话"), 96);
                format!("「{name}」的历史记录将永久删除。")
            }
        };
        let owner = cx.weak_entity();
        window.open_alert_dialog(cx, move |alert, _, _| {
            let owner = owner.clone();
            let target = target.clone();
            alert
                .centered()
                .confirm()
                .title(title)
                .description(detail.clone())
                .cancel_text("取消")
                .ok_text(action)
                .ok_variant(ButtonVariant::Danger)
                .on_ok(move |_, _, cx| {
                    let _ = owner.update(cx, |app, cx| {
                        match &target {
                            Removal::Workspace(id) => app.remove_workspace(*id, cx),
                            Removal::Session(id, session_id) => {
                                app.delete_session(*id, session_id, cx)
                            }
                        }
                        cx.notify();
                    });
                    true
                })
        });
    }

    // ---- 对话区 ----

    fn render_main(&mut self, window: &Window, cx: &mut Context<Self>) -> AnyElement {
        let Some(w) = self.current_ws() else {
            return div()
                .flex_1()
                .flex()
                .flex_col()
                .items_center()
                .justify_center()
                .gap_3()
                .child(
                    div()
                        .text_title()
                        .font_weight(FontWeight::SEMIBOLD)
                        .child("goPi"),
                )
                .child(
                    div()
                        .text_color(rgb(MUTED))
                        .child("添加一个文件夹作为工作区：gopi 在里面读写文件、运行命令。"),
                )
                .child(
                    primary("empty-add", "+ 添加文件夹")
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
        if let Some(s) = w.sessions.iter().find(|s| s.archived && w.is_open(s)) {
            let sid = s.id.clone();
            banners = banners.child(
                div()
                    .flex()
                    .items_center()
                    .px_3()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("当前会话已归档")
                    .child(ghost("restore-session", "恢复会话").on_click(
                        cx.listener(move |app, _, _, cx| app.archive(id, &sid, false, cx)),
                    )),
            );
        }
        if let Status::Failed(msg) = &w.status {
            banners = banners.child(
                div()
                    .mt_2()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(rgba(0xef6b6b22))
                    .flex()
                    .items_center()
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
            banners = banners.child(
                div()
                    .mt_2()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(rgba(0xef6b6b18))
                    .text_label()
                    .flex()
                    .gap_3()
                    .child(
                        div()
                            .id("error-message")
                            .flex_1()
                            .min_w_0()
                            .max_h(rems(5.25))
                            .overflow_y_scroll()
                            .child(err.clone()),
                    )
                    .child(copy_error("request", err, cx))
                    .child(ghost("dismiss", "关闭").on_click(cx.listener(
                        move |this, _, _, cx| {
                            if let Some(w) = this.workspaces.iter_mut().find(|w| w.id == id) {
                                w.error = None;
                            }
                            cx.notify();
                        },
                    ))),
            );
        }

        if w.composer.recoveries() > 0 {
            banners = banners.child(
                ghost(
                    "restore-unsent",
                    format!(
                        "有 {} 条消息未确认，点击恢复到输入框",
                        w.composer.recoveries()
                    ),
                )
                .on_click(cx.listener(move |this, _, window, cx| {
                    if let Some(w) = this.ws_mut(id) {
                        w.composer.restore();
                        this.sync_editor(window, cx);
                    }
                    cx.notify();
                })),
            );
        }
        if w.composer.expanded {
            return div()
                .flex_1()
                .flex()
                .flex_col()
                .min_w_0()
                .child(banners)
                .child(self.render_composer(layout, cx))
                .into_any_element();
        }
        let thread = self.render_thread(layout, cx);
        let composer = self.render_composer(layout, cx);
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

    fn render_thread(&mut self, layout: ChatLayout, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let mut col = layout
            .column()
            .flex()
            .flex_col()
            .items_center()
            .gap_2()
            .py_1();
        if w.view.before > 0 {
            col = col.child(
                ghost(
                    "history-page",
                    if w.loading_page() {
                        "正在加载…".to_string()
                    } else {
                        format!("加载更早的消息（还有 {} 条）", w.view.before)
                    },
                )
                .on_click(cx.listener(|this, _, _, cx| {
                    this.history(None);
                    cx.notify();
                })),
            );
        }
        if w.view.items.is_empty() {
            let hint = match w.status {
                Status::Starting => "正在启动 gopi…",
                Status::Stopped => "gopi 还没启动，发消息时自动启动。",
                Status::Missing => "找不到这个文件夹。",
                Status::Failed(_) => "gopi 已退出，点上面的「重启」。",
                Status::Ready => {
                    "在下面输入消息开始。gopi 会在这个文件夹里读写文件、运行命令（默认先问你）。"
                }
            };
            col = col.child(
                div()
                    .w_full()
                    .min_w_0()
                    .text_center()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .text_title()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(w.entry.name.clone()),
                    )
                    .child(
                        div()
                            .text_label()
                            .text_color(rgb(FAINT))
                            .child(w.entry.path.display().to_string()),
                    )
                    .child(div().pt_2().text_color(rgb(MUTED)).child(hint)),
            );
        }
        let id = w.id;
        let owner = cx.weak_entity();
        let state = w.timeline.list.clone();
        let mut panel = div().flex_1().min_h_0().flex().flex_col();
        if w.view.before > 0 || w.view.items.is_empty() {
            panel = panel.child(col.when(w.view.items.is_empty(), |d| {
                d.flex_1().min_h_0().justify_center().overflow_hidden()
            }));
        }
        if !w.view.items.is_empty() {
            panel = panel.child(
                list(state.clone(), move |row, _, cx| {
                    owner
                        .update(cx, |this, cx| this.render_timeline_row(id, row, layout, cx))
                        .unwrap_or_else(|_| div().into_any_element())
                })
                .flex_1()
                .w_full()
                .min_h_0(),
            );
        }
        if let Some(e) = w
            .view
            .last_settled
            .as_ref()
            .and_then(|s| s.error_message.as_ref())
        {
            panel = panel.child(
                layout
                    .column()
                    .text_label()
                    .text_color(rgb(DANGER))
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .child(format!("运行出错：{e}")),
                    )
                    .child(copy_error("settled", e, cx)),
            );
        }
        let mut status = layout
            .column()
            .flex()
            .items_center()
            .gap_2()
            .text_label()
            .text_color(rgb(MUTED));
        if let Some(phase) = w.phase().filter(|_| !w.view.approval_pending()) {
            let mut label = phase.to_string();
            if let Some(retry) = &w.view.retry {
                label.push_str(&format!(
                    " · 第 {}/{} 次 · {} 秒",
                    retry.attempt,
                    retry.max_attempts,
                    retry
                        .until
                        .saturating_sub(crate::app::now_ms())
                        .div_ceil(1000)
                ));
            }
            if let Some(start) = w.view.task_started_at {
                label.push_str(&format!(
                    " · {} · {} 次工具调用",
                    fmt_ms(crate::app::now_ms().saturating_sub(start)),
                    w.view.tool_count
                ));
            }
            status = status
                .child(status_dot(if w.view.approval_pending() {
                    WARN
                } else {
                    OK
                }))
                .child(div().min_w_0().truncate().child(label));
        }
        if !state.is_following_tail() && !w.view.items.is_empty() {
            status = status
                .child(div().flex_1())
                .child(
                    ghost("latest", "↓ 回到最新").on_click(cx.listener(move |_, _, _, cx| {
                        state.set_follow_mode(FollowMode::Tail);
                        cx.notify();
                    })),
                );
        }
        panel.child(status).into_any_element()
    }

    fn render_timeline_row(
        &self,
        id: u64,
        row: usize,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(w) = self.ws(id) else {
            return div().into_any_element();
        };
        let Some(row) = w.timeline.rows.get(row) else {
            return div().into_any_element();
        };
        let summary = row.summary(&w.view);
        let grouped = summary.is_some();
        // GPUI List 直接定位行根元素。由全宽行内部的 flex 布局居中内容，让两侧留白也能滚动。
        let row_root = div().w_full().flex().justify_center();
        let mut line = layout
            .column()
            .py(px(6. + self.metrics.extra))
            .flex()
            .flex_col()
            .gap_2();
        if let Some(summary) = summary {
            let (first, range) = &row.parts[0];
            let key = format!(
                "activity-{id}-{}-{}-{}",
                w.view.history_id,
                w.timeline.stable(*first),
                range.start
            );
            let open = self.expanded.contains(&key);
            line = line.child(
                div()
                    .id(SharedString::from(key.clone()))
                    .flex()
                    .items_center()
                    .gap_1()
                    .min_h(CONTROL_SM)
                    .cursor_pointer()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .hover(|s| s.text_color(rgb(TEXT)))
                    .child(disclosure(open))
                    .child(summary)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(&key);
                        cx.notify();
                    })),
            );
            if !open {
                return row_root.child(line).into_any_element();
            }
        }
        for (i, range) in &row.parts {
            line = line.child(self.render_item(w, *i, range.clone(), grouped, cx));
        }
        row_root.child(line).into_any_element()
    }

    fn render_item(
        &self,
        w: &Workspace,
        i: usize,
        range: std::ops::Range<usize>,
        grouped: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        match &w.view.items[i] {
            Item::User {
                text,
                detail,
                timestamp,
            } => div()
                .flex()
                .justify_end()
                .child(
                    div()
                        .min_w_0()
                        .max_w(px(640. + self.metrics.extra * 48.))
                        .px_3()
                        .py_2()
                        .rounded_lg()
                        .bg(rgb(PANEL))
                        .child(if text.is_empty() {
                            "图片消息".to_owned()
                        } else {
                            text.clone()
                        })
                        .child(
                            div()
                                .mt_1()
                                .flex()
                                .justify_end()
                                .items_center()
                                .gap_1()
                                .text_meta()
                                .text_color(rgb(FAINT))
                                .child(crate::display::clock(*timestamp))
                                .when(!text.is_empty(), |d| {
                                    d.child(copy_button(i, text.clone(), cx))
                                })
                                .when(*timestamp > 0 && !w.view.running && w.can_submit(), |d| {
                                    let ts = *timestamp;
                                    d.child(
                                        icon_button(
                                            SharedString::from(format!("edit-{i}")),
                                            IconName::Pencil,
                                            "编辑并分支",
                                        )
                                        .on_click(
                                            cx.listener(move |app, _, _, cx| {
                                                app.edit_message(ts, cx)
                                            }),
                                        ),
                                    )
                                }),
                        )
                        .when_some(*detail, |d, index| d.child(self.render_detail(index, cx))),
                )
                .into_any_element(),
            Item::Assistant {
                timestamp,
                blocks,
                stop_reason,
                error_message,
                ..
            } => {
                let mut col = div().flex().flex_col().gap_2();
                for j in range.clone() {
                    let b = &blocks[j];
                    let child = match b {
                        Block::Text { text, done: true } if text.trim().is_empty() => continue,
                        Block::Text { text, done } => w.timeline.markdown(i, j, text, *done, cx),
                        Block::Thinking { text, done } => self.render_thinking(
                            format!(
                                "th-{}-{}-{}-{j}",
                                w.id,
                                w.view.history_id,
                                w.timeline.stable(i)
                            ),
                            text,
                            *done,
                            grouped,
                            cx,
                        ),
                        Block::Tool { tool_call_id } => match w.view.tools.get(tool_call_id) {
                            Some(t) => self.render_tool(t, grouped, cx),
                            None => div().into_any_element(),
                        },
                    };
                    col = col.child(child);
                }
                let body = blocks[range.clone()]
                    .iter()
                    .filter_map(|b| match b {
                        Block::Text { text, done: true } if !text.trim().is_empty() => {
                            Some(text.as_str())
                        }
                        _ => None,
                    })
                    .collect::<String>();
                if !body.is_empty() || error_message.is_some() {
                    col = col.child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1()
                            .text_meta()
                            .text_color(rgb(FAINT))
                            .child(crate::display::clock(*timestamp))
                            .when(!body.is_empty(), |d| {
                                d.child(copy_button(format!("{i}-{}", range.start), body, cx))
                            }),
                    );
                }
                if let Some(e) = error_message {
                    col = col.child(
                        div()
                            .text_label()
                            .text_color(rgb(DANGER))
                            .child(format!("出错：{e}"))
                            .child(copy_error(&format!("assistant-{i}"), e, cx)),
                    );
                } else if stop_reason.as_deref() == Some("aborted") {
                    col = col.child(div().text_label().text_color(rgb(MUTED)).child("已中断"));
                } else if stop_reason.as_deref() == Some("length") {
                    col = col.child(
                        div()
                            .text_label()
                            .text_color(rgb(WARN))
                            .child("回复达到长度上限，被截断"),
                    );
                }
                col.into_any_element()
            }
            Item::Notice {
                tone,
                text,
                detail,
                restore,
                ..
            } => {
                let color = match tone {
                    Tone::Ok => OK,
                    Tone::Warn => WARN,
                    Tone::Error => DANGER,
                };
                let key = format!("nt-{}-{}-{}", w.id, w.view.history_id, w.timeline.stable(i));
                let open = self.expanded.contains(&key);
                let mut row = div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .text_color(rgb(color))
                    .child(text.clone());
                if *tone == Tone::Error {
                    row = row.child(copy_error(&key, text, cx));
                }
                if detail.is_some() {
                    let k = key.clone();
                    row = row.child(
                        ghost(
                            SharedString::from(key.clone()),
                            if open { "收起" } else { "查看摘要" },
                        )
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.toggle(&k);
                            cx.notify();
                        })),
                    );
                }
                if let Some(r) = restore.clone() {
                    row = row.child(
                        ghost(SharedString::from(format!("{key}-r")), "放回输入框").on_click(
                            cx.listener(move |this, _, window, cx| {
                                this.restore_text(&r, window, cx)
                            }),
                        ),
                    );
                }
                let mut col = div().flex().flex_col().gap_1().child(row);
                if let (true, Some(d)) = (open, detail) {
                    col = col.child(
                        div()
                            .px_3()
                            .py_2()
                            .rounded_md()
                            .bg(rgb(PANEL))
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child(clip(d, 8000)),
                    );
                }
                col.into_any_element()
            }
            Item::Duration {
                ms,
                outcome,
                wait_ms,
                tokens,
                usage,
            } => {
                let mut t = format!("用时 {}", fmt_ms(*ms));
                if *tokens > 0 {
                    t.push_str(&format!(" · {tokens} tokens"));
                }
                if let Some(wm) = wait_ms {
                    t.push_str(&format!("（其中等待审批 {}）", fmt_ms(*wm)));
                }
                match *outcome {
                    Some("aborted") => t.push_str(" · 已中断"),
                    Some("error") => t.push_str(" · 出错"),
                    _ => {}
                }
                div()
                    .text_meta()
                    .text_color(rgb(FAINT))
                    .child(t)
                    .id(SharedString::from(format!("cost-{i}")))
                    .flex()
                    .items_center()
                    .gap_1()
                    .when(usage.sum() > 0, |d| {
                        let tip = format!(
                            "输入 {}   输出 {}\n缓存命中 {}   缓存写入 {}",
                            usage.input, usage.output, usage.cache_read, usage.cache_write
                        );
                        d.child(icon_sm(IconName::Info))
                            .tooltip(move |window, cx| Tooltip::new(tip.clone()).build(window, cx))
                    })
                    .into_any_element()
            }
        }
    }

    /// 思考块：完成后默认折叠，正在流式输出时展开。
    fn render_thinking(
        &self,
        key: String,
        text: &str,
        done: bool,
        grouped: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let key = if grouped { format!("group-{key}") } else { key };
        let open = !done || (grouped != self.expanded.contains(&key));
        let k = key.clone();
        div()
            .flex()
            .flex_col()
            .gap_1()
            .child(
                div()
                    .id(SharedString::from(key))
                    .text_label()
                    .text_color(rgb(MUTED))
                    .cursor_pointer()
                    .flex()
                    .items_center()
                    .gap_1()
                    .min_h(CONTROL_SM)
                    .hover(|s| s.text_color(rgb(TEXT)))
                    .child(disclosure(open))
                    .child(if done { "思考" } else { "思考中…" })
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(&k);
                        cx.notify();
                    })),
            )
            .when(open, |d| {
                d.child(
                    div()
                        .pl_3()
                        .border_l_2()
                        .border_color(rgb(BORDER))
                        .text_label()
                        .text_color(rgb(MUTED))
                        .child(clip(text, 20000)),
                )
            })
            .into_any_element()
    }

    /// 工具卡片：标题（名字、摘要、状态），等待审批时内嵌"允许 / 总是允许 / 拒绝"；点标题展开参数和结果。
    fn render_detail(&self, index: u64, cx: &mut Context<Self>) -> AnyElement {
        let mut col = div().flex().flex_col().gap_2();
        if let Some((_, text, images)) = self
            .current_ws()
            .and_then(|w| w.detail.as_ref())
            .filter(|(i, _, _)| *i == index)
        {
            if !text.is_empty() {
                col = col.child(
                    div()
                        .font_family("Consolas")
                        .text_label()
                        .child(clip(text, 12000)),
                );
            }
            for image in images {
                col = col.child(
                    img(image.clone())
                        .max_w(relative(1.))
                        .max_h(px(360.))
                        .object_fit(ObjectFit::Contain),
                );
            }
            if text.is_empty() && images.is_empty() {
                col = col.child("没有可显示的内容");
            }
        } else {
            col = col.child(
                ghost(SharedString::from(format!("detail-{index}")), "加载内容").on_click(
                    cx.listener(move |this, _, _, cx| {
                        this.history(Some(index));
                        cx.notify();
                    }),
                ),
            );
        }
        col.into_any_element()
    }

    fn render_tool(&self, t: &ToolView, grouped: bool, cx: &mut Context<Self>) -> AnyElement {
        let key = format!(
            "tool-{grouped}-{}-{}-{}",
            self.current.unwrap_or_default(),
            self.current_ws().map_or(0, |w| w.view.history_id),
            t.id
        );
        let open = grouped != self.expanded.contains(&key);
        let (label, color) = match t.status {
            ToolStatus::Pending => ("准备中", FAINT),
            ToolStatus::Waiting => ("等待审批", WARN),
            ToolStatus::Running => ("运行中", OK),
            ToolStatus::Success => ("完成", MUTED),
            ToolStatus::Error => ("失败", DANGER),
        };
        let mut status = label.to_string();
        if let Some(ms) = t.duration_ms {
            status.push_str(&format!(" · {}", fmt_ms(ms)));
        }
        let k = key.clone();
        let mut card = div()
            .flex()
            .flex_col()
            .rounded_md()
            .border_1()
            .border_color(rgb(if t.status == ToolStatus::Waiting {
                WARN
            } else {
                BORDER
            }))
            .child(
                div()
                    .id(SharedString::from(key))
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_3()
                    .py_1p5()
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(PANEL)))
                    .child(disclosure(open).text_color(rgb(MUTED)))
                    .child(
                        div()
                            .font_family("Consolas")
                            .text_label()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(t.name.clone()),
                    )
                    .child(
                        div()
                            .flex_1()
                            .truncate()
                            .font_family("Consolas")
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child(tool_summary(t)),
                    )
                    .child(div().text_label().text_color(rgb(color)).child(status))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(&k);
                        cx.notify();
                    })),
            );
        let output = if t.result_text.is_empty() {
            &t.partial_text
        } else {
            &t.result_text
        };
        if open {
            card = card.child(
                div()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .font_family("Consolas")
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child(clip(&t.args_text, 4000)),
            );
        }
        if open && let Some(index) = t.detail {
            if t.status == ToolStatus::Error
                && let Some((_, text, _)) = self
                    .current_ws()
                    .and_then(|w| w.detail.as_ref())
                    .filter(|(i, text, _)| *i == index && !text.is_empty())
            {
                card = card.child(copy_error(&t.id, text, cx));
            }
            card = card.child(self.render_detail(index, cx));
        }
        if open && t.status == ToolStatus::Error && !output.is_empty() {
            card = card.child(copy_error(&t.id, output, cx));
        }
        if open && !output.is_empty() {
            card = card.child(
                div()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .font_family("Consolas")
                    .text_label()
                    .text_color(rgb(if t.status == ToolStatus::Error {
                        DANGER
                    } else {
                        TEXT
                    }))
                    .child(clip(output, 12000)),
            );
        }
        card.into_any_element()
    }

    // ---- 输入栏 ----

    // 待审批操作独立于虚拟消息列表，避免后续输出把按钮推到视口外。
    fn render_approval(&self, t: &ToolView, cx: &mut Context<Self>) -> AnyElement {
        let (a, b, c) = (t.id.clone(), t.id.clone(), t.id.clone());
        let name = t.name.clone();
        let actions = div()
            .flex()
            .items_center()
            .gap_1()
            .px_2()
            .py_1()
            .child(status_dot(WARN).flex_none())
            .child(
                div()
                    .id("approval-name")
                    .flex_1()
                    .min_w_0()
                    .truncate()
                    .text_label()
                    .text_color(rgb(WARN))
                    .child(format!("审批 · {name}"))
                    .tooltip(move |window, cx| Tooltip::new(name.clone()).build(window, cx)),
            )
            .child(
                primary(SharedString::from(format!("ok-{a}")), "允许").on_click(cx.listener(
                    move |this, _, _, cx| {
                        this.approve(&a, "once");
                        cx.notify();
                    },
                )),
            )
            .child(
                ghost(SharedString::from(format!("al-{b}")), "总是允许").on_click(cx.listener(
                    move |this, _, _, cx| {
                        this.approve(&b, "always");
                        cx.notify();
                    },
                )),
            )
            .child(
                ghost(SharedString::from(format!("no-{c}")), "拒绝").on_click(cx.listener(
                    move |this, _, _, cx| {
                        this.approve(&c, "deny");
                        cx.notify();
                    },
                )),
            );
        div()
            .flex_none()
            .rounded_lg()
            .bg(rgb(PANEL))
            .border_1()
            .border_color(rgb(WARN))
            .child(
                div()
                    .id(SharedString::from(format!("approval-args-{}", t.id)))
                    .max_h(rems(5.5))
                    .overflow_y_scroll()
                    .px_3()
                    .py_1()
                    .font_family("Consolas")
                    .text_label()
                    .border_b_1()
                    .border_color(rgb(BORDER))
                    .child(t.args_text.clone()),
            )
            .child(actions)
            .into_any_element()
    }

    fn render_composer(&mut self, layout: ChatLayout, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let compact = layout.compact;
        let running = w.view.running;
        let empty = w.composer.draft().empty();
        let ready = w.can_submit();

        let mut queue = div()
            .id("message-queue")
            .max_h(rems(4.5))
            .overflow_y_scroll()
            .flex()
            .flex_col()
            .gap_0p5();
        for s in &w.view.queue_steering {
            queue = queue.child(
                div()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child(format!("插话（排队中）：{s}")),
            );
        }
        for s in &w.view.queue_follow_up {
            queue = queue.child(
                div()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child(format!("追加（排队中）：{s}")),
            );
        }

        // 左：模型 + 思考强度；右：审批模式、上下文、发送 / 停止。
        let model = w.model_label.clone().unwrap_or_else(|| "选择模型".into());
        let thinking = match w.thinking.as_str() {
            "" | "off" => String::new(),
            l => format!(" · 思考 {l}"),
        };
        let ctx = w
            .stats
            .as_ref()
            .filter(|s| s.context_window > 0)
            .map(|s| (s.context_tokens * 100 / s.context_window).min(100));
        // 右侧各项不收缩、不换行；只有左边的模型名在窄窗口里截断成省略号，
        // 否则模型名一长，发送按钮会被挤出输入框。
        let stop = |cx: &mut Context<Self>| {
            div()
                .id("stop")
                .flex_none()
                .whitespace_nowrap()
                .flex()
                .items_center()
                .min_h(CONTROL)
                .px_3()
                .rounded_md()
                .text_label()
                .font_weight(FontWeight::SEMIBOLD)
                .bg(rgb(DANGER))
                .text_color(rgb(0xffffff))
                .cursor_pointer()
                .hover(|s| s.opacity(0.85))
                .child("停止")
                .on_click(cx.listener(|this, _, _, cx| {
                    this.abort();
                    cx.notify();
                }))
        };
        let send_or_stop = if running && empty {
            stop(cx)
        } else {
            primary("send", if running { "插话" } else { "发送" })
                .flex_none()
                .whitespace_nowrap()
                .when(!ready || empty, |d| d.opacity(0.4).cursor_default())
                .on_click(cx.listener(|this, _, window, cx| this.enter(false, window, cx)))
        };
        let bottom = div()
            .flex()
            .items_center()
            .gap_1()
            .min_w_0()
            .child(
                div()
                    .id("model")
                    .flex()
                    .items_center()
                    .px_2()
                    .min_h(CONTROL_SM)
                    .gap_1()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .rounded_md()
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .child(format!("{model}{thinking}")),
                    )
                    .child(div().flex_none().flex().child(disclosure(true)))
                    .tooltip(move |window, cx| {
                        Tooltip::new(format!("{model}{thinking}")).build(window, cx)
                    })
                    .flex_shrink(1.)
                    .min_w_0()
                    .truncate()
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.menu = if this.menu == Some(Menu::Model) {
                            None
                        } else {
                            Some(Menu::Model)
                        };
                        cx.notify();
                    })),
            )
            .child(div().flex_1().min_w_2())
            .child(
                ghost(
                    "approval",
                    if w.approval_mode == "turbo" {
                        "⚡ 不审批"
                    } else {
                        "默认审批"
                    },
                )
                .flex_none()
                .whitespace_nowrap()
                .when(w.approval_mode == "turbo", |d| d.text_color(rgb(WARN)))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.toggle_approval_mode();
                    cx.notify();
                })),
            )
            .child(
                ghost(
                    "ctx",
                    match ctx {
                        Some(p) if compact => format!("{p}%"),
                        Some(p) => format!("上下文 {p}%"),
                        None => "上下文".into(),
                    },
                )
                .flex_none()
                .whitespace_nowrap()
                .tooltip(|window, cx| Tooltip::new("上下文用量").build(window, cx))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.menu = if this.menu == Some(Menu::Context) {
                        None
                    } else {
                        Some(Menu::Context)
                    };
                    cx.notify();
                })),
            )
            .when(running && !empty, |d| d.child(stop(cx)))
            .child(send_or_stop);

        let owner = cx.weak_entity();
        let id = w.id;
        layout
            .column()
            .pb_4()
            .pt_2()
            .flex()
            .flex_col()
            .gap_2()
            .when(w.composer.expanded, |d| d.flex_1().min_h_0())
            .on_drop(cx.listener(move |this, paths: &ExternalPaths, _, cx| {
                if this.ws(id).is_some_and(|w| w.status == Status::Ready) {
                    this.attach_paths(id, paths.paths().to_vec(), cx)
                }
            }))
            .when(
                !w.view.queue_steering.is_empty() || !w.view.queue_follow_up.is_empty(),
                |d| d.child(queue),
            )
            .when_some(self.menu, |d, m| d.child(self.render_menu(m, cx)))
            .when_some(w.view.pending_tool(), |d, t| {
                d.child(self.render_approval(t, cx))
            })
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .p_2()
                    .min_w_0()
                    .overflow_hidden()
                    .rounded_lg()
                    .border_1()
                    .border_color(rgb(BORDER))
                    .bg(rgb(PANEL))
                    .when(w.composer.expanded, |d| d.flex_1())
                    .capture_key_down(cx.listener(|this, ev: &KeyDownEvent, window, cx| {
                        this.composer_key(ev, window, cx)
                    }))
                    .when(w.status == Status::Ready, |d| {
                        d.child(self.composer_tools(w, cx))
                    })
                    .child(
                        Textarea::new(w.input())
                            .appearance(false)
                            .disabled(w.status != Status::Ready || w.changing_session())
                            .when(w.composer.expanded, |t| t.h(relative(1.0)))
                            .on_paste(move |clip, _, cx| {
                                owner
                                    .update(cx, |this, cx| this.paste(id, clip, cx))
                                    .unwrap_or(false)
                            }),
                    )
                    .child(bottom),
            )
            .when(running && !w.view.approval_pending(), |d| {
                d.child(
                    div()
                        .text_meta()
                        .text_color(rgb(FAINT))
                        .child("Enter 插话 · Ctrl+Enter 追加 · Esc 中断"),
                )
            })
            .into_any_element()
    }

    /// 输入栏上方展开的面板：模型菜单或上下文详情（原型里是弹出层，这里先就地展开）。
    fn render_menu(&self, m: Menu, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let panel = div()
            .id("composer-menu")
            .max_h(rems(14.))
            .overflow_y_scroll()
            .flex()
            .flex_col()
            .gap_1()
            .p_2()
            .rounded_lg()
            .border_1()
            .border_color(rgb(BORDER))
            .bg(rgb(SIDEBAR));
        match m {
            Menu::Model => {
                let mut panel = panel;
                let mut last_provider = String::new();
                if w.models.is_empty() {
                    panel = panel.child(
                        div()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child("没有配置模型（在左下角「设置」→ 模型服务商里添加）"),
                    );
                }
                for (i, m) in w.models.iter().enumerate() {
                    if m.provider != last_provider {
                        last_provider = m.provider.clone();
                        panel = panel.child(
                            div()
                                .pt_1()
                                .text_meta()
                                .text_color(rgb(FAINT))
                                .child(m.provider_name.clone()),
                        );
                    }
                    let selected = w
                        .model_key
                        .as_ref()
                        .is_some_and(|(p, id)| *p == m.provider && *id == m.id);
                    let (p, id, has_key) = (m.provider.clone(), m.id.clone(), m.has_key);
                    panel = panel.child(
                        div()
                            .id(SharedString::from(format!("m-{i}")))
                            .flex()
                            .gap_2()
                            .px_2()
                            .py_1()
                            .rounded_md()
                            .text_label()
                            .when(selected, |d| d.bg(rgb(HOVER)))
                            .when(!has_key, |d| d.text_color(rgb(FAINT)))
                            .when(has_key, |d| d.cursor_pointer().hover(|s| s.bg(rgb(HOVER))))
                            .child(div().flex_1().min_w_0().truncate().child(m.name.clone()))
                            .when(!has_key, |d| d.child("缺 API key"))
                            .when(selected, |d| d.child("✓"))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                if has_key {
                                    this.set_model(&p, &id);
                                    this.menu = None;
                                }
                                cx.notify();
                            })),
                    );
                }
                let reasoning = w
                    .models
                    .iter()
                    .find(|m| {
                        w.model_key
                            .as_ref()
                            .is_some_and(|(p, id)| *p == m.provider && *id == m.id)
                    })
                    .is_some_and(|m| m.reasoning);
                if reasoning {
                    let mut row = div()
                        .flex()
                        .items_center()
                        .gap_1()
                        .pt_1()
                        .border_t_1()
                        .border_color(rgb(BORDER))
                        .child(
                            div()
                                .text_label()
                                .text_color(rgb(FAINT))
                                .mr_1()
                                .child("思考强度"),
                        );
                    for level in ["off", "low", "medium", "high", "xhigh"] {
                        let on = w.thinking == level;
                        row = row.child(
                            ghost(SharedString::from(format!("lv-{level}")), level)
                                .when(on, |d| d.bg(rgb(ACCENT)).text_color(rgb(ACCENT_FG)))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.set_thinking(level);
                                    cx.notify();
                                })),
                        );
                    }
                    panel = panel.child(row);
                }
                panel.into_any_element()
            }
            Menu::Context => {
                let Some(s) = w.stats.as_ref() else {
                    return panel
                        .child(
                            div()
                                .text_label()
                                .text_color(rgb(MUTED))
                                .child("还没有用量数据"),
                        )
                        .into_any_element();
                };
                let pct = if s.context_window > 0 {
                    s.context_tokens as f32 / s.context_window as f32
                } else {
                    0.
                };
                let threshold = if s.context_window > 0 {
                    s.context_window.saturating_sub(s.reserve_tokens) as f32
                        / s.context_window as f32
                } else {
                    1.
                };
                let bar = div()
                    .relative()
                    .h(px(6.))
                    .w_full()
                    .rounded_full()
                    .bg(rgb(HOVER))
                    .child(
                        div()
                            .absolute()
                            .h_full()
                            .rounded_full()
                            .bg(rgb(ACCENT))
                            .w(relative(pct.min(1.))),
                    )
                    .child(
                        div()
                            .absolute()
                            .h(px(10.))
                            .top(px(-2.))
                            .w(px(2.))
                            .bg(rgb(WARN))
                            .left(relative(threshold)),
                    );
                panel
                    .gap_2()
                    .child(div().text_label().child(format!(
                        "上下文已用 {} / {}（{:.0}%）",
                        fmt_tokens(s.context_tokens),
                        fmt_tokens(s.context_window),
                        pct * 100.
                    )))
                    .child(bar)
                    .child(div().text_label().text_color(rgb(MUTED)).child(format!(
                        "超过 {} 时自动压缩（橙色线）",
                        fmt_tokens(s.context_window.saturating_sub(s.reserve_tokens))
                    )))
                    .child(div().flex().child(div().flex_1()).child(
                        ghost("compact", "立即压缩").on_click(cx.listener(|this, _, _, cx| {
                            this.compact();
                            cx.notify();
                        })),
                    ))
                    .into_any_element()
            }
        }
    }
}

fn visible_sessions<'a>(
    sessions: &'a [SessionInfo],
    query: &str,
    pins: &std::collections::BTreeSet<String>,
    archived: bool,
) -> Vec<&'a SessionInfo> {
    let mut rows = sessions
        .iter()
        .filter(|s| {
            s.archived == archived && (query.is_empty() || s.title.to_lowercase().contains(query))
        })
        .collect::<Vec<_>>();
    rows.sort_by_key(|s| !pins.contains(&s.path));
    rows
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

fn copy_button(
    i: impl std::fmt::Display,
    text: String,
    cx: &mut Context<DesktopApp>,
) -> impl IntoElement {
    icon_button(
        SharedString::from(format!("copy-{i}")),
        IconName::Copy,
        "复制消息",
    )
    .on_click(cx.listener(move |app, _, _, cx| {
        cx.write_to_clipboard(ClipboardItem::new_string(text.clone()));
        app.flash("已复制", cx);
    }))
}

#[cfg(test)]
mod tests {
    use super::{SessionInfo, visible_sessions};
    #[test]
    fn pins_preserve_recency_and_search_all_titles() {
        let mut sessions = ["Go 1", "其他", "GO 2", "Go 3"].map(|title| SessionInfo {
            id: title.into(),
            archived: false,
            modified: 0,
            path: title.into(),
            title: title.into(),
        });
        let pins = ["GO 2".to_owned()].into_iter().collect();
        let results = visible_sessions(&sessions, "go", &pins, false);
        assert_eq!(
            results.iter().map(|s| s.title.as_str()).collect::<Vec<_>>(),
            ["GO 2", "Go 1", "Go 3"]
        );
        assert_eq!(visible_sessions(&sessions, "其他", &pins, false).len(), 1);
        sessions[2].archived = true;
        assert_eq!(visible_sessions(&sessions, "go", &pins, false).len(), 2);
        assert_eq!(
            visible_sessions(&sessions, "go", &pins, true)[0].title,
            "GO 2"
        );
    }
}
