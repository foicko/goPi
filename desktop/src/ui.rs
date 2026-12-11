//! 渲染：侧栏（工作区 ▸ 会话）│ 对话 │ 输入栏（docs/desktop-prototype.md 第 3 节）。
//!
//! 界面全由 `DesktopApp` 的状态算出来，事件只改状态（app.rs），这里不改任何东西，只把点击转成 app.rs 的方法。
//! 配色照原型：深色底，强调色是素白（#e8e8e8，上面的字用深色）。
//! 遵守 UI Hub `agent-workspace` 配方的两条约束：工具卡片只往前走（活动只追加）；每块区域只有一个实心主按钮
//! （输入栏的发送、审批卡片的"允许"）。

use gpui_kit::component::input::Textarea;
use gpui_kit::component::text::TextView;
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;

use crate::app::{DesktopApp, Menu, Status, Workspace};
use crate::state::{Block, Item, Tone, ToolStatus, ToolView};

// 配色（原型的深色主题，强调色素白）。
const BG: u32 = 0x141414;
const SIDEBAR: u32 = 0x1a1a1a;
const PANEL: u32 = 0x1f1f1f;
const HOVER: u32 = 0x262626;
const BORDER: u32 = 0x2c2c2c;
const TEXT: u32 = 0xe8e8e8;
const MUTED: u32 = 0x8a8a8a;
const FAINT: u32 = 0x5c5c5c;
const ACCENT: u32 = 0xe8e8e8;
const ACCENT_FG: u32 = 0x141414;
const OK: u32 = 0x6fcf97;
const WARN: u32 = 0xf0a35e;
const DANGER: u32 = 0xef6b6b;

/// 一个可点击的文字按钮（次要样式）。
fn ghost(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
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
fn primary(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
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

fn status_dot(color: u32) -> Div {
    div().size(px(7.)).rounded_full().bg(rgb(color))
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
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .size_full()
            .flex()
            .bg(rgb(BG))
            .text_color(rgb(TEXT))
            .text_sm()
            .child(self.render_sidebar(cx))
            .child(self.render_main(cx))
    }
}

impl DesktopApp {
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
            .w(px(260.))
            .h_full()
            .flex()
            .flex_col()
            .bg(rgb(SIDEBAR))
            .border_r_1()
            .border_color(rgb(BORDER))
            .child(
                div().px_3().pt_3().pb_2().child(
                    div()
                        .id("new-session")
                        .px_3()
                        .py_1p5()
                        .rounded_md()
                        .border_1()
                        .border_color(rgb(BORDER))
                        .cursor_pointer()
                        .hover(|s| s.bg(rgb(HOVER)))
                        .child("+ 新会话")
                        .on_click(cx.listener(|this, _, _, cx| {
                            if let Some(id) = this.current {
                                this.new_session(id, cx);
                            }
                            cx.notify();
                        })),
                ),
            )
            .child(
                div()
                    .px_4()
                    .py_1()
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
            .into_any_element()
    }

    fn render_workspace(
        &self,
        w: &Workspace,
        is_current: bool,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let id = w.id;
        let (dot, hint) = match &w.status {
            Status::Ready if w.view.running => (OK, "运行中"),
            Status::Ready => (MUTED, ""),
            Status::Starting => (WARN, "启动中"),
            Status::Stopped => (FAINT, "未启动"),
            Status::Missing => (DANGER, "找不到文件夹"),
            Status::Failed(_) => (DANGER, "已退出"),
        };
        let mut group = div().flex().flex_col().child(
            div()
                .id(SharedString::from(format!("ws-{id}")))
                .flex()
                .items_center()
                .gap_2()
                .px_2()
                .py_1()
                .rounded_md()
                .cursor_pointer()
                .when(is_current, |d| d.bg(rgb(HOVER)))
                .hover(|s| s.bg(rgb(HOVER)))
                .child(
                    div()
                        .w(px(10.))
                        .text_xs()
                        .text_color(rgb(MUTED))
                        .child(if w.expanded { "▾" } else { "▸" }),
                )
                .child(status_dot(dot))
                .child(
                    div()
                        .flex_1()
                        .overflow_hidden()
                        .flex()
                        .flex_col()
                        .child(
                            div()
                                .font_weight(FontWeight::MEDIUM)
                                .when(w.status == Status::Missing, |d| d.text_color(rgb(FAINT)))
                                .child(w.entry.name.clone()),
                        )
                        .child(
                            div()
                                .text_xs()
                                .text_color(rgb(FAINT))
                                .truncate()
                                .child(w.entry.path.display().to_string()),
                        ),
                )
                .when(!hint.is_empty(), |d| {
                    d.child(div().text_xs().text_color(rgb(MUTED)).child(hint))
                })
                .on_click(cx.listener(move |this, ev: &ClickEvent, _, cx| {
                    // 点箭头附近折叠 / 展开，点其他地方选中工作区。
                    if ev.click_count() > 1 || this.current == Some(id) {
                        this.toggle_expanded(id);
                    } else {
                        this.select(id, cx);
                    }
                    cx.notify();
                })),
        );
        if !w.expanded {
            return group;
        }
        let mut sessions = div().flex().flex_col().pl_6();
        if w.status == Status::Missing {
            sessions = sessions.child(
                div()
                    .flex()
                    .gap_2()
                    .items_center()
                    .py_1()
                    .text_xs()
                    .text_color(rgb(MUTED))
                    .child("文件夹被删除或移走了")
                    .child(
                        ghost(SharedString::from(format!("rm-{id}")), "移除").on_click(
                            cx.listener(move |this, _, _, cx| {
                                this.remove_workspace(id);
                                cx.notify();
                            }),
                        ),
                    ),
            );
        }
        // 当前的新会话（还没保存，不在列表里）也显示一行，免得点了"新会话"看不到变化。
        let unsaved = w.has_process() && w.session_file.is_none();
        if unsaved {
            sessions = sessions.child(self.session_row(
                id,
                "new".into(),
                "新会话".into(),
                true,
                w.view.running,
                cx,
            ));
        }
        for s in w.sessions.iter().take(30) {
            let active = w.session_file.as_deref() == Some(s.path.as_str());
            sessions = sessions.child(self.session_row(
                id,
                s.path.clone(),
                s.title.clone(),
                active,
                active && w.view.running,
                cx,
            ));
        }
        if w.has_process() || !w.sessions.is_empty() {
            sessions = sessions.child(div().flex().gap_1().pt_0p5().child(
                ghost(SharedString::from(format!("rm2-{id}")), "移除工作区").on_click(cx.listener(
                    move |this, _, _, cx| {
                        this.remove_workspace(id);
                        cx.notify();
                    },
                )),
            ));
        }
        group = group.child(sessions);
        group
    }

    fn session_row(
        &self,
        ws: u64,
        path: String,
        title: String,
        active: bool,
        running: bool,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let key = SharedString::from(format!("s-{ws}-{path}"));
        div()
            .id(key)
            .flex()
            .items_center()
            .gap_2()
            .px_2()
            .py_1()
            .rounded_md()
            .text_xs()
            .cursor_pointer()
            .text_color(rgb(if active { TEXT } else { MUTED }))
            .when(active, |d| d.bg(rgb(PANEL)))
            .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
            .child(div().flex_1().truncate().child(title))
            .when(running, |d| d.child(status_dot(OK)))
            .on_click(cx.listener(move |this, _, _, cx| {
                if path != "new" {
                    this.open_session(ws, path.clone(), cx);
                } else {
                    this.select(ws, cx);
                }
                cx.notify();
            }))
    }

    // ---- 对话区 ----

    fn render_main(&mut self, cx: &mut Context<Self>) -> impl IntoElement {
        let Some(w) = self.current_ws() else {
            return div()
                .flex_1()
                .flex()
                .items_center()
                .justify_center()
                .text_color(rgb(MUTED))
                .child("添加一个文件夹作为工作区，开始对话")
                .into_any_element();
        };
        let id = w.id;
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
        let header = div()
            .h(px(44.))
            .px_4()
            .flex()
            .items_center()
            .gap_2()
            .border_b_1()
            .border_color(rgb(BORDER))
            .child(div().text_color(rgb(MUTED)).child(w.entry.name.clone()))
            .child(div().text_color(rgb(FAINT)).child("›"))
            .child(
                div()
                    .font_weight(FontWeight::MEDIUM)
                    .truncate()
                    .child(title),
            )
            .child(div().flex_1())
            .when(!state.is_empty(), |d| {
                d.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_1p5()
                        .text_xs()
                        .text_color(rgb(MUTED))
                        .child(status_dot(OK))
                        .child(state),
                )
            });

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
            .child(header)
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
                Status::Stopped => "未启动",
                _ => "在下面输入消息开始。",
            };
            col = col.child(div().py_8().text_color(rgb(MUTED)).child(hint));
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
        let ready = w.status == Status::Ready;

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
        let model = w
            .model_label
            .clone()
            .unwrap_or_else(|| "（演示模型）".into());
        let thinking = match w.thinking.as_str() {
            "" | "off" => String::new(),
            l => format!(" · 思考 {l}"),
        };
        let ctx = w
            .stats
            .as_ref()
            .filter(|s| s.context_window > 0)
            .map(|s| (s.context_tokens * 100 / s.context_window).min(100));
        let send_or_stop = if running && empty {
            div()
                .id("stop")
                .px_3()
                .py_1()
                .rounded_md()
                .text_xs()
                .bg(rgb(DANGER))
                .text_color(rgb(0xffffff))
                .cursor_pointer()
                .child("停止")
                .on_click(cx.listener(|this, _, _, cx| {
                    this.abort();
                    cx.notify();
                }))
        } else {
            primary("send", if running { "插话" } else { "发送" })
                .when(!ready || empty, |d| d.opacity(0.4))
                .on_click(cx.listener(|this, _, window, cx| this.submit(false, window, cx)))
        };
        let bottom = div()
            .flex()
            .items_center()
            .gap_1()
            .child(
                ghost("model", format!("✦ {model}{thinking} ▾")).on_click(cx.listener(
                    |this, _, _, cx| {
                        this.menu = if this.menu == Some(Menu::Model) {
                            None
                        } else {
                            Some(Menu::Model)
                        };
                        cx.notify();
                    },
                )),
            )
            .child(div().flex_1())
            .child(
                ghost(
                    "approval",
                    if w.approval_mode == "turbo" {
                        "⚡ Turbo（不审批）"
                    } else {
                        "默认审批"
                    },
                )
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
                    panel =
                        panel.child(div().text_xs().text_color(rgb(MUTED)).child(
                            "没有配置模型（在 Web UI 的设置页或 settings.json 里添加服务商）",
                        ));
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
