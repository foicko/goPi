use super::*;
use crate::composer::{Attachment, Suggestion};
use gpui_kit::component::Selectable as _;

#[derive(Clone, Copy, PartialEq)]
enum Side {
    Left,
    Right,
    Full,
}

/// Wraps a menu body in a card that floats above the composer. Floating
/// instead of pushing the composer up keeps the timeline from reflowing every
/// time a menu opens or a completion list changes length.
fn floating(key: impl Into<SharedString>, side: Side, body: Stateful<Div>) -> AnyElement {
    let key = key.into();
    div()
        .absolute()
        .bottom_full()
        .pb_2()
        .map(|d| match side {
            Side::Left => d.left_0().w(rems(21.)).max_w_full(),
            Side::Right => d.right_0().w(rems(21.)).max_w_full(),
            Side::Full => d.left_0().right_0(),
        })
        .child(motion::rise(
            key,
            div().child(
                body.occlude()
                    .max_h(rems(20.))
                    .overflow_y_scroll()
                    .p_1p5()
                    .rounded_xl()
                    .border_1()
                    .border_color(rgb(BORDER_STRONG))
                    .bg(rgb(RAISED))
                    .shadow_lg(),
            ),
        ))
        .into_any_element()
}

/// A selectable row inside a floating menu.
fn menu_row(id: impl Into<ElementId>, selected: bool) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_2()
        .px_2()
        .py_1p5()
        .rounded_md()
        .text_label()
        .when(selected, |d| d.bg(rgb(SELECTED)))
}

fn menu_heading(text: impl Into<SharedString>) -> Div {
    div()
        .px_2()
        .pt_1p5()
        .pb_0p5()
        .text_meta()
        .font_weight(FontWeight::MEDIUM)
        .text_color(rgb(FAINT))
        .child(text.into())
}

/// A compact toolbar control with an icon and a label.
fn pill(
    id: impl Into<ElementId>,
    icon: IconName,
    label: impl Into<SharedString>,
    open: bool,
) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_1p5()
        .px_2()
        .min_h(CONTROL_SM)
        .rounded_md()
        .text_label()
        .text_color(rgb(if open { TEXT } else { MUTED }))
        .when(open, |d| d.bg(rgb(HOVER)))
        .cursor_pointer()
        .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
        .child(icon_sm(icon).flex_none())
        .child(label.into())
}

/// A circular button for the main composer actions.
fn round(id: &'static str) -> Stateful<Div> {
    div()
        .id(id)
        .flex_none()
        .size(rems(2.))
        .rounded_full()
        .flex()
        .items_center()
        .justify_center()
}

impl DesktopApp {
    pub(super) fn render_composer(
        &mut self,
        layout: ChatLayout,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let id = w.id;
        let compact = layout.compact;
        let running = w.view.running;
        let empty = w.composer.draft().empty();
        let ready = w.can_submit();
        let tools = w.status == Status::Ready;
        let focused = w
            .input
            .as_ref()
            .is_some_and(|(input, _)| input.read(cx).focus_handle(cx).is_focused(window));

        let mut queue = div()
            .id("message-queue")
            .max_h(rems(6.))
            .overflow_y_scroll()
            .flex()
            .flex_col()
            .gap_1();
        let queued = w
            .view
            .queue_steering
            .iter()
            .map(|s| ("插话", s))
            .chain(w.view.queue_follow_up.iter().map(|s| ("追加", s)));
        for (kind, text) in queued {
            queue = queue.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_3()
                    .py_1p5()
                    .rounded_lg()
                    .bg(rgb(PANEL))
                    .border_1()
                    .border_color(rgb(BORDER))
                    .text_label()
                    .child(
                        div()
                            .flex_none()
                            .px_1p5()
                            .rounded_sm()
                            .bg(rgb(HOVER))
                            .text_meta()
                            .text_color(rgb(MUTED))
                            .child(format!("{kind} · 排队中")),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_color(rgb(MUTED))
                            .child(text.to_string()),
                    ),
            );
        }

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
        let stop = |cx: &mut Context<Self>| {
            round("stop")
                .bg(rgb(TEXT))
                .cursor_pointer()
                .hover(|s| s.opacity(0.85))
                .child(div().size(rems(0.625)).rounded(px(2.)).bg(rgb(BG)))
                .tooltip(|window, cx| Tooltip::new("停止  Esc").build(window, cx))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.abort();
                    cx.notify();
                }))
        };
        let can_send = ready && !empty;
        let send_or_stop = if running && empty {
            stop(cx)
        } else {
            round("send")
                .when(can_send, |d| {
                    d.bg(rgb(ACCENT))
                        .cursor_pointer()
                        .hover(|s| s.opacity(0.88))
                })
                .when(!can_send, |d| d.bg(rgb(HOVER)))
                .child(icon_sm(IconName::ArrowUp).text_color(rgb(if can_send {
                    ACCENT_FG
                } else {
                    FAINT
                })))
                .tooltip(move |window, cx| {
                    Tooltip::new(if running {
                        "插话  Enter"
                    } else {
                        "发送  Enter"
                    })
                    .build(window, cx)
                })
                .on_click(cx.listener(|this, _, window, cx| this.enter(false, window, cx)))
        };
        let model_open = self.menu == Some(Menu::Model);
        let turbo = w.approval_mode == "turbo";
        let c = &w.composer;
        let busy = if c.loading > 0 {
            Some("正在处理附件…")
        } else if c.scanning && c.index.is_none() {
            Some("索引文件中…")
        } else {
            None
        };
        let bottom = div()
            .flex()
            .items_center()
            .gap_1()
            .min_w_0()
            .when(tools, |d| {
                d.child(
                    icon_button("add-menu", IconName::Plus, "添加附件、引用文件或选择命令")
                        .when(self.menu == Some(Menu::Add), |b| b.selected(true))
                        .on_click(cx.listener(|app, _, _, cx| {
                            app.menu = (app.menu != Some(Menu::Add)).then_some(Menu::Add);
                            cx.notify();
                        })),
                )
            })
            .child(
                div()
                    .id("model")
                    .flex()
                    .items_center()
                    .px_2()
                    .min_h(CONTROL_SM)
                    .gap_1()
                    .text_label()
                    .text_color(rgb(if model_open { TEXT } else { MUTED }))
                    .when(model_open, |d| d.bg(rgb(HOVER)))
                    .rounded_md()
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .child(format!("{model}{thinking}")),
                    )
                    .child(
                        icon_sm(if model_open {
                            IconName::ChevronUp
                        } else {
                            IconName::ChevronDown
                        })
                        .flex_none(),
                    )
                    .tooltip(move |window, cx| {
                        Tooltip::new(format!("{model}{thinking}")).build(window, cx)
                    })
                    .flex_shrink(1.)
                    .min_w_0()
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.menu = (this.menu != Some(Menu::Model)).then_some(Menu::Model);
                        cx.notify();
                    })),
            )
            .child(div().flex_1().min_w_2())
            .when_some(busy, |d, text| {
                d.child(
                    div()
                        .flex_none()
                        .flex()
                        .items_center()
                        .gap_1p5()
                        .text_meta()
                        .text_color(rgb(FAINT))
                        .child(motion::spinner("composer-busy", FAINT))
                        .when(!compact, |d| d.child(text)),
                )
            })
            .child(
                pill(
                    "approval",
                    if turbo {
                        IconName::ShieldAlert
                    } else {
                        IconName::ShieldCheck
                    },
                    match (w.session_approval.is_some(), w.approval_mode.as_str()) {
                        (true, "turbo") => "本次免审批",
                        (false, "turbo") => "全局免审批",
                        (true, _) => "本次审批",
                        (false, "default") => "默认审批",
                        _ => "审批模式",
                    },
                    self.menu == Some(Menu::Approval),
                )
                .flex_none()
                .whitespace_nowrap()
                .when(turbo, |d| d.text_color(rgb(WARN)))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.menu = (this.menu != Some(Menu::Approval)).then_some(Menu::Approval);
                    cx.notify();
                })),
            )
            .child(
                div()
                    .id("ctx")
                    .flex_none()
                    .flex()
                    .items_center()
                    .justify_center()
                    .gap_1p5()
                    .h(CONTROL)
                    .px_1p5()
                    .cursor_pointer()
                    .rounded_md()
                    .when(self.menu == Some(Menu::Context), |d| d.bg(rgb(HOVER)))
                    .hover(|d| d.bg(rgb(HOVER)))
                    // A bar with a number instead of a ring: a nearly empty ring
                    // reads as a loading spinner.
                    .child({
                        let fill = if ctx.is_some_and(|p| p >= 85) { WARN } else { MUTED };
                        let used = ctx.unwrap_or_default().min(100) as f32 / 100.;
                        div()
                            .w(rems(1.25))
                            .h(px(4.))
                            .rounded_full()
                            .bg(rgb(BORDER_STRONG))
                            .child(div().h_full().w(relative(used)).rounded_full().bg(rgb(fill)))
                    })
                    .when_some(ctx, |d, p| {
                        d.child(
                            div()
                                .text_xs()
                                .text_color(rgb(if p >= 85 { WARN } else { FAINT }))
                                .child(format!("{p}%")),
                        )
                    })
                    .tooltip(move |window, cx| {
                        Tooltip::new(ctx.map_or_else(
                            || "暂无上下文用量".to_owned(),
                            |p| format!("上下文已用 {p}% · 点击查看详情"),
                        ))
                        .build(window, cx)
                    })
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.menu = (this.menu != Some(Menu::Context)).then_some(Menu::Context);
                        cx.notify();
                    })),
            )
            .when(running && !empty, |d| d.child(div().ml_1().child(stop(cx))))
            .child(div().ml_1().child(send_or_stop));

        let choices = Self::choices(w, cx);
        let popover = if !choices.is_empty() {
            Some(self.render_suggestions(w, choices, cx))
        } else {
            self.menu.map(|m| self.render_menu(m, cx))
        };
        let owner = cx.weak_entity();
        let input_box =
            div()
                .flex()
                .flex_col()
                .gap_1()
                .px_2()
                .pt_2()
                .pb_1p5()
                .min_w_0()
                .rounded(rems(1.25))
                .border_1()
                .border_color(rgb(if focused { BORDER_STRONG } else { BORDER }))
                .bg(rgb(PANEL))
                .when(focused, |d| d.shadow_md())
                .drag_over::<ExternalPaths>(|s, _, _, _| s.border_color(rgb(ACCENT)).bg(rgb(HOVER)))
                .when(w.composer.expanded, |d| d.flex_1())
                .capture_key_down(cx.listener(|this, ev: &KeyDownEvent, window, cx| {
                    this.composer_key(ev, window, cx)
                }))
                .when(tools, |d| d.children(self.render_attachments(w, cx)))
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
                .child(bottom);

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
            .when_some(w.view.pending_tool(), |d, t| {
                d.child(self.render_approval(t, cx))
            })
            .child(
                div()
                    .relative()
                    .flex()
                    .flex_col()
                    .when(w.composer.expanded, |d| d.flex_1().min_h_0())
                    .child(input_box)
                    .children(popover),
            )
            .when(running && !empty, |d| {
                d.child(
                    div()
                        .flex()
                        .items_center()
                        .justify_end()
                        .gap_2()
                        .when(!compact, |d| {
                            d.child(
                                div()
                                    .text_meta()
                                    .text_color(rgb(FAINT))
                                    .child("Enter 插话 · Esc 中断"),
                            )
                        })
                        .child(
                            ghost("follow-up", "完成后追加")
                                .child(kbd("Ctrl Enter"))
                                .when(!ready, |d| d.opacity(0.4))
                                .on_click(cx.listener(|app, _, window, cx| {
                                    if app
                                        .current_ws()
                                        .is_some_and(|w| w.view.running && w.can_submit())
                                    {
                                        app.enter(true, window, cx);
                                    }
                                })),
                        ),
                )
            })
            .into_any_element()
    }

    fn render_attachments(&self, w: &Workspace, cx: &mut Context<Self>) -> Option<AnyElement> {
        let id = w.id;
        let files = &w.composer.draft().files;
        if files.is_empty() {
            return None;
        }
        let mut list = div()
            .id("attachment-list")
            .flex()
            .flex_wrap()
            .gap_1p5()
            .px_1()
            .max_h(rems(5.5))
            .overflow_y_scroll();
        for (i, f) in files.iter().enumerate() {
            let icon = match f {
                Attachment::Picture { .. } => IconName::Image,
                Attachment::Paste(_) => IconName::FileText,
                Attachment::Reference(_) => IconName::Paperclip,
            };
            list = list.child(
                div()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .pl_2()
                    .rounded_lg()
                    .bg(rgb(RAISED))
                    .border_1()
                    .border_color(rgb(BORDER))
                    .text_label()
                    .child(icon_sm(icon).text_color(rgb(MUTED)).flex_none())
                    .child(div().truncate().max_w(rems(13.)).child(f.label()))
                    .when(matches!(f, Attachment::Paste(_)), |d| {
                        d.child(ghost(("paste", i), "展开").on_click(cx.listener(
                            move |this, _, window, cx| this.expand_paste(id, i, window, cx),
                        )))
                    })
                    .child(
                        icon_button(("remove", i), IconName::Close, "移除附件").on_click(
                            cx.listener(move |this, _, _, cx| this.remove_attachment(id, i, cx)),
                        ),
                    ),
            );
        }
        Some(list.into_any_element())
    }

    fn render_suggestions(
        &self,
        w: &Workspace,
        choices: Vec<Suggestion>,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let selected = w.composer.selected % choices.len();
        let mut body = div().id("suggestions").flex().flex_col().gap_0p5();
        for (i, s) in choices.into_iter().enumerate() {
            let on = i == selected;
            body = body.child(
                menu_row(("suggest", i), on)
                    .cursor_pointer()
                    .hover(|d| d.bg(rgb(HOVER)))
                    .child(
                        icon_sm(if s.command {
                            IconName::Slash
                        } else {
                            IconName::FileText
                        })
                        .text_color(rgb(if on { ACCENT } else { FAINT }))
                        .flex_none(),
                    )
                    .child(
                        div()
                            .flex_none()
                            .max_w(relative(0.6))
                            .truncate()
                            .text_color(rgb(TEXT))
                            .child(s.value.clone()),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_color(rgb(MUTED))
                            .child(s.hint.clone()),
                    )
                    .on_click(
                        cx.listener(move |this, _, window, cx| this.pick(s.clone(), window, cx)),
                    ),
            );
        }
        body = body.child(
            div()
                .mt_1()
                .px_2()
                .pt_1p5()
                .border_t_1()
                .border_color(rgb(BORDER))
                .text_meta()
                .text_color(rgb(FAINT))
                .child("↑↓ 选择 · Tab / Enter 确认 · Esc 关闭"),
        );
        floating("suggestions", Side::Full, body)
    }

    fn render_approval(&self, t: &ToolView, cx: &mut Context<Self>) -> AnyElement {
        let (a, b, c) = (t.id.clone(), t.id.clone(), t.id.clone());
        let name = t.name.clone();
        let body = match t.args.get("command").and_then(|v| v.as_str()) {
            Some(command) => format!("$ {command}"),
            None => t.args_text.clone(),
        };
        motion::rise(
            SharedString::from(format!("approval-{}", t.id)),
            div()
                .flex_none()
                .flex()
                .flex_col()
                .gap_2()
                .p_3()
                .rounded_xl()
                .bg(rgb(PANEL))
                .border_1()
                .border_color(tint(WARN, 0x80))
                .shadow_md()
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .child(
                            icon_sm(IconName::ShieldAlert)
                                .text_color(rgb(WARN))
                                .flex_none(),
                        )
                        .child(
                            div()
                                .id("approval-name")
                                .flex_1()
                                .min_w_0()
                                .truncate()
                                .font_weight(FontWeight::MEDIUM)
                                .child(format!("允许 goPi 使用 {name}？"))
                                .tooltip(move |window, cx| {
                                    Tooltip::new(name.clone()).build(window, cx)
                                }),
                        ),
                )
                .child(
                    div()
                        .id(SharedString::from(format!("approval-args-{}", t.id)))
                        .max_h(rems(7.))
                        .overflow_y_scroll()
                        .px_3()
                        .py_2()
                        .rounded_lg()
                        .bg(rgb(BG))
                        .border_1()
                        .border_color(rgb(BORDER))
                        .font_family("Consolas")
                        .text_label()
                        .child(body),
                )
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .items_center()
                        .justify_end()
                        .gap_2()
                        .child(
                            ghost(SharedString::from(format!("no-{c}")), "拒绝")
                                .min_h(CONTROL)
                                .px_3()
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.approve(&c, "deny");
                                    cx.notify();
                                })),
                        )
                        .child(
                            outline(SharedString::from(format!("al-{b}")), "本会话允许此工具")
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.approve(&b, "always");
                                    cx.notify();
                                })),
                        )
                        .child(
                            primary(SharedString::from(format!("ok-{a}")), "允许一次").on_click(
                                cx.listener(move |this, _, _, cx| {
                                    this.approve(&a, "once");
                                    cx.notify();
                                }),
                            ),
                        ),
                ),
        )
        .into_any_element()
    }

    fn render_menu(&self, m: Menu, cx: &mut Context<Self>) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let id = w.id;
        match m {
            Menu::Add => {
                let mut body = div().id("menu-add").flex().flex_col().gap_0p5();
                body = body.child(
                    menu_row("attach", false)
                        .cursor_pointer()
                        .hover(|d| d.bg(rgb(HOVER)))
                        .child(icon_sm(IconName::Paperclip).text_color(rgb(MUTED)))
                        .child(div().flex_1().child("添加图片或文件"))
                        .on_click(cx.listener(move |app, _, _, cx| {
                            app.menu = None;
                            app.choose_files(id, cx);
                            cx.notify();
                        })),
                );
                for (label, value, icon) in [
                    ("引用文件", "@", IconName::AtSign),
                    ("选择命令或技能", "/", IconName::Slash),
                ] {
                    body = body.child(
                        menu_row(label, false)
                            .cursor_pointer()
                            .hover(|d| d.bg(rgb(HOVER)))
                            .child(icon_sm(icon).text_color(rgb(MUTED)))
                            .child(div().flex_1().child(label))
                            .child(kbd(value))
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.insert_trigger(id, value, window, cx)
                            })),
                    );
                }
                floating("menu-add", Side::Left, body.w(rems(15.)))
            }
            Menu::Approval => {
                let mut body = div()
                    .id("menu-approval")
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(menu_heading("本次打开的审批模式"));
                if w.view.running || !w.can_submit() {
                    return floating(
                        "menu-approval",
                        Side::Right,
                        body.child(
                            div()
                                .px_2()
                                .py_1p5()
                                .text_label()
                                .text_color(rgb(MUTED))
                                .child("请在任务结束后修改审批模式"),
                        ),
                    );
                }
                let current = w.session_approval.as_deref().unwrap_or("inherit");
                for (mode, title, desc, icon) in [
                    (
                        "inherit",
                        "跟随全局设置",
                        "使用设置页中的全局审批模式",
                        IconName::Settings,
                    ),
                    (
                        "default",
                        "执行前询问",
                        "运行命令和写入文件前先征求同意",
                        IconName::ShieldCheck,
                    ),
                    (
                        "turbo",
                        "全部允许",
                        "不再询问，包括执行命令和写入文件",
                        IconName::ShieldAlert,
                    ),
                ] {
                    let on = current == mode;
                    body = body.child(
                        menu_row(mode, on)
                            .items_start()
                            .cursor_pointer()
                            .hover(|d| d.bg(rgb(HOVER)))
                            .child(icon_sm(icon).mt_0p5().text_color(rgb(if mode == "turbo" {
                                WARN
                            } else {
                                MUTED
                            })))
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .flex()
                                    .flex_col()
                                    .child(
                                        div()
                                            .when(mode == "turbo", |d| d.text_color(rgb(WARN)))
                                            .child(title),
                                    )
                                    .child(div().text_meta().text_color(rgb(FAINT)).child(desc)),
                            )
                            .when(on, |d| {
                                d.child(icon_sm(IconName::Check).text_color(rgb(ACCENT)))
                            })
                            .on_click(cx.listener(move |app, _, _, cx| {
                                app.set_session_approval(mode);
                                cx.notify();
                            })),
                    );
                }
                floating(
                    "menu-approval",
                    Side::Right,
                    body.child(
                        div()
                            .mt_1()
                            .px_2()
                            .pt_1p5()
                            .border_t_1()
                            .border_color(rgb(BORDER))
                            .text_meta()
                            .text_color(rgb(FAINT))
                            .child("切换会话或重启后恢复全局设置；重新选择会清除本次工具授权。"),
                    ),
                )
            }
            Menu::Model => {
                let mut body = div().id("menu-model").flex().flex_col().gap_0p5();
                let mut last_provider = String::new();
                if w.models.is_empty() {
                    body = body.child(
                        div()
                            .px_2()
                            .py_1p5()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child("没有配置模型（在左下角「设置」→ 模型服务商里添加）"),
                    );
                }
                for (i, m) in w.models.iter().enumerate() {
                    if m.provider != last_provider {
                        last_provider = m.provider.clone();
                        body = body.child(menu_heading(m.provider_name.clone()));
                    }
                    let selected = w
                        .model_key
                        .as_ref()
                        .is_some_and(|(p, id)| *p == m.provider && *id == m.id);
                    let (p, id, has_key) = (m.provider.clone(), m.id.clone(), m.has_key);
                    body = body.child(
                        menu_row(SharedString::from(format!("m-{i}")), selected)
                            .when(!has_key, |d| d.text_color(rgb(FAINT)))
                            .when(has_key, |d| d.cursor_pointer().hover(|s| s.bg(rgb(HOVER))))
                            .child(div().flex_1().min_w_0().truncate().child(m.name.clone()))
                            .when(!has_key, |d| d.child(div().text_meta().child("缺 API key")))
                            .when(selected, |d| {
                                d.child(icon_sm(IconName::Check).text_color(rgb(ACCENT)))
                            })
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
                    let mut levels = div()
                        .flex()
                        .flex_wrap()
                        .gap_0p5()
                        .p_0p5()
                        .rounded_lg()
                        .bg(rgb(PANEL));
                    for level in ["off", "low", "medium", "high", "xhigh"] {
                        let on = w.thinking == level;
                        levels = levels.child(
                            div()
                                .id(SharedString::from(format!("lv-{level}")))
                                .flex()
                                .items_center()
                                .px_2()
                                .min_h(CONTROL_SM)
                                .rounded_md()
                                .text_label()
                                .cursor_pointer()
                                .when(on, |d| d.bg(tint(ACCENT, 0x2a)).text_color(rgb(ACCENT)))
                                .when(!on, |d| {
                                    d.text_color(rgb(MUTED))
                                        .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                                })
                                .child(level)
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.set_thinking(level);
                                    cx.notify();
                                })),
                        );
                    }
                    body = body.child(
                        div()
                            .mt_1()
                            .pt_1()
                            .border_t_1()
                            .border_color(rgb(BORDER))
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(menu_heading("思考强度").pt_0p5())
                            .child(div().px_1().pb_1().child(levels)),
                    );
                }
                floating("menu-model", Side::Left, body)
            }
            Menu::Context => {
                let body = div().id("menu-context").flex().flex_col().gap_2().p_1p5();
                let Some(s) = w.stats.as_ref() else {
                    return floating(
                        "menu-context",
                        Side::Right,
                        body.child(
                            div()
                                .text_label()
                                .text_color(rgb(MUTED))
                                .child("还没有用量数据"),
                        ),
                    );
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
                    .bg(rgb(BORDER_STRONG))
                    .child(
                        div()
                            .absolute()
                            .h_full()
                            .rounded_full()
                            .bg(rgb(if pct >= 0.85 { WARN } else { ACCENT }))
                            .w(relative(pct.min(1.))),
                    )
                    .child(
                        div()
                            .absolute()
                            .h(px(10.))
                            .top(px(-2.))
                            .w(px(2.))
                            .rounded_full()
                            .bg(rgb(WARN))
                            .left(relative(threshold)),
                    );
                floating(
                    "menu-context",
                    Side::Right,
                    body.child(
                        div()
                            .flex()
                            .items_baseline()
                            .gap_2()
                            .child(
                                div()
                                    .text_title()
                                    .font_weight(FontWeight::SEMIBOLD)
                                    .child(format!("{:.0}%", pct * 100.)),
                            )
                            .child(div().text_label().text_color(rgb(MUTED)).child(format!(
                                "上下文已用 {} / {}",
                                fmt_tokens(s.context_tokens),
                                fmt_tokens(s.context_window),
                            ))),
                    )
                    .child(bar)
                    .child(div().text_meta().text_color(rgb(FAINT)).child(format!(
                        "超过 {} 时自动压缩（橙色刻度）",
                        fmt_tokens(s.context_window.saturating_sub(s.reserve_tokens))
                    )))
                    .child(div().flex().justify_end().child(
                        outline("compact", "立即压缩").on_click(cx.listener(|this, _, _, cx| {
                            this.compact();
                            cx.notify();
                        })),
                    )),
                )
            }
        }
    }
}

fn fmt_tokens(n: u64) -> String {
    if n >= 1000 {
        format!("{:.1}k", n as f64 / 1000.0)
    } else {
        n.to_string()
    }
}
