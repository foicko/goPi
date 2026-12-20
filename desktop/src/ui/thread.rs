use crate::workspaces::ThinkingMode;
mod terminal;
use super::*;

/// Starter prompts offered on an empty conversation. Clicking one fills the
/// composer so it can be edited before sending.
const STARTERS: [(IconName, &str); 4] = [
    (IconName::FolderOpen, "介绍这个项目的结构和关键模块"),
    (IconName::Search, "找出代码里可能存在的 bug"),
    (IconName::Terminal, "运行测试并修复失败的用例"),
    (IconName::FileText, "总结最近的 Git 提交记录"),
];

/// Hover group shared by every timeline row; only one row is hovered at a time.
const ROW_GROUP: &str = "timeline-row";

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
        let older_pill = show_older.then(|| {
            let loading = w.loading_page();
            let border = if is_dark() {
                with_alpha(0xffffff, 0x26)
            } else {
                rgb(pal().border_strong)
            };
            div()
                .absolute()
                .top_2()
                .left_0()
                .right_0()
                .flex()
                .justify_center()
                .child(
                    div()
                        .id("history-page")
                        .occlude()
                        .flex()
                        .items_center()
                        .gap_1p5()
                        .px_3()
                        .py_1()
                        .rounded_full()
                        .bg(rgb(pal().raised))
                        .border_1()
                        .border_color(border)
                        .text_label()
                        .text_color(rgb(pal().muted))
                        .when(!loading, |d| {
                            d.cursor_pointer().hover(|s| {
                                s.border_color(rgb(pal().focus)).text_color(rgb(pal().text))
                            })
                        })
                        .map(|d| {
                            if loading {
                                d.child(self.indicators.spinner("history-spinner", pal().muted, cx))
                                    .child("正在加载…")
                            } else {
                                d.child(icon_sm(IconName::ArrowUp))
                                    .child(format!("加载更早的消息（还有 {} 条）", w.view.before))
                            }
                        })
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.load_older_history();
                            this.notify(Dirty::THREAD, cx);
                        })),
                )
        });
        let mut panel = div()
            .relative()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|app, _, _, cx| {
                    if app.menu.take().is_some() {
                        app.notify(Dirty::COMPOSER, cx);
                    }
                }),
            );
        if w.view.items.is_empty() {
            let col = layout
                .column()
                .flex()
                .flex_col()
                .items_center()
                .gap_2()
                .py_1()
                .flex_1()
                .min_h_0()
                .justify_center()
                .overflow_hidden()
                .child(self.render_welcome(w, layout, cx));
            panel = panel.child(col);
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
                layout.column().child(
                    callout(pal().danger, IconName::CircleAlert)
                        .mt_0()
                        .mb_1()
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .truncate()
                                .child(format!("运行出错：{e}")),
                        )
                        .child(copy_error("settled", e, cx)),
                ),
            );
        }
        let phase = w.phase().filter(|_| !w.view.approval_pending());
        let jump = (!state.is_following_tail() && !w.view.items.is_empty()).then(|| {
            let border = if is_dark() {
                with_alpha(0xffffff, 0x26)
            } else {
                rgb(pal().border_strong)
            };
            div()
                .absolute()
                .left_0()
                .right_0()
                .bottom(rems(if phase.is_some() { 2.25 } else { 0.75 }))
                .flex()
                .justify_center()
                .child(
                    div()
                        .id("latest")
                        .occlude()
                        .flex()
                        .items_center()
                        .gap_1p5()
                        .px_3()
                        .py_1()
                        .rounded_full()
                        .bg(rgb(pal().raised))
                        .border_1()
                        .border_color(border)
                        .text_label()
                        .cursor_pointer()
                        .hover(|s| s.border_color(rgb(pal().focus)))
                        .child(icon_sm(IconName::ArrowDown))
                        .child("回到最新")
                        .on_click(cx.listener(move |this, _, _, cx| {
                            state.set_follow_mode(FollowMode::Tail);
                            this.notify(Dirty::THREAD, cx);
                        })),
                )
        });
        panel
            .child(self.status_view.clone())
            .children(older_pill)
            .children(jump)
            .into_any_element()
    }

    pub(super) fn render_status_bar(
        &self,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let Some(w) = self.current_ws() else {
            return div().into_any_element();
        };
        let mut status = layout
            .column()
            .flex()
            .items_center()
            .gap_2()
            .text_label()
            .text_color(rgb(pal().muted));
        let phase = w.phase().filter(|_| !w.view.approval_pending());
        if let Some(phase) = phase {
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
                .h(rems(1.75))
                .map(|d| {
                    if w.view.retry.is_some() {
                        d.child(status_dot(pal().warn))
                    } else {
                        d.child(self.indicators.spinner("phase-spinner", pal().accent, cx))
                    }
                })
                .child(div().min_w_0().truncate().child(label));
        }
        status.into_any_element()
    }

    fn render_welcome(
        &self,
        w: &Workspace,
        layout: ChatLayout,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let ready = w.status == Status::Ready;
        let hint = match w.status {
            Status::Starting => "正在启动 gopi…",
            Status::Stopped => "gopi 还没启动，发消息时自动启动。",
            Status::Missing => "找不到这个文件夹。",
            Status::Failed(_) => "gopi 已退出，点上面的「重启」。",
            Status::Ready if w.approval_mode == "turbo" => {
                "免审批已开启：执行命令和写入文件前不会询问。"
            }
            Status::Ready if w.approval_mode == "auto_edit" => {
                "自动编辑已开启：工作区内的文件修改直接执行，运行命令前仍会询问。"
            }
            Status::Ready => "gopi 会在这个文件夹里读写文件、运行命令，执行前默认先征求你的同意。",
        };
        let mut starters = div()
            .mt_4()
            .w_full()
            .max_w(rems(36.))
            .flex()
            .flex_wrap()
            .justify_center()
            .gap_2();
        let field_h = layout.field_h;
        for (i, (icon, text)) in STARTERS.into_iter().enumerate() {
            starters = starters.child(
                div()
                    .id(("starter", i))
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_4()
                    .py_2()
                    .r_button()
                    .border_1()
                    .border_color(rgb(pal().border))
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .cursor_pointer()
                    .hover(|s| s.border_color(rgb(pal().focus)).text_color(rgb(pal().text)))
                    .child(icon_sm(icon).text_color(rgb(pal().accent)))
                    .child(text)
                    .on_click(
                        cx.listener(move |this, _, window, cx| this.restore_text(text, window, cx)),
                    ),
            );
        }
        div()
            .w_full()
            .min_w_0()
            .text_center()
            .flex()
            .flex_col()
            .items_center()
            .gap_2()
            .map(|d| {
                if field_h >= 160. {
                    d.child(hero_card("hero-workspace", Surface::Pale, field_h, "π").mb_4())
                } else {
                    d.child(
                        logo(rems(2.75))
                            .when(is_dark(), |d| d.r_panel())
                            .text_title()
                            .mb_3(),
                    )
                }
            })
            .child(div().heading().child(w.entry.name.clone()))
            .child(
                div()
                    .max_w_full()
                    .truncate()
                    .coord()
                    .text_color(rgb(pal().faint))
                    .child(w.entry.path.display().to_string()),
            )
            .child(
                div()
                    .pt_2()
                    .max_w(rems(30.))
                    .text_color(rgb(pal().muted))
                    .line_height(relative(1.6))
                    .child(hint),
            )
            .when(ready, |d| d.child(starters))
            .into_any_element()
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
        let row_key = row
            .parts
            .first()
            .map(|(first, range)| format!("row-{}-{}", w.timeline.stable(*first), range.start))
            .unwrap_or_else(|| format!("row-{row_ix}"));
        let row_root = div()
            .id(SharedString::from(row_key))
            .group(ROW_GROUP)
            .w_full()
            .flex()
            .justify_center();
        let mut line = layout
            .column()
            .py(px(7. + self.metrics.extra))
            .flex()
            .flex_col()
            .gap_2();
        if let Some(summary) = summary {
            let (first, range) = &row.parts[0];
            let key = format!(
                "activity-{id}-{}-{}",
                w.timeline.stable(*first),
                range.start
            );
            let mut default_group = false;
            let active = summary.starts_with("正在");
            let duration = row.duration_ms(&w.view);
            let mut children = Vec::new();
            let mut details = Vec::new();
            let mut any_closed = false;
            for (i, part) in &row.parts {
                let Item::Assistant { blocks, .. } = &w.view.items[*i] else {
                    continue;
                };
                for j in part.clone() {
                    match &blocks[j] {
                        Block::Thinking { text, done } if !(*done && text.trim().is_empty()) => {
                            let ck = thinking_key(w, *i, j);
                            default_group |= self.config.thinking_mode != ThinkingMode::Compact;
                            if !w.is_item_open(
                                &ck,
                                self.config.thinking_mode != ThinkingMode::Compact,
                            ) {
                                any_closed = true;
                            }
                            children.push(ck);
                        }
                        Block::Tool { tool_call_id } => {
                            if let Some(t) = w.view.tools.get(tool_call_id) {
                                let ck = tool_key(w, &t.id);
                                if !w.is_item_open(&ck, tool_default_open(t.status)) {
                                    any_closed = true;
                                }
                                children.push(ck);
                                if let Some(detail) = t.detail {
                                    details.push(detail);
                                }
                            }
                        }
                        _ => {}
                    }
                }
            }
            default_group |= children.iter().any(|k| w.fold_state.get(k) == Some(&true));
            let open = w.is_item_open(&key, default_group);
            let k = key.clone();
            let arrow = fold_arrow(w, &key, open);
            let mut header = div().flex().items_center().gap_1().child(
                div()
                    .id(SharedString::from(key))
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .min_h(CONTROL_SM)
                    .px_2()
                    .ml(rems(-0.5))
                    .r_button()
                    .cursor_pointer()
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .hover(|s| s.bg(rgb(pal().hover)).text_color(rgb(pal().text)))
                    .child(if active {
                        self.indicators
                            .spinner("activity-spinner", pal().accent, cx)
                    } else {
                        icon_sm(IconName::CircleCheck)
                            .text_color(rgb(pal().faint))
                            .into_any_element()
                    })
                    .child(div().min_w_0().truncate().child(summary))
                    .when(!active && duration > 0, |d| {
                        d.child(
                            div()
                                .coord()
                                .text_color(rgb(pal().faint))
                                .child(format!("· {}", fmt_ms(duration))),
                        )
                    })
                    .child(arrow)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(row_ix, &k, default_group);
                        this.notify(Dirty::THREAD, cx);
                    })),
            );
            if open && !children.is_empty() {
                let target = any_closed;
                let batch_id = format!(
                    "activity-all-{id}-{}-{}",
                    w.timeline.stable(*first),
                    range.start
                );
                let entries: Vec<(String, bool)> =
                    children.into_iter().map(|ck| (ck, target)).collect();
                let load_details = if target { details } else { Vec::new() };
                header = header.child(
                    ghost(
                        SharedString::from(batch_id),
                        if target {
                            "展开全部"
                        } else {
                            "收起全部"
                        },
                    )
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.set_folds(row_ix, entries.clone(), load_details.clone());
                        this.notify(Dirty::THREAD, cx);
                    })),
                );
            }
            line = line.child(header);
            if !open {
                return row_root.child(line).into_any_element();
            }
            let mut body = div()
                .ml(rems(0.5))
                .pl_3()
                .border_l_1()
                .border_color(hairline())
                .flex()
                .flex_col()
                .gap_1p5();
            for (i, range) in &row.parts {
                body = body.child(self.render_item(w, row_ix, *i, range.clone(), true, cx));
            }
            return row_root.child(line.child(body)).into_any_element();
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
            } => div()
                .flex()
                .flex_col()
                .items_end()
                .gap_1()
                .child(
                    div()
                        .min_w_0()
                        .max_w(px(640. + self.metrics.extra * 48.))
                        .px_4()
                        .py_2p5()
                        .rounded(if is_dark() {
                            panel_radius()
                        } else {
                            card_radius()
                        })
                        .bg(rgb(pal().bubble))
                        .line_height(relative(1.6))
                        .child(if text.is_empty() {
                            "图片消息".to_owned()
                        } else {
                            text.clone()
                        })
                        .when_some(*detail, |d, index| {
                            d.child(div().mt_2().child(self.render_detail(w, index, cx)))
                        }),
                )
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_0p5()
                        .text_meta()
                        .text_color(rgb(pal().faint))
                        .invisible()
                        .group_hover(ROW_GROUP, |s| s.visible())
                        .child(
                            div()
                                .mr_1()
                                .coord()
                                .child(crate::display::clock(*timestamp)),
                        )
                        .when(!text.is_empty(), |d| {
                            d.child(copy_button(w.timeline.stable(i), text.clone(), cx))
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
                                        SharedString::from(format!(
                                            "edit-{}",
                                            w.timeline.stable(i)
                                        )),
                                        IconName::Pencil,
                                        "编辑并分支",
                                    )
                                    .on_click(cx.listener(
                                        move |app, _, _, cx| {
                                            app.edit_message(entry_id.as_deref(), ts, cx)
                                        },
                                    )),
                                )
                            },
                        ),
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
                        Block::Text {
                            text, done: true, ..
                        } if text.trim().is_empty() => continue,
                        Block::Text { text, revision, .. } => {
                            w.timeline.markdown(i, j, text, *revision, cx)
                        }
                        Block::Thinking { text, done: true } if text.trim().is_empty() => continue,
                        Block::Thinking { text, done } => render_thinking(
                            &self.indicators,
                            w,
                            row_ix,
                            thinking_key(w, i, j),
                            self.config.thinking_mode,
                            w.timeline.thinking_ms(i, j),
                            text,
                            *done,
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
                if !body.is_empty() {
                    col = col.child(
                        div()
                            .flex()
                            .items_center()
                            .gap_0p5()
                            .text_meta()
                            .text_color(rgb(pal().faint))
                            .invisible()
                            .group_hover(ROW_GROUP, |s| s.visible())
                            .child(copy_button(
                                format!("{}-{}", w.timeline.stable(i), range.start),
                                body,
                                cx,
                            ))
                            .child(
                                div()
                                    .ml_1()
                                    .coord()
                                    .child(crate::display::clock(*timestamp)),
                            ),
                    );
                }
                if let Some(e) = error_message {
                    col = col.child(
                        callout(pal().danger, IconName::CircleAlert)
                            .mt_0()
                            .child(div().flex_1().min_w_0().child(format!("出错：{e}")))
                            .child(copy_error(
                                &format!("assistant-{}", w.timeline.stable(i)),
                                e,
                                cx,
                            )),
                    );
                } else if stop_reason.as_deref() == Some("aborted") {
                    col = col.child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .text_label()
                            .text_color(rgb(pal().faint))
                            .child(div().size(rems(0.5)).rounded(px(2.)).bg(rgb(pal().faint)))
                            .child("已中断"),
                    );
                } else if stop_reason.as_deref() == Some("length") {
                    col = col.child(
                        callout(pal().warn, IconName::TriangleAlert)
                            .mt_0()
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
                let (color, icon) = match tone {
                    Tone::Ok => (pal().ok, IconName::CircleCheck),
                    Tone::Warn => (pal().warn, IconName::TriangleAlert),
                    Tone::Error => (pal().danger, IconName::CircleAlert),
                };
                let key = format!("nt-{}-{}", w.id, w.timeline.stable(i));
                let open = w.is_item_open(&key, false);
                let mut row = div()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .child(icon_sm(icon).text_color(rgb(color)).flex_none())
                    .child(div().text_color(rgb(color)).child(text.clone()));
                if *tone == Tone::Error {
                    row = row.child(copy_error(&key, text, cx));
                }
                if detail.is_some() {
                    let k = key.clone();
                    row = row.child(
                        ghost(
                            SharedString::from(key.clone()),
                            if open { "收起摘要" } else { "查看摘要" },
                        )
                        .child(disclosure(open))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.toggle(row_ix, &k, false);
                            this.notify(Dirty::THREAD, cx);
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
                            .px_4()
                            .py_3()
                            .r_input()
                            .bg(rgb(pal().panel))
                            .text_label()
                            .text_color(rgb(pal().muted))
                            .child(clip(d, 8000)),
                    );
                }
                col.into_any_element()
            }
            Item::Checkpoint {
                reason,
                tokens_before,
                summary,
                retry,
            } => {
                let key = format!("cp-{}-{}", w.id, w.timeline.stable(i));
                let open = w.is_item_open(&key, false);
                let mut label = String::from("上下文检查点");
                if let Some(r) = reason {
                    label.push_str(&format!(" · {r}"));
                }
                if let Some(n) = tokens_before.filter(|n| *n > 0) {
                    label.push_str(&format!(" · 压缩前 {}", fmt_tokens_short(n)));
                }
                if *retry {
                    label.push_str(" · 接着重试刚才那一轮");
                }
                let rule = || div().flex_1().h(px(1.)).bg(rgb(pal().border));
                let k = key.clone();
                let mut chip = div()
                    .id(SharedString::from(key.clone()))
                    .flex_none()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .px_2p5()
                    .min_h(CONTROL_SM)
                    .r_button()
                    .border_1()
                    .border_color(rgb(pal().border))
                    .coord()
                    .text_color(rgb(pal().muted))
                    .child(icon_sm(IconName::Archive).text_color(rgb(pal().faint)))
                    .child(label);
                if summary.is_some() {
                    chip = chip
                        .cursor_pointer()
                        .hover(|d| d.bg(rgb(pal().hover)).text_color(rgb(pal().text)))
                        .child(disclosure(open))
                        .tooltip(|window, cx| {
                            Tooltip::new("较早的对话已换成摘要，点击查看").build(window, cx)
                        })
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.toggle(row_ix, &k, false);
                            this.notify(Dirty::THREAD, cx);
                        }));
                }
                let mut col = div().flex().flex_col().gap_2().child(
                    div()
                        .flex()
                        .items_center()
                        .gap_3()
                        .child(rule())
                        .child(chip)
                        .child(rule()),
                );
                if let (true, Some(text)) = (open, summary) {
                    let cp_key = format!("cp-{}", w.timeline.stable(i));
                    col = col.child(
                        div()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .px_4()
                            .py_3()
                            .r_input()
                            .bg(rgb(pal().panel))
                            .text_label()
                            .text_color(rgb(pal().muted))
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .justify_between()
                                    .child(
                                        div()
                                            .text_meta()
                                            .font_weight(FontWeight::MEDIUM)
                                            .text_color(rgb(pal().faint))
                                            .child("压缩摘要"),
                                    )
                                    .child(copy_text_button(&cp_key, "复制摘要", text, cx)),
                            )
                            .child(clip(text, 8000)),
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
                    t.push_str(&format!(" · {} tokens", fmt_count(*tokens)));
                }
                if let Some(rate) = usage.cache_rate() {
                    t.push_str(&format!(" · 缓存 {}%", (rate * 100.).round() as u32));
                }
                if let Some(wm) = wait_ms {
                    t.push_str(&format!("（其中等待你 {}）", fmt_ms(*wm)));
                }
                let mark = match *outcome {
                    Some("aborted") => {
                        t.push_str(" · 已中断");
                        pal().faint
                    }
                    Some("error") => {
                        t.push_str(" · 出错");
                        pal().danger
                    }
                    _ => pal().ok,
                };
                div()
                    .id(SharedString::from(format!("cost-{}", w.timeline.stable(i))))
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .coord()
                    .text_color(rgb(pal().faint))
                    .child(status_dot(mark))
                    .child(t)
                    .when(usage.sum() > 0, |d| {
                        let tip = format!(
                            "输入 {}   输出 {}\n缓存读取 {}   缓存写入 {}\n缓存命中率 = 缓存读取 ÷ 全部输入",
                            fmt_count(usage.input),
                            fmt_count(usage.output),
                            fmt_count(usage.cache_read),
                            fmt_count(usage.cache_write)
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
                col = col.child(terminal::output(
                    format!("detail-output-{index}"),
                    &entry.text,
                    false,
                ));
            }
            for image in &entry.images {
                col = col.child(
                    img(image.clone())
                        .max_w(relative(1.))
                        .max_h(px(360.))
                        .r_input()
                        .object_fit(ObjectFit::Contain),
                );
            }
            if entry.text.is_empty() && entry.images.is_empty() {
                col = col.child(
                    div()
                        .text_label()
                        .text_color(rgb(pal().faint))
                        .child("没有可显示的内容"),
                );
            }
        } else if w.loading_detail(index) {
            col = col.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .child(self.indicators.spinner("detail-spinner", pal().muted, cx))
                    .child("正在加载内容…"),
            );
        } else {
            col = col.child(div().flex().child(
                ghost(SharedString::from(format!("detail-{index}")), "加载内容").on_click(
                    cx.listener(move |this, _, _, cx| {
                        this.load_detail(index);
                        this.notify(Dirty::THREAD, cx);
                    }),
                ),
            ));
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
        let key = tool_key(w, &t.id);
        let default_open = tool_default_open(t.status);
        let open = w.is_item_open(&key, default_open);
        let k = key.clone();
        let detail_index = t.detail;
        let line_hint = (!open
            && t.status == ToolStatus::Success
            && matches!(t.name.as_str(), "bash" | "powershell"))
        .then(|| {
            if !t.result_text.is_empty() {
                output_line_hint(&t.result_text)
            } else {
                t.detail
                    .and_then(|idx| w.detail(idx))
                    .and_then(|e| output_line_hint(&e.text))
            }
        })
        .flatten();
        let status: AnyElement = match t.status {
            ToolStatus::Pending => div()
                .text_meta()
                .text_color(rgb(pal().faint))
                .child("准备中")
                .into_any_element(),
            ToolStatus::Waiting => div()
                .flex()
                .items_center()
                .gap_1()
                .text_meta()
                .text_color(rgb(pal().text))
                .child(status_ring())
                .child(if t.name == "ask_user" {
                    "等待回答"
                } else {
                    "等待审批"
                })
                .into_any_element(),
            ToolStatus::Running => self.indicators.spinner("tool-spinner", pal().accent, cx),
            ToolStatus::Success if t.background.is_some() => div()
                .flex()
                .items_center()
                .gap_1()
                .text_meta()
                .text_color(rgb(pal().muted))
                .child(icon_sm(IconName::Hourglass).text_color(rgb(pal().faint)))
                .child(format!(
                    "已转后台 {}",
                    t.background.as_deref().unwrap_or_default()
                ))
                .into_any_element(),
            ToolStatus::Success => icon_sm(IconName::Check)
                .text_color(rgb(pal().faint))
                .into_any_element(),
            ToolStatus::Error => div()
                .flex()
                .items_center()
                .gap_1()
                .text_meta()
                .text_color(rgb(pal().danger))
                .child(icon_sm(IconName::CircleX))
                .child("失败")
                .into_any_element(),
        };
        let border = match t.status {
            ToolStatus::Waiting => rgb(pal().waiting),
            ToolStatus::Error => tint(pal().danger, 0x80),
            _ if grouped && !open => hairline(),
            _ => rgb(pal().border),
        };
        let mut card = div()
            .flex()
            .flex_col()
            .r_input()
            .overflow_hidden()
            .when(
                open || matches!(t.status, ToolStatus::Waiting | ToolStatus::Error),
                |d| d.border_1().border_color(border).bg(rgb(pal().card)),
            )
            .child(
                div()
                    .id(SharedString::from(key.clone()))
                    .flex()
                    .items_center()
                    .gap_2()
                    .px(px(if grouped { 6. } else { 8. }))
                    .min_h(CONTROL_SM)
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(pal().hover)))
                    .child(
                        icon_sm(tool_icon(&t.name))
                            .text_color(rgb(pal().muted))
                            .flex_none(),
                    )
                    .child(
                        div()
                            .flex_none()
                            .text_label()
                            .text_color(rgb(pal().muted))
                            .child(terminal::action(t)),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .mono()
                            .text_label()
                            .text_color(rgb(pal().muted))
                            .child(tool_summary(t)),
                    )
                    .when_some(line_hint, |d, hint| {
                        d.child(
                            div()
                                .flex_none()
                                .coord()
                                .text_color(rgb(pal().faint))
                                .child(hint),
                        )
                    })
                    .when_some(t.duration_ms, |d, ms| {
                        d.child(
                            div()
                                .flex_none()
                                .coord()
                                .text_color(rgb(pal().faint))
                                .child(fmt_ms(ms)),
                        )
                    })
                    .child(div().flex_none().flex().items_center().child(status))
                    .child(fold_arrow(w, &key, open))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle_tool(row_ix, &k, default_open, detail_index);
                        this.notify(Dirty::THREAD, cx);
                    })),
            );
        if !open {
            return card.into_any_element();
        }
        let output = if t.result_text.is_empty() {
            &t.partial_text
        } else {
            &t.result_text
        };
        let failed = t.status == ToolStatus::Error;
        let (args_label, args_el, args_raw, args_long) =
            render_args_preview(&t.name, &t.args, &t.args_text, 4000, 120);
        let copy_args = (!args_raw.is_empty()).then(|| {
            copy_text_button(&format!("args-{}", t.id), "复制", &args_raw, cx).into_any_element()
        });
        card = card.child(tool_section(args_label, copy_args).child(args_el));
        if let Some(label) = terminal::outcome(t) {
            card = card.child(
                div()
                    .px_3()
                    .text_meta()
                    .text_color(rgb(pal().muted))
                    .child(label),
            );
        }
        let mut long_body = args_long;
        if let Some(index) = t.detail {
            if let Some(entry) = w.detail(index) {
                long_body |= is_long_block(&entry.text, 12, 600);
            }
            let copy = w.detail(index).filter(|e| !e.text.is_empty()).map(|entry| {
                if failed {
                    copy_error(&t.id, &entry.text, cx).into_any_element()
                } else {
                    copy_text_button(&format!("detail-{}", t.id), "复制", &entry.text, cx)
                        .into_any_element()
                }
            });
            card = card.child(
                tool_section(if failed { "错误" } else { "结果" }, copy)
                    .child(self.render_detail(w, index, cx)),
            );
        }
        if !output.is_empty() {
            long_body |= is_long_block(output, 12, 600);
            let copy = t.detail.is_none().then(|| {
                if failed {
                    copy_error(&t.id, output, cx).into_any_element()
                } else {
                    copy_text_button(&format!("out-{}", t.id), "复制", output, cx)
                        .into_any_element()
                }
            });
            card =
                card.child(
                    tool_section(if failed { "错误" } else { "输出" }, copy)
                        .child(terminal::output(format!("output-{}", t.id), output, failed)),
                );
        }
        if long_body {
            let k2 = key.clone();
            let collapse_id = format!("{key}-collapse");
            card = card.child(
                div()
                    .flex()
                    .justify_end()
                    .px_2()
                    .py_0p5()
                    .border_t_1()
                    .border_color(hairline())
                    .bg(rgb(pal().well))
                    .child(
                        ghost(SharedString::from(collapse_id), "收起")
                            .child(icon_sm(IconName::ChevronUp))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.toggle_tool(row_ix, &k2, default_open, detail_index);
                                this.notify(Dirty::THREAD, cx);
                            })),
                    ),
            );
        }
        card.into_any_element()
    }
}

fn fmt_tokens_short(n: u64) -> String {
    if n >= 1000 {
        format!("{:.1}k tokens", n as f64 / 1000.0)
    } else {
        format!("{n} tokens")
    }
}

fn tool_section(label: &'static str, action: Option<AnyElement>) -> Div {
    div()
        .flex()
        .flex_col()
        .gap_1()
        .px_3()
        .py_2()
        .border_t_1()
        .border_color(rgb(pal().border))
        .bg(rgb(pal().well))
        .child(
            div()
                .flex()
                .items_center()
                .min_h(CONTROL_SM)
                .child(
                    div()
                        .flex_1()
                        .text_meta()
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(rgb(pal().muted))
                        .child(label),
                )
                .children(action),
        )
}

fn code_text(text: String, color: u32) -> Div {
    div().mono().text_label().text_color(rgb(color)).child(text)
}

fn tool_icon(name: &str) -> IconName {
    match name {
        "bash" | "powershell" => IconName::Terminal,
        "read" => IconName::FileText,
        "edit" | "write" => IconName::FilePen,
        "grep" | "find" => IconName::Search,
        "ls" => IconName::FolderOpen,
        "ask_user" => IconName::MessageCircleQuestionMark,
        "process" => IconName::Hourglass,
        _ => IconName::Wrench,
    }
}

// Only user gestures animate. Remounting a virtual row must not replay a transition.
fn fold_arrow(w: &Workspace, key: &str, open: bool) -> AnyElement {
    let duration = std::time::Duration::from_millis(140);
    if let Some((last, at)) = &w.last_fold
        && last == key
        && at.elapsed() < duration
    {
        return icon_sm(IconName::ChevronRight)
            .text_color(rgb(pal().faint))
            .flex_none()
            .with_animation(
                SharedString::from(format!("fold-{key}-{open}")),
                Animation::new(duration),
                move |icon, t| {
                    let angle = if open { t } else { 1. - t };
                    icon.transform(Transformation::rotate(percentage(angle * 0.25)))
                },
            )
            .into_any_element();
    }
    disclosure(open)
        .flex_none()
        .text_color(rgb(pal().faint))
        .into_any_element()
}
fn thinking_key(w: &Workspace, item_ix: usize, block_ix: usize) -> String {
    format!("th-{}-{}-{block_ix}", w.id, w.timeline.stable(item_ix))
}

fn tool_key(w: &Workspace, tool_id: &str) -> String {
    format!("tool-{}-{tool_id}", w.id)
}

fn tool_default_open(status: ToolStatus) -> bool {
    matches!(status, ToolStatus::Waiting | ToolStatus::Error)
}

fn thinking_preview(text: &str) -> Option<String> {
    let mut lines = text.lines().map(str::trim).filter(|l| !l.is_empty());
    let line = lines.next()?;
    let more = lines.next().is_some();
    let mut chars = line.chars();
    let preview: String = chars.by_ref().take(64).collect();
    let truncated = chars.next().is_some();
    if truncated || more {
        Some(format!("{preview}…"))
    } else {
        Some(preview)
    }
}

fn output_line_hint(text: &str) -> Option<String> {
    let trimmed = text.trim();
    if trimmed.is_empty() {
        return None;
    }
    Some(format!("{} 行", trimmed.lines().count()))
}

fn is_long_block(text: &str, max_lines: usize, max_chars: usize) -> bool {
    text.chars().take(max_chars + 1).count() > max_chars
        || text.lines().take(max_lines + 1).count() > max_lines
}

fn render_thinking(
    indicators: &crate::motion::Indicators,
    w: &Workspace,
    row_ix: usize,
    key: String,
    mode: ThinkingMode,
    elapsed: Option<u64>,
    text: &str,
    done: bool,
    cx: &mut Context<DesktopApp>,
) -> AnyElement {
    let default_open = mode != ThinkingMode::Compact;
    let open = w.is_item_open(&key, default_open);
    let k = key.clone();
    let preview = (!open && done && mode != ThinkingMode::Compact)
        .then(|| thinking_preview(text))
        .flatten();
    let label = if done {
        div().flex_none().child("已思考").into_any_element()
    } else {
        indicators.pulse_label("thinking-pulse", "正在思考…", cx)
    };
    let long = open && is_long_block(text, 8, 360);
    div()
        .flex()
        .flex_col()
        .gap_1()
        .child(
            div().flex().min_w_0().child(
                div()
                    .id(SharedString::from(key.clone()))
                    .min_w_0()
                    .max_w_full()
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .cursor_pointer()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .min_h(CONTROL_SM)
                    .px_2()
                    .ml(rems(-0.5))
                    .r_button()
                    .hover(|s| s.bg(rgb(pal().hover)).text_color(rgb(pal().text)))
                    .child(
                        icon_sm(IconName::Brain)
                            .flex_none()
                            .text_color(rgb(if done { pal().faint } else { pal().accent })),
                    )
                    .child(label)
                    .when_some(elapsed, |d, ms| {
                        d.child(
                            div()
                                .flex_none()
                                .coord()
                                .text_color(rgb(pal().faint))
                                .child(if ms < 1000 {
                                    "不足 1 秒".to_string()
                                } else {
                                    format!("{} 秒", ms / 1000)
                                }),
                        )
                    })
                    .when_some(preview, |d, snippet| {
                        d.child(
                            div()
                                .min_w_0()
                                .truncate()
                                .text_color(rgb(pal().faint))
                                .child(snippet),
                        )
                    })
                    .child(fold_arrow(w, &key, open))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.toggle(row_ix, &k, default_open);
                        this.notify(Dirty::THREAD, cx);
                    })),
            ),
        )
        .when(open, |d| {
            let mut body = div()
                .ml(rems(0.25))
                .pl_3()
                .border_l_1()
                .border_color(rgb(pal().border_strong))
                .flex()
                .flex_col()
                .gap_1()
                .text_label()
                .text_color(rgb(pal().muted))
                .line_height(relative(1.55))
                .child(
                    div()
                        .id(SharedString::from(format!("thinking-body-{key}")))
                        .when(mode == ThinkingMode::Live, |d| {
                            d.max_h(rems(10.)).overflow_y_scroll()
                        })
                        .child(text.to_owned()),
                );
            let mut footer = div().flex().items_center().gap_2();
            if !text.trim().is_empty() {
                footer = footer.child(copy_text_button(
                    &format!("{key}-copy"),
                    "复制思考",
                    text,
                    cx,
                ));
            }
            if long {
                let k2 = key.clone();
                let collapse_id = format!("{key}-collapse");
                footer = footer.child(
                    ghost(SharedString::from(collapse_id), "收起思考")
                        .child(icon_sm(IconName::ChevronUp))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.toggle(row_ix, &k2, default_open);
                            this.notify(Dirty::THREAD, cx);
                        })),
                );
            }
            if !text.trim().is_empty() || long {
                body = body.child(footer);
            }
            d.child(body)
        })
        .into_any_element()
}

fn copy_text_button(
    key: &str,
    label: &'static str,
    text: &str,
    cx: &mut Context<DesktopApp>,
) -> impl IntoElement {
    let text = text.to_owned();
    ghost(SharedString::from(format!("copy-txt-{key}")), label)
        .flex_none()
        .on_click(cx.listener(move |app, _, _, cx| {
            cx.write_to_clipboard(ClipboardItem::new_string(text.clone()));
            app.flash("已复制", cx);
        }))
}

/// Renders structured previews for `bash`/`powershell`, `edit` (inline diff),
/// and `write` (file content) so both expanded tool cards and approval cards
/// stay scannable without dumping escaped JSON.
pub(super) fn render_args_preview(
    tool_name: &str,
    args: &serde_json::Value,
    fallback_text: &str,
    max_chars: usize,
    max_diff_lines: usize,
) -> (&'static str, AnyElement, String, bool) {
    if let Some(command) = args.get("command").and_then(|v| v.as_str()) {
        let shown = format!("$ {command}");
        let long = is_long_block(&shown, 12, 600);
        return (
            "命令",
            code_text(clip(&shown, max_chars), pal().muted).into_any_element(),
            command.to_string(),
            long,
        );
    }
    if tool_name == "edit" {
        let path = args.get("path").and_then(|v| v.as_str()).unwrap_or("");
        let mut hunks: Vec<(&str, &str)> = Vec::new();
        if let Some(edits) = args.get("edits").and_then(|v| v.as_array()) {
            for e in edits {
                let old = e.get("oldText").and_then(|v| v.as_str()).unwrap_or("");
                let new = e.get("newText").and_then(|v| v.as_str()).unwrap_or("");
                if !old.is_empty() || !new.is_empty() {
                    hunks.push((old, new));
                }
            }
        } else if args.get("oldText").is_some() || args.get("newText").is_some() {
            let old = args.get("oldText").and_then(|v| v.as_str()).unwrap_or("");
            let new = args.get("newText").and_then(|v| v.as_str()).unwrap_or("");
            hunks.push((old, new));
        }
        if !hunks.is_empty() {
            let (add_fg, add_bg, del_fg, del_bg) = if is_dark() {
                (
                    crate::theme::SYS_GREEN,
                    tint(crate::theme::SYS_GREEN, 0x22),
                    pal().danger,
                    tint(pal().danger, 0x26),
                )
            } else {
                (
                    0x166534,
                    tint(0x16a34a, 0x16),
                    pal().danger,
                    tint(pal().danger, 0x14),
                )
            };
            let mut col = div().flex().flex_col().gap_0p5().mono().text_label();
            if !path.is_empty() {
                col = col.child(
                    div()
                        .pb_1()
                        .text_meta()
                        .text_color(rgb(pal().muted))
                        .child(path.to_string()),
                );
            }
            let mut rendered = 0usize;
            let mut omitted = 0usize;
            let mut raw = String::new();
            if !path.is_empty() {
                raw.push_str(path);
                raw.push('\n');
            }
            for (h_ix, (old, new)) in hunks.iter().enumerate() {
                if h_ix > 0 {
                    raw.push_str("---\n");
                    if rendered < max_diff_lines {
                        col = col.child(div().my_0p5().h(px(1.)).bg(hairline()));
                    }
                }
                for line in old.lines() {
                    raw.push_str("- ");
                    raw.push_str(line);
                    raw.push('\n');
                    if rendered < max_diff_lines {
                        col = col.child(
                            div()
                                .px_1p5()
                                .rounded_sm()
                                .bg(del_bg)
                                .text_color(rgb(del_fg))
                                .child(format!("- {line}")),
                        );
                        rendered += 1;
                    } else {
                        omitted += 1;
                    }
                }
                for line in new.lines() {
                    raw.push_str("+ ");
                    raw.push_str(line);
                    raw.push('\n');
                    if rendered < max_diff_lines {
                        col = col.child(
                            div()
                                .px_1p5()
                                .rounded_sm()
                                .bg(add_bg)
                                .text_color(rgb(add_fg))
                                .child(format!("+ {line}")),
                        );
                        rendered += 1;
                    } else {
                        omitted += 1;
                    }
                }
            }
            if omitted > 0 {
                col = col.child(
                    div()
                        .pt_1()
                        .text_meta()
                        .text_color(rgb(pal().faint))
                        .child(format!("… 还有 {omitted} 行变更")),
                );
            }
            return (
                "更改",
                col.into_any_element(),
                raw,
                rendered > 12 || omitted > 0,
            );
        }
    }
    if tool_name == "write"
        && let Some(content) = args.get("content").and_then(|v| v.as_str())
    {
        let path = args.get("path").and_then(|v| v.as_str()).unwrap_or("");
        let mut col = div().flex().flex_col().gap_1().mono().text_label();
        if !path.is_empty() {
            col = col.child(
                div()
                    .text_meta()
                    .text_color(rgb(pal().muted))
                    .child(format!("{path} · {} 行", content.lines().count())),
            );
        }
        col = col.child(
            div()
                .text_color(rgb(pal().text))
                .child(clip(content, max_chars)),
        );
        let long = is_long_block(content, 12, 600);
        return ("写入", col.into_any_element(), content.to_string(), long);
    }
    let formatted;
    let fallback = if fallback_text.is_empty() && !args.is_null() {
        formatted = serde_json::to_string_pretty(args).unwrap_or_default();
        formatted.as_str()
    } else {
        fallback_text
    };
    let long = is_long_block(fallback, 12, 600);
    (
        "参数",
        code_text(clip(fallback, max_chars), pal().muted).into_any_element(),
        fallback.to_string(),
        long,
    )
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

/// Thousands separators for token counts: 12,345.
fn fmt_count(n: u64) -> String {
    let digits = n.to_string();
    let mut out = String::with_capacity(digits.len() + digits.len() / 3);
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    out
}

fn tool_summary(t: &ToolView) -> String {
    match t.name.as_str() {
        "ask_user" => {
            let q = t.args["question"].as_str().unwrap_or_default();
            return match t.result_text.strip_prefix("User answered: ") {
                Some(a) => format!("{q} → {a}"),
                None if t.result_text.starts_with("The user skipped") => format!("{q} → 已跳过"),
                None => q.to_string(),
            };
        }
        "process" => {
            let id = t.args["id"].as_str().unwrap_or_default();
            return match t.args["action"].as_str().unwrap_or_default() {
                "wait" => format!("等待后台命令 {id}"),
                "stop" => format!("停止后台命令 {id}"),
                "list" => "列出后台命令".into(),
                other => other.to_string(),
            };
        }
        _ => {}
    }
    for k in ["path", "command", "pattern"] {
        if let Some(v) = t.args.get(k).and_then(|v| v.as_str()) {
            let mut non_empty = v.lines().map(str::trim).filter(|l| !l.is_empty());
            let first = non_empty.next().unwrap_or("");
            let has_more = non_empty.next().is_some();
            let mut chars = first.chars();
            let head: String = chars.by_ref().take(80).collect();
            let truncated = chars.next().is_some();
            return if truncated || has_more {
                format!("{head}…")
            } else {
                head
            };
        }
    }
    String::new()
}

#[cfg(test)]
mod tests {
    use super::{fmt_count, is_long_block, output_line_hint, thinking_preview, tool_summary};
    use crate::state::{ToolStatus, ToolView};
    use serde_json::json;

    #[test]
    fn counts_group_thousands() {
        assert_eq!(fmt_count(0), "0");
        assert_eq!(fmt_count(999), "999");
        assert_eq!(fmt_count(1000), "1,000");
        assert_eq!(fmt_count(1234567), "1,234,567");
    }

    #[test]
    fn thinking_preview_keeps_first_line() {
        assert_eq!(thinking_preview("   \n\t"), None);
        assert_eq!(
            thinking_preview("single line").as_deref(),
            Some("single line")
        );
        assert_eq!(
            thinking_preview("\nfirst thought\nsecond thought\n").as_deref(),
            Some("first thought…")
        );
        assert_eq!(
            thinking_preview("first thought\nlatest step\n").as_deref(),
            Some("first thought…")
        );
    }

    #[test]
    fn tool_summary_marks_multiline_commands() {
        let t = ToolView {
            id: "t1".into(),
            name: "powershell".into(),
            args_text: String::new(),
            args: json!({ "command": "  \nGet-ChildItem\nWhere-Object { $_ }" }),
            status: ToolStatus::Success,
            approval: None,
            result_text: String::new(),
            detail: None,
            partial_text: String::new(),
            duration_ms: None,
            background: None,
        };
        assert_eq!(tool_summary(&t), "Get-ChildItem…");
    }

    #[test]
    fn output_line_hint_counts_lines() {
        assert_eq!(output_line_hint("   \n"), None);
        assert_eq!(output_line_hint("ok\n").as_deref(), Some("1 行"));
        assert_eq!(output_line_hint("a\nb\nc\n").as_deref(), Some("3 行"));
    }

    #[test]
    fn is_long_block_checks_lines_and_chars() {
        assert!(!is_long_block("a\nb\nc", 5, 20));
        assert!(is_long_block("a\nb\nc\nd\ne\nf", 5, 20));
        assert!(is_long_block("123456789012345678901", 5, 20));
    }
}
