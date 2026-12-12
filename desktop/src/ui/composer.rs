use super::*;

impl DesktopApp {
    pub(super) fn render_composer(
        &mut self,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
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

fn fmt_tokens(n: u64) -> String {
    if n >= 1000 {
        format!("{:.1}k", n as f64 / 1000.0)
    } else {
        n.to_string()
    }
}
