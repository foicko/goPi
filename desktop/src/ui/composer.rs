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
fn floating(side: Side, body: Stateful<Div>) -> AnyElement {
    let border = if is_dark() {
        with_alpha(0xffffff, 0x26)
    } else {
        rgb(pal().border_strong)
    };
    div()
        .absolute()
        .bottom_full()
        .pb_2()
        .map(|d| match side {
            Side::Left => d.left_0().max_w_full(),
            Side::Right => d.right_0().max_w_full(),
            Side::Full => d.left_0().right_0(),
        })
        .child(
            body.occlude()
                .max_h(rems(20.))
                .overflow_y_scroll()
                .p_1p5()
                .r_panel()
                .border_1()
                .border_color(border)
                .bg(rgb(pal().raised)),
        )
        .into_any_element()
}

/// A selectable row inside a floating menu.
fn menu_row(id: impl Into<ElementId>, selected: bool) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .gap_2()
        .px_2p5()
        .py_1p5()
        .r_row()
        .text_label()
        .when(selected, |d| d.bg(selected_bg()))
}

fn menu_heading(text: impl Into<SharedString>) -> Div {
    div()
        .px_2()
        .pt_1p5()
        .pb_0p5()
        .text_meta()
        .font_weight(FontWeight::MEDIUM)
        .text_color(rgb(pal().faint))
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
        .px_2p5()
        .min_h(CONTROL_SM)
        .r_button()
        .text_label()
        .text_color(rgb(if open { pal().text } else { pal().muted }))
        .when(open, |d| d.bg(sidebar_hover_bg()))
        .cursor_pointer()
        .hover(|s| s.bg(sidebar_hover_bg()).text_color(rgb(pal().text)))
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

fn thinking_label(level: &str) -> &str {
    match level {
        "off" => "关",
        "low" => "低",
        "medium" => "中",
        "high" => "高",
        "xhigh" => "超高",
        other => other,
    }
}

/// Model name without its provider prefix, matching the rows inside the picker.
fn short_model(w: &Workspace) -> String {
    if let Some((provider, id)) = &w.model_key {
        if let Some(m) = w
            .models
            .iter()
            .find(|m| &m.provider == provider && &m.id == id)
        {
            return m.name.clone();
        }
        return id.clone();
    }
    w.model_label
        .as_deref()
        .map(|s| s.rsplit_once(" · ").map_or(s, |(_, name)| name).to_owned())
        .unwrap_or_else(|| "选择模型".into())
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
        let queued: Vec<(&str, &String)> = w
            .view
            .queue_steering
            .iter()
            .map(|s| ("插话", s))
            .chain(w.view.queue_follow_up.iter().map(|s| ("追加", s)))
            .collect();
        let has_queue = !queued.is_empty();
        for (q_ix, (kind, text)) in queued.into_iter().enumerate() {
            let full = text.clone();
            queue = queue.child(
                div()
                    .id(SharedString::from(format!("queued-{q_ix}")))
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_3()
                    .py_1p5()
                    .r_input()
                    .bg(rgb(pal().panel))
                    .text_label()
                    .tooltip(move |window, cx| Tooltip::new(full.clone()).build(window, cx))
                    .child(
                        div()
                            .flex_none()
                            .px_2()
                            .r_button()
                            .border_1()
                            .border_color(rgb(pal().border))
                            .text_meta()
                            .text_color(rgb(pal().muted))
                            .child(format!("{kind} · 排队中")),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_color(rgb(pal().muted))
                            .child(text.to_string()),
                    )
                    .when(q_ix == 0 && has_queue, |d| {
                        d.child(ghost("clear-queue", "撤回").on_click(cx.listener(
                            move |this, _, _, cx| {
                                this.send(
                                    id,
                                    "clear_queue",
                                    serde_json::Value::Null,
                                    crate::app::Pending::Plain,
                                );
                                this.notify(Dirty::COMPOSER, cx);
                            },
                        )))
                    }),
            );
        }

        let model = short_model(w);
        let full_model = w.model_label.clone().unwrap_or_else(|| model.clone());
        let thinking = match w.thinking.as_str() {
            "" | "off" => String::new(),
            l => format!(" · {}", thinking_label(l)),
        };
        let ctx = w
            .stats
            .as_ref()
            .filter(|s| s.context_window > 0)
            .map(|s| (s.context_tokens * 100 / s.context_window).min(100));
        let stop = |cx: &mut Context<Self>| {
            round("stop")
                .bg(rgb(pal().text))
                .cursor_pointer()
                .hover(|s| s.opacity(0.85))
                .child(div().size(rems(0.625)).rounded(px(2.)).bg(rgb(pal().bg)))
                .tooltip(|window, cx| Tooltip::new("停止  Esc").build(window, cx))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.abort();
                    this.notify(Dirty::ALL, cx);
                }))
        };
        let can_send = ready && !empty;
        let send_or_stop = if running && empty {
            stop(cx)
        } else {
            round("send")
                .when(can_send, |d| {
                    d.bg(rgb(pal().accent))
                        .cursor_pointer()
                        .hover(|s| s.opacity(0.88))
                })
                .when(!can_send, |d| d.bg(rgb(pal().hover)))
                .child(icon_sm(IconName::ArrowUp).text_color(rgb(if can_send {
                    pal().accent_fg
                } else {
                    pal().faint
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
                            app.notify(Dirty::COMPOSER, cx);
                        })),
                )
            })
            .child(
                div()
                    .id("model")
                    .flex()
                    .items_center()
                    .px_2p5()
                    .min_h(CONTROL_SM)
                    .gap_1()
                    .mono()
                    .text_meta()
                    .text_color(rgb(if model_open { pal().text } else { pal().muted }))
                    .when(model_open, |d| d.bg(rgb(pal().hover)))
                    .r_button()
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(pal().hover)).text_color(rgb(pal().text)))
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
                        Tooltip::new(format!("{full_model}{thinking}")).build(window, cx)
                    })
                    .flex_shrink(1.)
                    .min_w_0()
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.menu = (this.menu != Some(Menu::Model)).then_some(Menu::Model);
                        this.notify(Dirty::COMPOSER, cx);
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
                        .text_color(rgb(pal().faint))
                        .child(self.indicators.spinner("composer-busy", pal().faint, cx))
                        .when(!compact, |d| d.child(text)),
                )
            })
            .child(
                pill(
                    "approval",
                    match w.approval_mode.as_str() {
                        "turbo" => IconName::ShieldAlert,
                        "auto_edit" => IconName::FilePen,
                        _ => IconName::ShieldCheck,
                    },
                    match (w.session_approval.is_some(), w.approval_mode.as_str()) {
                        (true, "turbo") => "本次免审批",
                        (false, "turbo") => "全局免审批",
                        (true, "auto_edit") => "本次自动编辑",
                        (false, "auto_edit") => "自动编辑",
                        (true, _) => "本次审批",
                        (false, "default") => "默认审批",
                        _ => "审批模式",
                    },
                    self.menu == Some(Menu::Approval),
                )
                .flex_none()
                .whitespace_nowrap()
                .when(turbo, |d| d.text_color(rgb(pal().warn)))
                .tooltip(|window, cx| {
                    Tooltip::new("审批模式  Shift+Tab 切换自动编辑").build(window, cx)
                })
                .on_click(cx.listener(|this, _, _, cx| {
                    this.menu = (this.menu != Some(Menu::Approval)).then_some(Menu::Approval);
                    this.notify(Dirty::COMPOSER, cx);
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
                    .h(CONTROL_SM)
                    .px_2()
                    .cursor_pointer()
                    .r_button()
                    .when(self.menu == Some(Menu::Context), |d| d.bg(rgb(pal().hover)))
                    .hover(|d| d.bg(rgb(pal().hover)))
                    // A bar with a number instead of a ring: a nearly empty ring
                    // reads as a loading spinner.
                    .child({
                        let fill = match ctx {
                            Some(p) if p >= 50 => context_level(p as f32 / 100.),
                            _ => pal().muted,
                        };
                        let used = ctx.unwrap_or_default().min(100) as f32 / 100.;
                        div()
                            .w(rems(1.25))
                            .h(px(4.))
                            .rounded_full()
                            .bg(rgb(pal().border_strong))
                            .child(div().h_full().w(relative(used)).r_button().bg(rgb(fill)))
                    })
                    .when_some(ctx, |d, p| {
                        d.child(
                            div()
                                .coord()
                                .text_color(rgb(if p >= 50 {
                                    context_level(p as f32 / 100.)
                                } else {
                                    pal().faint
                                }))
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
                        this.notify(Dirty::COMPOSER, cx);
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
                .r_input()
                .border_1()
                .border_color(if is_dark() {
                    if focused {
                        with_alpha(0xffffff, 0x24)
                    } else {
                        hairline()
                    }
                } else if focused {
                    rgb(pal().border_strong)
                } else {
                    rgb(pal().border)
                })
                .bg(rgb(pal().card))
                .drag_over::<ExternalPaths>(|s, _, _, _| {
                    s.border_color(rgb(pal().focus)).bg(rgb(pal().hover))
                })
                .when(w.composer.expanded, |d| d.flex_1().min_h_0())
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
            .when_some(w.view.question.as_ref(), |d, q| {
                d.child(self.render_question(q, cx))
            })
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
                                    .text_color(rgb(pal().faint))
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
            let leading: AnyElement = match f {
                Attachment::Picture {
                    thumb: Some(thumb), ..
                } => img(thumb.0.clone())
                    .size(px(20.))
                    .rounded_sm()
                    .object_fit(ObjectFit::Cover)
                    .flex_none()
                    .into_any_element(),
                Attachment::Picture { .. } => icon_sm(IconName::Image)
                    .text_color(rgb(pal().muted))
                    .flex_none()
                    .into_any_element(),
                Attachment::Paste(_) => icon_sm(IconName::FileText)
                    .text_color(rgb(pal().muted))
                    .flex_none()
                    .into_any_element(),
                Attachment::Reference(_) => icon_sm(IconName::Paperclip)
                    .text_color(rgb(pal().muted))
                    .flex_none()
                    .into_any_element(),
            };
            list = list.child(
                div()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .pl_2()
                    .r_button()
                    .bg(rgb(pal().panel))
                    .text_label()
                    .child(leading)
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
                    .hover(|d| d.bg(rgb(pal().hover)))
                    .child(
                        icon_sm(if s.command {
                            IconName::Slash
                        } else {
                            IconName::FileText
                        })
                        .text_color(rgb(if on { pal().accent } else { pal().faint }))
                        .flex_none(),
                    )
                    .child(
                        div()
                            .flex_none()
                            .max_w(relative(0.6))
                            .truncate()
                            .text_color(rgb(pal().text))
                            .child(s.value.clone()),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_color(rgb(pal().muted))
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
                .border_color(rgb(pal().border))
                .text_meta()
                .text_color(rgb(pal().faint))
                .child("↑↓ 选择 · Tab / Enter 确认 · Esc 关闭"),
        );
        floating(Side::Full, body)
    }

    fn render_question(&self, q: &Question, cx: &mut Context<Self>) -> AnyElement {
        let mut options = div().flex().flex_col().gap_1();
        for (i, (label, desc)) in q.options.iter().enumerate() {
            let (call, answer) = (q.tool_call_id.clone(), label.clone());
            options = options.child(
                div()
                    .id(SharedString::from(format!("q-opt-{}-{i}", q.tool_call_id)))
                    .flex()
                    .items_start()
                    .gap_2()
                    .px_3()
                    .py_2()
                    .r_input()
                    .border_1()
                    .border_color(rgb(pal().border))
                    .cursor_pointer()
                    .hover(|d| {
                        d.bg(rgb(pal().hover))
                            .border_color(rgb(pal().border_strong))
                    })
                    .child(
                        div()
                            .flex_none()
                            .w(rems(1.25))
                            .coord()
                            .text_color(rgb(pal().faint))
                            .child(format!("{}", i + 1)),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().strong().child(label.clone()))
                            .when(!desc.is_empty(), |d| {
                                d.child(
                                    div()
                                        .text_label()
                                        .text_color(rgb(pal().muted))
                                        .child(desc.clone()),
                                )
                            }),
                    )
                    .when(i == 0 && q.options.len() > 1, |d| {
                        d.child(
                            div()
                                .flex_none()
                                .text_meta()
                                .text_color(rgb(pal().faint))
                                .child("推荐"),
                        )
                    })
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.answer_question(&call, Some(&answer));
                        this.notify(Dirty::ALL, cx);
                    })),
            );
        }
        let skip = q.tool_call_id.clone();
        div()
            .flex_none()
            .flex()
            .flex_col()
            .gap_2()
            .p_3()
            .r_panel()
            .bg(rgb(pal().card))
            .map(|d| {
                if is_dark() {
                    d.border_1().border_color(tint(pal().waiting, 0x80))
                } else {
                    d.border_2().border_color(rgb(pal().waiting))
                }
            })
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_2()
                    .child(status_ring().mt_1().flex_none())
                    .child(
                        div()
                            .id("question-text")
                            .flex_1()
                            .min_w_0()
                            .max_h(rems(8.))
                            .overflow_y_scroll()
                            .strong()
                            .child(q.question.clone()),
                    ),
            )
            .when(!q.options.is_empty(), |d| d.child(options))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .text_meta()
                            .text_color(rgb(pal().faint))
                            .child(if q.options.is_empty() {
                                "在下方输入回答，按 Enter 发送"
                            } else {
                                "按 1–4 快捷选择，或在下方输入其他回答按 Enter 发送"
                            }),
                    )
                    .child(
                        ghost(SharedString::from(format!("q-skip-{skip}")), "跳过")
                            .min_h(CONTROL)
                            .px_3()
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.answer_question(&skip, None);
                                this.notify(Dirty::ALL, cx);
                            })),
                    ),
            )
            .into_any_element()
    }

    fn render_approval(&self, t: &ToolView, cx: &mut Context<Self>) -> AnyElement {
        let (a, b, c) = (t.id.clone(), t.id.clone(), t.id.clone());
        let name = t.name.clone();
        let is_file_edit = matches!(t.name.as_str(), "edit" | "write");
        let (_, preview, _, _) =
            super::thread::render_args_preview(&t.name, &t.args, &t.args_text, 4000, 60);
        div()
            .flex_none()
            .flex()
            .flex_col()
            .gap_2()
            .p_3()
            .r_panel()
            .bg(rgb(pal().card))
            .map(|d| {
                if is_dark() {
                    d.border_1().border_color(tint(pal().waiting, 0x80))
                } else {
                    d.border_2().border_color(rgb(pal().waiting))
                }
            })
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        icon_sm(IconName::ShieldAlert)
                            .text_color(rgb(pal().waiting))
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
                    .max_h(rems(if is_file_edit { 11. } else { 7. }))
                    .overflow_y_scroll()
                    .px_3()
                    .py_2()
                    .r_input()
                    .bg(rgb(pal().well))
                    .child(preview),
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
                            .child(kbd("N"))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.approve(&c, "deny");
                                this.notify(Dirty::ALL, cx);
                            })),
                    )
                    .child(
                        outline(SharedString::from(format!("al-{b}")), "本会话允许此工具")
                            .child(kbd("A"))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.approve(&b, "always");
                                this.notify(Dirty::ALL, cx);
                            })),
                    )
                    .child(
                        primary(SharedString::from(format!("ok-{a}")), "允许一次")
                            .child(
                                div()
                                    .flex_none()
                                    .px_1()
                                    .rounded_sm()
                                    .border_1()
                                    .border_color(with_alpha(pal().accent_fg, 0x66))
                                    .coord()
                                    .text_color(rgb(pal().accent_fg))
                                    .child("Y"),
                            )
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.approve(&a, "once");
                                this.notify(Dirty::ALL, cx);
                            })),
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
                        .hover(|d| d.bg(rgb(pal().hover)))
                        .child(icon_sm(IconName::Paperclip).text_color(rgb(pal().muted)))
                        .child(div().flex_1().child("添加图片或文件"))
                        .on_click(cx.listener(move |app, _, _, cx| {
                            app.menu = None;
                            app.choose_files(id, cx);
                            app.notify(Dirty::COMPOSER, cx);
                        })),
                );
                for (label, value, icon) in [
                    ("引用文件", "@", IconName::AtSign),
                    ("选择命令或技能", "/", IconName::Slash),
                ] {
                    body = body.child(
                        menu_row(label, false)
                            .cursor_pointer()
                            .hover(|d| d.bg(rgb(pal().hover)))
                            .child(icon_sm(icon).text_color(rgb(pal().muted)))
                            .child(div().flex_1().child(label))
                            .child(kbd(value))
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.insert_trigger(id, value, window, cx)
                            })),
                    );
                }
                floating(Side::Left, body.w(rems(15.)).max_w_full())
            }
            Menu::Approval => {
                let mut body = div()
                    .id("menu-approval")
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(menu_heading("审批模式"));
                if w.view.running || !w.can_submit() {
                    return floating(
                        Side::Right,
                        body.w(rems(16.)).max_w_full().child(
                            div()
                                .px_2()
                                .py_1p5()
                                .text_label()
                                .text_color(rgb(pal().muted))
                                .child("请在任务结束后修改"),
                        ),
                    );
                }
                let current = w.session_approval.as_deref().unwrap_or("inherit");
                for (mode, title, desc, icon) in [
                    ("inherit", "跟随全局", "沿用设置页默认", IconName::Settings),
                    ("default", "执行前询问", "命令与写入前询问", IconName::ShieldCheck),
                    ("auto_edit", "自动编辑", "区内改文件免问，命令仍问", IconName::FilePen),
                    ("turbo", "全部允许", "命令与写入均不询问", IconName::ShieldAlert),
                ] {
                    let on = current == mode;
                    body = body.child(
                        menu_row(mode, on)
                            .items_start()
                            .cursor_pointer()
                            .when(!on, |d| d.hover(|d| d.bg(sidebar_hover_bg())))
                            .child(icon_sm(icon).mt_0p5().text_color(rgb(if mode == "turbo" {
                                pal().warn
                            } else {
                                pal().muted
                            })))
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .flex()
                                    .flex_col()
                                    .child(
                                        div()
                                            .when(mode == "turbo", |d| {
                                                d.text_color(rgb(pal().warn))
                                            })
                                            .child(title),
                                    )
                                    .child(
                                        div().text_meta().text_color(rgb(pal().faint)).child(desc),
                                    ),
                            )
                            .when(on, |d| {
                                d.child(icon_sm(IconName::Check).text_color(rgb(pal().accent)))
                            })
                            .on_click(cx.listener(move |app, _, _, cx| {
                                app.set_session_approval(mode);
                                app.notify(Dirty::THREAD | Dirty::COMPOSER, cx);
                            })),
                    );
                }
                floating(Side::Right, body.w(rems(16.)).max_w_full())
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
                            .text_color(rgb(pal().muted))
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
                            .when(!has_key, |d| d.text_color(rgb(pal().faint)))
                            .when(has_key, |d| {
                                d.cursor_pointer().hover(|s| s.bg(rgb(pal().hover)))
                            })
                            .child(div().flex_1().min_w_0().truncate().child(m.name.clone()))
                            .when(!has_key, |d| d.child(div().text_meta().child("缺 API key")))
                            .when(selected, |d| {
                                d.child(icon_sm(IconName::Check).text_color(rgb(pal().accent)))
                            })
                            .on_click(cx.listener(move |this, _, _, cx| {
                                if has_key {
                                    this.set_model(&p, &id);
                                    this.menu = None;
                                }
                                this.notify(Dirty::COMPOSER, cx);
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
                    let dark = is_dark();
                    let mut levels = div()
                        .w_full()
                        .flex()
                        .gap_0p5()
                        .p_0p5()
                        .map(|d| {
                            if dark {
                                d.rounded(px(8.)).bg(segment_track_bg())
                            } else {
                                d.r_button().bg(rgb(pal().panel))
                            }
                        });
                    for level in ["off", "low", "medium", "high", "xhigh"] {
                        let on = w.thinking == level;
                        levels = levels.child(
                            div()
                                .id(SharedString::from(format!("lv-{level}")))
                                .flex_1()
                                .flex()
                                .items_center()
                                .justify_center()
                                .px_1p5()
                                .min_h(CONTROL_SM)
                                .r_button()
                                .text_meta()
                                .whitespace_nowrap()
                                .cursor_pointer()
                                .when(on && dark, |d| {
                                    // Popover itself is LIGHT_GREY, so raise the active
                                    // segment above it instead of blending in.
                                    d.bg(with_alpha(0xffffff, 0x22))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(rgb(pal().text))
                                })
                                .when(on && !dark, |d| {
                                    d.bg(rgb(pal().accent))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(rgb(pal().accent_fg))
                                })
                                .when(!on, |d| {
                                    d.text_color(rgb(pal().muted)).hover(|s| {
                                        s.bg(sidebar_hover_bg()).text_color(rgb(pal().text))
                                    })
                                })
                                .child(thinking_label(level))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.set_thinking(level);
                                    this.notify(Dirty::COMPOSER, cx);
                                })),
                        );
                    }
                    body = body.child(
                        div()
                            .mt_1()
                            .pt_1()
                            .border_t_1()
                            .border_color(hairline())
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(menu_heading("思考强度").pt_0p5())
                            .child(div().px_1().pb_1().child(levels)),
                    );
                }
                floating(Side::Left, body.w(rems(16.)).max_w_full())
            }
            Menu::Context => {
                let body = div()
                    .id("menu-context")
                    .w(rems(21.))
                    .max_w_full()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .p_1p5();
                let Some(s) = w.stats.as_ref() else {
                    return floating(
                        Side::Right,
                        body.child(
                            div()
                                .text_label()
                                .text_color(rgb(pal().muted))
                                .child("还没有用量数据"),
                        ),
                    );
                };
                let window = s.context_window.max(1) as f32;
                let used = s.context_tokens.min(s.context_window);
                let system = s.system_tokens.min(used);
                let pct = s.context_tokens as f32 / window;
                let threshold = s.context_window.saturating_sub(s.reserve_tokens);
                let level = context_level(pct);
                let seg = |share: f32, color: u32| {
                    div()
                        .h_full()
                        .w(relative(share.clamp(0., 1.)))
                        .bg(rgb(color))
                };
                let bar = div()
                    .relative()
                    .h(px(8.))
                    .w_full()
                    .rounded_full()
                    .overflow_hidden()
                    .bg(rgb(pal().border))
                    .child(
                        div()
                            .flex()
                            .size_full()
                            .child(seg(system as f32 / window, pal().border_strong))
                            .child(seg((used - system) as f32 / window, level)),
                    )
                    .when(s.auto_compaction && s.context_window > 0, |d| {
                        d.child(
                            div()
                                .absolute()
                                .top_0()
                                .bottom_0()
                                .w(px(2.))
                                .bg(rgb(pal().text))
                                .left(relative(threshold as f32 / window)),
                        )
                    });
                let swatch = |color: u32| {
                    div()
                        .flex_none()
                        .size(px(8.))
                        .rounded(px(2.))
                        .bg(rgb(color))
                };
                let line = |mark: Div, label: &'static str, value: String| {
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .text_label()
                        .child(mark)
                        .child(div().flex_1().text_color(rgb(pal().muted)).child(label))
                        .child(div().coord().text_color(rgb(pal().text)).child(value))
                };
                let mut panel = body
                    .child(
                        div()
                            .flex()
                            .items_baseline()
                            .gap_2()
                            .child(
                                div()
                                    .heading_sm()
                                    .text_color(rgb(if pct >= 0.5 { level } else { pal().text }))
                                    .child(format!("{:.0}%", pct * 100.)),
                            )
                            .child(
                                div()
                                    .text_label()
                                    .text_color(rgb(pal().muted))
                                    .child(format!(
                                        "上下文 {} / {}",
                                        fmt_tokens(s.context_tokens),
                                        fmt_tokens(s.context_window),
                                    )),
                            ),
                    )
                    .child(bar)
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(line(
                                swatch(pal().border_strong),
                                "系统提示与工具",
                                format!("≈{}", fmt_tokens(system)),
                            ))
                            .child(line(swatch(level), "对话", fmt_tokens(used - system)))
                            .child(line(
                                div()
                                    .flex_none()
                                    .w(px(8.))
                                    .flex()
                                    .justify_center()
                                    .child(div().w(px(2.)).h(px(10.)).bg(rgb(pal().text))),
                                "自动压缩",
                                if s.auto_compaction {
                                    format!("超过 {}", fmt_tokens(threshold))
                                } else {
                                    "已关闭".into()
                                },
                            )),
                    );
                let u = s.usage;
                if u.sum() > 0 {
                    let mut usage = div()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .pt_2()
                        .border_t_1()
                        .border_color(rgb(pal().border))
                        .child(menu_heading("本会话用量").pt_0())
                        .child(line(
                            div(),
                            "输入 / 输出",
                            format!("{} / {}", fmt_tokens(u.input), fmt_tokens(u.output)),
                        ));
                    if let Some(rate) = u.cache_rate() {
                        usage = usage
                            .child(line(
                                div(),
                                "缓存读取 / 写入",
                                format!(
                                    "{} / {}",
                                    fmt_tokens(u.cache_read),
                                    fmt_tokens(u.cache_write)
                                ),
                            ))
                            .child(line(div(), "缓存命中率", format!("{:.0}%", rate * 100.)));
                    }
                    panel = panel.child(usage);
                }
                floating(
                    Side::Right,
                    panel.child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .pt_2()
                            .border_t_1()
                            .border_color(rgb(pal().border))
                            .child(
                                div()
                                    .flex_1()
                                    .text_meta()
                                    .text_color(rgb(pal().faint))
                                    .child(if s.compactions > 0 {
                                        format!("已压缩 {} 次", s.compactions)
                                    } else {
                                        "压缩会把较早的对话换成摘要".into()
                                    }),
                            )
                            .child(outline("compact", "立即压缩").on_click(cx.listener(
                                |this, _, _, cx| {
                                    this.compact();
                                    this.notify(Dirty::ALL, cx);
                                },
                            ))),
                    ),
                )
            }
        }
    }
}

/// Context meter color: neutral below half, warning to 80%, then danger.
fn context_level(used: f32) -> u32 {
    if used >= 0.8 {
        pal().danger
    } else if used >= 0.5 {
        pal().warn
    } else {
        pal().accent
    }
}

fn fmt_tokens(n: u64) -> String {
    if n >= 1000 {
        format!("{:.1}k", n as f64 / 1000.0)
    } else {
        n.to_string()
    }
}
