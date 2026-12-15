use super::*;

impl DesktopApp {
    pub(super) fn render_thread(
        &mut self,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let w = self.current_ws().expect("current workspace");
        let id = w.id;
        let owner = cx.weak_entity();
        let state = w.timeline.list.clone();
        let show_older = w.view.before > 0
            && (w.view.items.is_empty()
                || w.loading_page()
                || state.logical_scroll_top().item_ix <= 2);
        let mut col = layout
            .column()
            .flex()
            .flex_col()
            .items_center()
            .gap_2()
            .py_1();
        if show_older {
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
                    this.load_older_history();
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
                Status::Ready if w.approval_mode == "turbo" => {
                    "免审批已开启。执行命令和写入文件前不会询问。"
                }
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
        let mut panel = div()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .on_mouse_down(MouseButton::Left, cx.listener(|app, _, _, cx| {
                if app.menu.take().is_some() {
                    cx.notify();
                }
            }));
        if show_older || w.view.items.is_empty() {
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
                .child(status_dot(if w.view.retry.is_some() { WARN } else { OK }))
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
        row_ix: usize,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(w) = self.ws(id) else {
            return div().into_any_element();
        };
        let Some(row) = w.timeline.rows.get(row_ix) else {
            return div().into_any_element();
        };
        let summary = row.summary(&w.view);
        let grouped = summary.is_some();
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
            let open = w.expanded_items.contains(&key);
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
                        this.toggle(row_ix, &key);
                        cx.notify();
                    })),
            );
            if !open {
                return row_root.child(line).into_any_element();
            }
        }
        for (i, range) in &row.parts {
            line = line.child(self.render_item(w, row_ix, *i, range.clone(), grouped, cx));
        }
        row_root.child(line).into_any_element()
    }

    fn render_item(
        &self,
        w: &Workspace,
        row_ix: usize,
        i: usize,
        range: std::ops::Range<usize>,
        grouped: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        match &w.view.items[i] {
            Item::User {
                entry_id,
                text,
                detail,
                timestamp,
            } => {
                div()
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
                                    .when(
                                        (entry_id.is_some() || *timestamp > 0)
                                            && !w.view.running
                                            && w.can_submit(),
                                        |d| {
                                            let entry_id = entry_id.clone();
                                            let ts = *timestamp;
                                            d.child(
                                                icon_button(
                                                    SharedString::from(format!("edit-{i}")),
                                                    IconName::Pencil,
                                                    "编辑并分支",
                                                )
                                                .on_click(cx.listener(move |app, _, _, cx| {
                                                    app.edit_message(entry_id.as_deref(), ts, cx)
                                                })),
                                            )
                                        },
                                    ),
                            )
                            .when_some(*detail, |d, index| {
                                d.child(self.render_detail(w, index, cx))
                            }),
                    )
                    .into_any_element()
            }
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
                        Block::Text {
                            text, done: true, ..
                        } if text.trim().is_empty() => continue,
                        Block::Text { text, revision, .. } => {
                            w.timeline.markdown(i, j, text, *revision, cx)
                        }
                        Block::Thinking { text, done } => render_thinking(
                            w,
                            row_ix,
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
                            Some(t) => self.render_tool(w, row_ix, t, grouped, cx),
                            None => div().into_any_element(),
                        },
                    };
                    col = col.child(child);
                }
                let body = blocks[range.clone()]
                    .iter()
                    .filter_map(|b| match b {
                        Block::Text {
                            text, done: true, ..
                        } if !text.trim().is_empty() => Some(text.as_str()),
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
                let open = w.expanded_items.contains(&key);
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
                            this.toggle(row_ix, &k);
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

    fn render_detail(&self, w: &Workspace, index: u64, cx: &mut Context<Self>) -> AnyElement {
        let mut col = div().flex().flex_col().gap_2();
        if let Some(entry) = w.detail(index) {
            if !entry.text.is_empty() {
                col = col.child(
                    div()
                        .font_family("Consolas")
                        .text_label()
                        .child(clip(&entry.text, 12000)),
                );
            }
            for image in &entry.images {
                col = col.child(
                    img(image.clone())
                        .max_w(relative(1.))
                        .max_h(px(360.))
                        .object_fit(ObjectFit::Contain),
                );
            }
            if entry.text.is_empty() && entry.images.is_empty() {
                col = col.child("没有可显示的内容");
            }
        } else if w.loading_detail(index) {
            col = col.child(
                div()
                    .px_3()
                    .py_1()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("正在加载内容…"),
            );
        } else {
            col = col.child(
                ghost(SharedString::from(format!("detail-{index}")), "加载内容").on_click(
                    cx.listener(move |this, _, _, cx| {
                        this.load_detail(index);
                        cx.notify();
                    }),
                ),
            );
        }
        col.into_any_element()
    }

    fn render_tool(
        &self,
        w: &Workspace,
        row_ix: usize,
        t: &ToolView,
        grouped: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let key = format!("tool-{grouped}-{}-{}-{}", w.id, w.view.history_id, t.id);
        let open = grouped != w.expanded_items.contains(&key);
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
        let detail_index = t.detail;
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
                        this.toggle_tool(row_ix, &k, detail_index, grouped);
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
                && let Some(entry) = w.detail(index).filter(|e| !e.text.is_empty())
            {
                card = card.child(copy_error(&t.id, &entry.text, cx));
            }
            card = card.child(
                div()
                    .px_3()
                    .py_2()
                    .border_t_1()
                    .border_color(rgb(BORDER))
                    .child(self.render_detail(w, index, cx)),
            );
        }
        if open && t.detail.is_none() && t.status == ToolStatus::Error && !output.is_empty() {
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
}

fn render_thinking(
    w: &Workspace,
    row_ix: usize,
    key: String,
    text: &str,
    done: bool,
    grouped: bool,
    cx: &mut Context<DesktopApp>,
) -> AnyElement {
    let key = if grouped { format!("group-{key}") } else { key };
    let open = !done || (grouped != w.expanded_items.contains(&key));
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
                    this.toggle(row_ix, &k);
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

fn fmt_ms(ms: u64) -> String {
    if ms < 60_000 {
        format!("{:.1} 秒", ms as f64 / 1000.0)
    } else {
        format!("{} 分 {} 秒", ms / 60_000, (ms % 60_000) / 1000)
    }
}

fn tool_summary(t: &ToolView) -> String {
    for k in ["path", "command", "pattern"] {
        if let Some(v) = t.args.get(k).and_then(|v| v.as_str()) {
            return v.lines().next().unwrap_or("").chars().take(80).collect();
        }
    }
    String::new()
}
