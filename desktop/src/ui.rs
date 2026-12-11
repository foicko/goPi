//! 渲染：标题栏（和侧栏、对话区连成一体）/ 侧栏（工作区 ▸ 会话）│ 对话 │ 输入栏（docs/desktop-prototype.md 第 3 节）。
//! 设置页在 settings.rs，换掉对话区的位置。
//!
//! 界面全由 `DesktopApp` 的状态算出来，事件只改状态（app.rs），这里不改任何东西，只把点击转成 app.rs 的方法。
//! 配色照原型：深色底，强调色是素白（#e8e8e8，上面的字用深色）。
//! 遵守 UI Hub `agent-workspace` 配方的两条约束：工具卡片只往前走（活动只追加）；每块区域只有一个实心主按钮
//! （输入栏的发送、审批卡片的"允许"）。

use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariant, ButtonVariants};
use gpui_kit::component::input::Textarea;
use gpui_kit::component::menu::{DropdownMenu, PopupMenuItem};
use gpui_kit::component::text::TextView;
use gpui_kit::component::tooltip::Tooltip;
use gpui_kit::component::{Sizable, TitleBar, WindowExt};
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;

use crate::app::{DesktopApp, Menu, SessionInfo, Status, View, Workspace};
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
pub(crate) const SIDEBAR_WIDTH: f32 = 260.;

#[derive(Clone)]
pub(crate) enum Removal {
    Workspace(u64),
    Session(u64, String),
}

/// 一个可点击的文字按钮（次要样式）。
pub(crate) fn ghost(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .px_2()
        .py_0p5()
        .rounded_md()
        .text_xs()
        .text_color(rgb(MUTED))
        .cursor_pointer()
        .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
        .child(label.into())
}

/// 实心主按钮（每块区域只有一个）。
pub(crate) fn primary(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
    div()
        .id(id)
        .px_3()
        .py_1()
        .rounded_md()
        .text_xs()
        .font_weight(FontWeight::SEMIBOLD)
        .bg(rgb(ACCENT))
        .text_color(rgb(ACCENT_FG))
        .cursor_pointer()
        .hover(|s| s.opacity(0.85))
        .child(label.into())
}

pub(crate) fn status_dot(color: u32) -> Div {
    div().size(px(7.)).rounded_full().bg(rgb(color))
}

fn sidebar_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    Button::new(id).icon(icon).ghost().xsmall().tooltip(label)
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
        let main = match self.view {
            View::Settings => self.render_settings(window, cx),
            View::Chat => self.render_main(cx),
        };
        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(rgb(BG))
            .text_color(rgb(TEXT))
            .text_sm()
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
        let right_w = (f32::from(window.viewport_size().width) - SIDEBAR_WIDTH - controls).max(0.);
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
                        .find(|s| Some(&s.path) == w.session_file.as_ref())
                        .map(|s| s.title.clone())
                })
                .unwrap_or_else(|| "新会话".into());
            let state = if w.view.compacting.is_some() {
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
                        .max_w(px(160.))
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
                .when(!state.is_empty(), |d| {
                    d.child(
                        div()
                            .flex_none()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .whitespace_nowrap()
                            .text_xs()
                            .text_color(rgb(MUTED))
                            .child(status_dot(if w.view.retry.is_some() { WARN } else { OK }))
                            .child(state),
                    )
                });
        }
        TitleBar::new()
            .h(px(40.))
            .pl(px(0.))
            .bg(rgb(BG))
            .border_color(rgb(BORDER))
            .child(
                div()
                    .w(px(SIDEBAR_WIDTH))
                    .h_full()
                    .flex_shrink_0()
                    .px_4()
                    .flex()
                    .items_center()
                    .gap_2()
                    .bg(rgb(SIDEBAR))
                    .border_r_1()
                    .border_color(rgb(BORDER))
                    .child(
                        div()
                            .size(px(18.))
                            .rounded_md()
                            .bg(rgb(ACCENT))
                            .text_color(rgb(ACCENT_FG))
                            .text_xs()
                            .font_weight(FontWeight::BOLD)
                            .flex()
                            .items_center()
                            .justify_center()
                            .child("π"),
                    )
                    .child(div().font_weight(FontWeight::SEMIBOLD).child("goPi")),
            )
            .child(right)
            .into_any_element()
    }

    // ---- 侧栏 ----

    fn render_sidebar(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let current = self.current;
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
            list = list.child(div().px_2().py_2().text_xs().text_color(rgb(DANGER)).child(
                format!("{e}（修好或删掉这个文件后重启；在此之前不会写入它）"),
            ));
        }
        if self.workspaces.is_empty() {
            list = list.child(
                div()
                    .px_2()
                    .py_4()
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .child("还没有工作区。点上面的「+ 添加」选一个文件夹。"),
            );
        }
        div()
            .w(px(SIDEBAR_WIDTH))
            .flex_shrink_0()
            .h_full()
            .flex()
            .flex_col()
            .bg(rgb(SIDEBAR))
            .border_r_1()
            .border_color(rgb(BORDER))
            .child(
                div()
                    .px_4()
                    .py_3()
                    .flex()
                    .items_center()
                    .justify_between()
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .child("工作区")
                    .child(
                        ghost("add-folder", "+ 添加")
                            .on_click(cx.listener(|this, _, _, cx| this.add_folder(cx))),
                    ),
            )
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
                            .py_1p5()
                            .rounded_md()
                            .cursor_pointer()
                            .text_color(rgb(MUTED))
                            .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                            .child("⚙")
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
        let actions = sidebar_button("workspace-actions", IconName::Ellipsis, "工作区操作")
            .dropdown_menu_with_anchor(Anchor::TopRight, move |menu, _, _| {
                let owner = owner.clone();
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
            .min_h(px(32.))
            .px_1()
            .rounded_md()
            .when(is_current, |d| d.bg(rgb(PANEL)))
            .hover(|s| s.bg(rgb(HOVER)))
            .child(
                sidebar_button(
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
            .when(!missing, |d| {
                d.child(
                    sidebar_button("new-session", IconName::Plus, "新建会话").on_click(
                        cx.listener(move |this, _, _, cx| {
                            this.new_session(id, cx);
                            cx.notify();
                        }),
                    ),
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
        if w.expanded && !missing {
            let mut sessions = div()
                .flex()
                .flex_col()
                .ml_3()
                .pl_2()
                .border_l_1()
                .border_color(rgb(BORDER))
                .gap_0p5();
            if w.status == Status::Ready && w.session_file.is_none() {
                sessions = sessions.child(self.session_row(w, None, true, cx));
            }
            for s in &w.sessions {
                let active = w.session_file.as_deref() == Some(s.path.as_str());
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
        let running = active && (workspace.view.running || workspace.view.compacting.is_some());
        let selected = active && self.current == Some(ws);
        let title = session.map_or("新会话", |s| s.title.as_str()).to_owned();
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
            .min_h(px(28.))
            .rounded_md()
            .text_xs()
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
                    .when(running, |d| d.child(status_dot(OK).flex_shrink_0()))
                    .child(div().truncate().child(title))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        if let Some(path) = &path {
                            this.open_session(ws, path.clone(), cx);
                        } else {
                            this.select(ws, cx);
                        }
                        cx.notify();
                    })),
            )
            .when_some(session.filter(|_| !running), |row, s| {
                let target = Removal::Session(ws, s.id.clone());
                row.child(
                    ghost("delete", "删除")
                        .flex_shrink_0()
                        .invisible()
                        .group_hover(key, |s| s.visible())
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.confirm_removal(target.clone(), window, cx);
                        })),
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

    fn render_main(&mut self, cx: &mut Context<Self>) -> AnyElement {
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
                        .text_lg()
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
        let mut banners = div().flex().flex_col();
        if let Status::Failed(msg) = &w.status {
            banners = banners.child(
                div()
                    .mx_4()
                    .mt_2()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(rgba(0xef6b6b22))
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(div().flex_1().child(msg.clone()))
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
                    .mx_4()
                    .mt_2()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(rgba(0xef6b6b18))
                    .text_xs()
                    .flex()
                    .gap_3()
                    .child(div().flex_1().child(err.clone()))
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

        let thread = self.render_thread(cx);
        let composer = self.render_composer(cx);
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

    fn render_thread(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let mut col = div()
            .flex()
            .flex_col()
            .gap_3()
            .px_6()
            .py_4()
            .max_w(px(860.))
            .w_full()
            .mx_auto();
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
                    .pt(px(96.))
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .text_lg()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(w.entry.name.clone()),
                    )
                    .child(
                        div()
                            .text_xs()
                            .text_color(rgb(FAINT))
                            .child(w.entry.path.display().to_string()),
                    )
                    .child(div().pt_2().text_color(rgb(MUTED)).child(hint)),
            );
        }
        for (i, item) in w.view.items.iter().enumerate() {
            col = col.child(self.render_item(w, i, item, cx));
        }
        if let Some(s) = &w.view.last_settled {
            if let Some(e) = &s.error_message {
                col = col.child(
                    div()
                        .text_xs()
                        .text_color(rgb(DANGER))
                        .child(format!("运行出错：{e}")),
                );
            }
        }
        div()
            .id("thread")
            .flex_1()
            .overflow_y_scroll()
            .track_scroll(&self.scroll)
            .child(col)
            .into_any_element()
    }

    fn render_item(
        &self,
        w: &Workspace,
        i: usize,
        item: &Item,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        match item {
            Item::User { text, .. } => div()
                .flex()
                .justify_end()
                .child(
                    div()
                        .max_w(px(640.))
                        .px_3()
                        .py_2()
                        .rounded_lg()
                        .bg(rgb(PANEL))
                        .child(text.clone()),
                )
                .into_any_element(),
            Item::Assistant {
                blocks,
                stop_reason,
                error_message,
                ..
            } => {
                let mut col = div().flex().flex_col().gap_2();
                for (j, b) in blocks.iter().enumerate() {
                    col = col.child(match b {
                        Block::Text { text, .. } => TextView::markdown(
                            SharedString::from(format!("md-{}-{i}-{j}", w.id)),
                            text.clone(),
                        )
                        .into_any_element(),
                        Block::Thinking { text, done } => {
                            self.render_thinking(format!("th-{}-{i}-{j}", w.id), text, *done, cx)
                        }
                        Block::Tool { tool_call_id } => match w.view.tools.get(tool_call_id) {
                            Some(t) => self.render_tool(t, cx),
                            None => div().into_any_element(),
                        },
                    });
                }
                if let Some(e) = error_message {
                    col = col.child(
                        div()
                            .text_xs()
                            .text_color(rgb(DANGER))
                            .child(format!("出错：{e}")),
                    );
                } else if stop_reason.as_deref() == Some("aborted") {
                    col = col.child(div().text_xs().text_color(rgb(MUTED)).child("已中断"));
                } else if stop_reason.as_deref() == Some("length") {
                    col = col.child(
                        div()
                            .text_xs()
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
                let key = format!("nt-{}-{i}", w.id);
                let open = self.expanded.contains(&key);
                let mut row = div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_xs()
                    .text_color(rgb(color))
                    .child(text.clone());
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
                            .text_xs()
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
            } => {
                let mut t = format!("用时 {}", fmt_ms(*ms));
                if let Some(wm) = wait_ms {
                    t.push_str(&format!("（其中等待审批 {}）", fmt_ms(*wm)));
                }
                match *outcome {
                    Some("aborted") => t.push_str(" · 已中断"),
                    Some("error") => t.push_str(" · 出错"),
                    _ => {}
                }
                div()
                    .text_xs()
                    .text_color(rgb(FAINT))
                    .child(t)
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
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let open = !done || self.expanded.contains(&key);
        let k = key.clone();
        div()
            .flex()
            .flex_col()
            .gap_1()
            .child(
                div()
                    .id(SharedString::from(key))
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .cursor_pointer()
                    .child(format!(
                        "{} 思考{}",
                        if open { "▾" } else { "▸" },
                        if done { "" } else { "中…" }
                    ))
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
                        .text_xs()
                        .text_color(rgb(MUTED))
                        .child(clip(text, 20000)),
                )
            })
            .into_any_element()
    }

    /// 工具卡片：标题（名字、摘要、状态），等待审批时内嵌"允许 / 总是允许 / 拒绝"；点标题展开参数和结果。
    fn render_tool(&self, t: &ToolView, cx: &mut Context<Self>) -> AnyElement {
        let key = format!("tool-{}", t.id);
        let open = self.expanded.contains(&key);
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
                    .child(div().text_xs().text_color(rgb(MUTED)).child(if open {
                        "▾"
                    } else {
                        "▸"
                    }))
                    .child(
                        div()
                            .font_family("Consolas")
                            .text_xs()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(t.name.clone()),
                    )
                    .child(
                        div()
                            .flex_1()
                            .truncate()
                            .font_family("Consolas")
                            .text_xs()
                            .text_color(rgb(MUTED))
                            .child(tool_summary(t)),
                    )
                    .child(div().text_xs().text_color(rgb(color)).child(status))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(&k);
                        cx.notify();
                    })),
            );
        if t.approval.as_deref() == Some("pending") {
            let (a, b, c) = (t.id.clone(), t.id.clone(), t.id.clone());
            card = card.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .child(
                        div()
                            .flex_1()
                            .text_xs()
                            .text_color(rgb(MUTED))
                            .child("这个工具需要你的允许"),
                    )
                    .child(
                        primary(SharedString::from(format!("ok-{a}")), "允许").on_click(
                            cx.listener(move |this, _, _, cx| {
                                this.approve(&a, "once");
                                cx.notify();
                            }),
                        ),
                    )
                    .child(
                        ghost(SharedString::from(format!("al-{b}")), "总是允许").on_click(
                            cx.listener(move |this, _, _, cx| {
                                this.approve(&b, "always");
                                cx.notify();
                            }),
                        ),
                    )
                    .child(
                        ghost(SharedString::from(format!("no-{c}")), "拒绝").on_click(cx.listener(
                            move |this, _, _, cx| {
                                this.approve(&c, "deny");
                                cx.notify();
                            },
                        )),
                    ),
            );
        }
        let output = if !t.partial_text.is_empty() {
            &t.partial_text
        } else {
            &t.result_text
        };
        if open || t.status == ToolStatus::Waiting {
            card = card.child(
                div()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .font_family("Consolas")
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .child(clip(&t.args_text, 4000)),
            );
        }
        if open && !output.is_empty() {
            card = card.child(
                div()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .font_family("Consolas")
                    .text_xs()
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

    fn render_composer(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let running = w.view.running;
        let empty = self.input.read(cx).value().trim().is_empty();
        let ready = w.can_submit();

        let mut queue = div().flex().flex_col().gap_0p5();
        for s in &w.view.queue_steering {
            queue = queue.child(
                div()
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .child(format!("插话（排队中）：{s}")),
            );
        }
        for s in &w.view.queue_follow_up {
            queue = queue.child(
                div()
                    .text_xs()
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
        let send_or_stop = if running && empty {
            div()
                .id("stop")
                .flex_none()
                .whitespace_nowrap()
                .px_3()
                .py_1()
                .rounded_md()
                .text_xs()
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
        } else {
            primary("send", if running { "插话" } else { "发送" })
                .flex_none()
                .whitespace_nowrap()
                .when(!ready || empty, |d| d.opacity(0.4).cursor_default())
                .on_click(cx.listener(|this, _, window, cx| this.submit(false, window, cx)))
        };
        let bottom = div()
            .flex()
            .items_center()
            .gap_1()
            .min_w_0()
            .child(
                ghost("model", format!("✦ {model}{thinking} ▾"))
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
                        Some(p) => format!("◔ 上下文 {p}%"),
                        None => "◔ 上下文".into(),
                    },
                )
                .flex_none()
                .whitespace_nowrap()
                .on_click(cx.listener(|this, _, _, cx| {
                    this.menu = if this.menu == Some(Menu::Context) {
                        None
                    } else {
                        Some(Menu::Context)
                    };
                    cx.notify();
                })),
            )
            .child(send_or_stop);

        div()
            .px_6()
            .pb_4()
            .pt_2()
            .max_w(px(860.))
            .w_full()
            .mx_auto()
            .flex()
            .flex_col()
            .gap_2()
            .child(queue)
            .when_some(self.menu, |d, m| d.child(self.render_menu(m, cx)))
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
                    .on_key_down(cx.listener(|this, ev: &KeyDownEvent, _, cx| {
                        if ev.keystroke.key == "escape" {
                            if this.menu.take().is_none() {
                                this.abort();
                            }
                            cx.notify();
                        }
                    }))
                    .child(Textarea::new(&self.input).appearance(false))
                    .child(bottom),
            )
            .when(running, |d| {
                d.child(
                    div()
                        .text_xs()
                        .text_color(rgb(FAINT))
                        .child("运行中：Enter 插话 · Ctrl+Enter 追加 · Esc 中断"),
                )
            })
            .into_any_element()
    }

    /// 输入栏上方展开的面板：模型菜单或上下文详情（原型里是弹出层，这里先就地展开）。
    fn render_menu(&self, m: Menu, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let panel = div()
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
                            .text_xs()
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
                                .text_xs()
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
                            .text_xs()
                            .when(selected, |d| d.bg(rgb(HOVER)))
                            .when(!has_key, |d| d.text_color(rgb(FAINT)))
                            .when(has_key, |d| d.cursor_pointer().hover(|s| s.bg(rgb(HOVER))))
                            .child(div().flex_1().child(m.name.clone()))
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
                                .text_xs()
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
                                .text_xs()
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
                    .child(div().text_xs().child(format!(
                        "上下文已用 {} / {}（{:.0}%）",
                        fmt_tokens(s.context_tokens),
                        fmt_tokens(s.context_window),
                        pct * 100.
                    )))
                    .child(bar)
                    .child(div().text_xs().text_color(rgb(MUTED)).child(format!(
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
