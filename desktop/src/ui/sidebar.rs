use super::*;

impl DesktopApp {
    pub(crate) fn focus_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.config.sidebar_collapsed = false;
        cx.on_next_frame(window, |app, window, cx| {
            app.search.update(cx, |s, cx| {
                s.focus(window, cx);
                s.select_all(window, cx);
            });
        });
        self.save_config();
        self.notify(Dirty::ALL, cx);
    }

    pub(super) fn render_sidebar(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let current = self.current;
        let collapsed = self.config.sidebar_collapsed;
        let can_create = self
            .current_ws()
            .is_some_and(|w| w.status != Status::Missing);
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
            app.notify(Dirty::ALL, cx);
        }));
        if collapsed {
            return div()
                .w(px(self.metrics.rail))
                .flex_none()
                .bg(sidebar_bg())
                .h_full()
                .border_r_1()
                .border_color(hairline())
                .py_3()
                .flex()
                .flex_col()
                .items_center()
                .gap_2()
                .child(toggle)
                .when_some(current.filter(|_| can_create), |d, id| {
                    d.child(
                        nav_button("rail-new", IconName::SquarePen, "新建会话  Ctrl+N").on_click(
                            cx.listener(move |app, _, _, cx| {
                                app.new_session(id, cx);
                                app.notify(Dirty::ALL, cx);
                            }),
                        ),
                    )
                })
                .child(
                    nav_button("rail-search", IconName::Search, "搜索会话  Ctrl+K")
                        .on_click(cx.listener(|app, _, window, cx| app.focus_search(window, cx))),
                )
                .child(div().flex_1())
                .child(
                    nav_button("rail-settings", IconName::Settings, "设置").on_click(cx.listener(
                        |app, _, _, cx| {
                            app.open_settings(cx);
                            app.notify(Dirty::ALL, cx);
                        },
                    )),
                )
                .into_any_element();
        }
        let query = self.search.read(cx).value().trim().to_lowercase();
        let now = crate::display::now_local();
        let mut list = div()
            .id("ws-list")
            .flex()
            .flex_col()
            .flex_1()
            .overflow_y_scroll()
            .when(is_dark(), |d| d.px_3())
            .when(!is_dark(), |d| d.px_2())
            .pb_2()
            .gap_1();
        for w in &self.workspaces {
            list = list.child(self.render_workspace(w, current == Some(w.id), &query, now, cx));
        }
        if let Some(e) = &self.config_error {
            list = list.child(
                div()
                    .px_2()
                    .py_2()
                    .text_label()
                    .text_color(rgb(pal().danger))
                    .child(format!(
                        "{e}（修好或删掉这个文件后重启；在此之前不会写入它）"
                    )),
            );
        }
        if self.workspaces.is_empty() {
            list = list.child(
                div()
                    .mx_1()
                    .mt_2()
                    .px_3()
                    .py_4()
                    .r_card()
                    .border_1()
                    .border_dashed()
                    .border_color(rgb(pal().border_strong))
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_2()
                    .text_label()
                    .text_color(rgb(pal().muted))
                    .child(icon_md(IconName::FolderPlus).text_color(rgb(pal().faint)))
                    .child("还没有工作区")
                    .child(
                        ghost("sidebar-add-folder", "添加文件夹")
                            .text_color(rgb(pal().accent))
                            .on_click(cx.listener(|app, _, _, cx| app.add_folder(cx))),
                    ),
            );
        }
        let new_session = current
            .filter(|_| can_create && !self.show_archived)
            .map(|id| {
                div()
                    .id("sidebar-new")
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_2()
                    .min_h(ROW)
                    .r_button()
                    .cursor_pointer()
                    .text_color(rgb(pal().text))
                    .hover(|s| s.bg(sidebar_hover_bg()))
                    .child(icon_md(IconName::SquarePen).text_color(rgb(pal().muted)))
                    .child(div().flex_1().child("新建会话"))
                    .child(kbd("Ctrl N"))
                    .on_click(cx.listener(move |app, _, _, cx| {
                        app.new_session(id, cx);
                        app.notify(Dirty::ALL, cx);
                    }))
            });
        div()
            .w(px(self.sidebar_width()))
            .flex_shrink_0()
            .h_full()
            .flex()
            .flex_col()
            .bg(sidebar_bg())
            .border_r_1()
            .border_color(hairline())
            .child(
                div()
                    .pl_3()
                    .pr_2()
                    .pt_2()
                    .pb_1()
                    .flex()
                    .items_center()
                    .gap_1()
                    .text_meta()
                    .text_color(rgb(pal().muted))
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
                            app.notify(Dirty::SIDEBAR, cx);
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
                    .when(is_dark(), |d| d.px_3())
                    .when(!is_dark(), |d| d.px_2())
                    .pb_2()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .children(new_session)
                    .child(
                        Input::new(&self.search)
                            .small()
                            .h(CONTROL)
                            .cleanable(true)
                            .prefix(icon_sm(IconName::Search).text_color(rgb(pal().faint))),
                    ),
            )
            .child(list)
            .child(
                div()
                    .when(is_dark(), |d| d.px_3())
                    .when(!is_dark(), |d| d.px_2())
                    .py_2()
                    .border_t_1()
                    .border_color(hairline())
                    .child(
                        div()
                            .id("open-settings")
                            .flex()
                            .items_center()
                            .gap_2()
                            .px_2()
                            .min_h(ROW)
                            .r_button()
                            .cursor_pointer()
                            .text_color(rgb(pal().muted))
                            .hover(|s| s.bg(sidebar_hover_bg()).text_color(rgb(pal().text)))
                            .child(icon_md(IconName::Settings))
                            .child("设置")
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.open_settings(cx);
                                this.notify(Dirty::ALL, cx);
                            })),
                    ),
            )
            .into_any_element()
    }

    fn render_workspace(
        &self,
        w: &Workspace,
        is_current: bool,
        query: &str,
        now: time::OffsetDateTime,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let id = w.id;
        let missing = w.status == Status::Missing;
        let status = match &w.status {
            Status::Starting => Some((pal().faint, "正在启动", false)),
            Status::Missing => Some((pal().danger, "文件夹不存在", false)),
            Status::Failed(_) => Some((pal().danger, "进程已退出", false)),
            Status::Ready
                if w.view.approval_pending()
                    && (!w.expanded || !w.sessions.iter().any(|s| w.is_open(s))) =>
            {
                Some((pal().waiting, "等待审批", true))
            }
            Status::Ready
                if w.view.question.is_some()
                    && (!w.expanded || !w.sessions.iter().any(|s| w.is_open(s))) =>
            {
                Some((pal().waiting, "等待回答", true))
            }
            Status::Ready
                if w.view.running && (!w.expanded || !w.sessions.iter().any(|s| w.is_open(s))) =>
            {
                Some((pal().accent, "运行中", false))
            }
            _ => None,
        };
        let path = w.entry.path.display().to_string();
        let tip = match status {
            Some((_, label, _)) => format!("{label}\n{path}"),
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
            .gap_0p5()
            .min_h(ROW)
            .px_1()
            .r_button()
            .hover(|s| s.bg(sidebar_hover_bg()))
            .child(
                icon_button(
                    "disclosure",
                    if w.expanded {
                        IconName::FolderOpen
                    } else {
                        IconName::Folder
                    },
                    if w.expanded {
                        "折叠会话"
                    } else {
                        "展开会话"
                    },
                )
                .when(is_current, |b| b.text_color(rgb(pal().accent)))
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.toggle_expanded(id, cx);
                    this.notify(Dirty::SIDEBAR, cx);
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
                    .text_color(rgb(if is_current { pal().text } else { pal().muted }))
                    .font_weight(FontWeight::MEDIUM)
                    .child(div().truncate().child(w.entry.name.clone()))
                    .when_some(status, |d, (color, _, ring)| {
                        if ring {
                            d.child(status_ring())
                        } else if color == pal().accent {
                            d.child(self.indicators.pulse_dot(
                                SharedString::from(format!("ws-pulse-{id}")),
                                color,
                                cx,
                            ))
                        } else {
                            d.child(status_dot(color))
                        }
                    })
                    .tooltip(move |window, cx| Tooltip::new(tip.clone()).build(window, cx))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.select(id, cx);
                        this.notify(Dirty::ALL, cx);
                    })),
            )
            .child(
                div()
                    .flex_none()
                    .flex()
                    .items_center()
                    .when(!is_current, |d| {
                        d.invisible().group_hover(group_name, |s| s.visible())
                    })
                    .when(!missing && !self.show_archived, |d| {
                        d.child(
                            icon_button("new-session", IconName::Plus, "在此工作区新建会话")
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.new_session(id, cx);
                                    this.notify(Dirty::ALL, cx);
                                })),
                        )
                    })
                    .child(actions),
            );
        let mut group = div().flex().flex_col().gap_0p5().child(header);
        if (w.expanded || !query.is_empty()) && !missing {
            let mut sessions = div().flex().flex_col().pl_3().gap_0p5();
            let visible = visible_sessions(
                &w.sessions,
                query,
                &self.config.pinned_sessions,
                self.show_archived,
            );
            let empty = |text: &'static str| {
                div()
                    .px_2()
                    .py_1()
                    .text_label()
                    .text_color(rgb(pal().faint))
                    .child(text)
            };
            if visible.is_empty() && (w.status == Status::Starting || w.listing()) {
                sessions = sessions.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .px_2()
                        .py_1()
                        .text_label()
                        .text_color(rgb(pal().muted))
                        .child(self.indicators.spinner(
                            SharedString::from(format!("sessions-loading-{id}")),
                            pal().faint,
                            cx,
                        ))
                        .child("正在加载会话…"),
                );
            } else if visible.is_empty()
                && !query.is_empty()
                && w.status == Status::Stopped
                && w.sessions.is_empty()
            {
                sessions = sessions.child(
                    div()
                        .id(SharedString::from(format!("load-ws-{id}")))
                        .px_2()
                        .py_1()
                        .r_button()
                        .cursor_pointer()
                        .text_label()
                        .text_color(rgb(pal().muted))
                        .hover(|s| s.bg(sidebar_hover_bg()).text_color(rgb(pal().text)))
                        .child("未启动 · 点击加载会话")
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.start(id, cx);
                            this.notify(Dirty::SIDEBAR, cx);
                        })),
                );
            } else if visible.is_empty() && !query.is_empty() {
                sessions = sessions.child(empty("无匹配会话"));
            } else if visible.is_empty() && self.show_archived {
                sessions = sessions.child(empty("暂无归档会话"));
            } else if visible.is_empty() && w.status == Status::Ready {
                sessions = sessions.child(empty("还没有会话"));
            }
            for s in visible {
                let active = w.is_open(s);
                sessions = sessions.child(self.session_row(w, s, active, now, cx));
            }
            group = group.child(sessions);
        }
        group
    }

    fn session_row(
        &self,
        workspace: &Workspace,
        session: &SessionInfo,
        active: bool,
        now: time::OffsetDateTime,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let ws = workspace.id;
        let key = SharedString::from(format!("s-{ws}-{}", session.id));
        if let Some((_, _, input)) = self
            .rename
            .as_ref()
            .filter(|(id, sid, _)| *id == ws && *sid == session.id)
        {
            return div()
                .id(key)
                .flex()
                .flex_col()
                .gap_1()
                .py_0p5()
                .child(Input::new(input).small().h(CONTROL))
                .child(
                    div()
                        .px_1()
                        .text_meta()
                        .text_color(rgb(pal().faint))
                        .child("Enter 保存 · Esc 取消"),
                )
                .into_any_element();
        }
        let running = active && workspace.phase().is_some();
        let opening = workspace.opening_path() == Some(session.path.as_str());
        let show_opening = opening && workspace.show_open_hint();
        let selected =
            self.current == Some(ws) && (opening || active && workspace.opening_path().is_none());
        let pinned = self.config.pinned_sessions.contains(&session.path);
        let title = session.title.clone();
        let finished = workspace
            .view
            .last_settled
            .as_ref()
            .filter(|_| active && !selected && !running)
            .map(|s| {
                if s.aborted {
                    ("已停止", pal().muted)
                } else if s.error_message.is_some() {
                    ("出错", pal().danger)
                } else {
                    ("已完成", pal().ok)
                }
            });
        let open_path = session.path.clone();
        let target = Removal::Session(ws, session.id.clone());
        let action_path = session.path.clone();
        let action_title = session.title.clone();
        let sid = session.id.clone();
        let archived = session.archived;
        let owner = cx.weak_entity();
        let actions = icon_button("session-actions", IconName::Ellipsis, "会话操作")
            .dropdown_menu_with_anchor(Anchor::TopRight, move |menu, _, _| {
                let pin = owner.clone();
                let p = action_path.clone();
                let menu = menu.item(
                    PopupMenuItem::new(if pinned { "取消置顶" } else { "置顶" }).on_click(
                        move |_, _, cx| {
                            let _ = pin.update(cx, |app, cx| {
                                if !app.config.pinned_sessions.remove(&p) {
                                    app.config.pinned_sessions.insert(p.clone());
                                }
                                app.save_config();
                                app.notify(Dirty::SIDEBAR, cx);
                            });
                        },
                    ),
                );
                if running {
                    return menu;
                }
                let menu = {
                    let archive = owner.clone();
                    let target_id = sid.clone();
                    let rename = owner.clone();
                    let export = owner.clone();
                    let p = sid.clone();
                    let q = sid.clone();
                    let title = action_title.clone();
                    menu.item(PopupMenuItem::new("重命名").on_click(move |_, window, cx| {
                        let _ = rename.update(cx, |app, cx| {
                            let input = cx
                                .new(|cx| InputState::new(window, cx).default_value(title.clone()));
                            app.rename = Some((ws, p.clone(), input));
                            cx.on_next_frame(window, |app, window, cx| {
                                if let Some((_, _, input)) = &app.rename {
                                    input.update(cx, |s, cx| {
                                        s.focus(window, cx);
                                        s.select_all(window, cx);
                                    });
                                }
                            });
                            app.notify(Dirty::SIDEBAR, cx);
                        });
                    }))
                    .item(
                        PopupMenuItem::new("导出 Markdown").on_click(move |_, _, cx| {
                            let _ =
                                export.update(cx, |app, cx| app.session_action(ws, &q, None, cx));
                        }),
                    )
                    .item(
                        PopupMenuItem::new(if archived {
                            "恢复会话"
                        } else {
                            "归档会话"
                        })
                        .on_click(move |_, _, cx| {
                            let _ = archive
                                .update(cx, |app, cx| app.archive(ws, &target_id, !archived, cx));
                        }),
                    )
                };
                let remove = owner.clone();
                let target = target.clone();
                menu.separator()
                    .item(
                        PopupMenuItem::new("删除会话")
                            .danger()
                            .on_click(move |_, window, cx| {
                                let _ = remove.update(cx, |app, cx| {
                                    app.confirm_removal(target.clone(), window, cx)
                                });
                            }),
                    )
            });
        let trailing: Option<AnyElement> = if show_opening {
            Some(self.indicators.spinner("row-opening", pal().faint, cx))
        } else if !running && session.modified > 0 {
            Some(
                div()
                    .flex_none()
                    .text_color(rgb(pal().faint))
                    .coord()
                    .child(crate::display::modified_at(session.modified, now))
                    .into_any_element(),
            )
        } else {
            None
        };
        let has_trailing = trailing.is_some();
        div()
            .id(key.clone())
            .group(key.clone())
            .relative()
            .flex()
            .items_center()
            .min_h(CONTROL)
            .r_button()
            .text_label()
            .text_color(rgb(if selected { pal().text } else { pal().muted }))
            .when(selected, |d| {
                d.bg(selected_bg()).font_weight(FontWeight::MEDIUM)
            })
            .when(!selected, |d| {
                d.hover(|s| s.bg(sidebar_hover_bg()).text_color(rgb(pal().text)))
            })
            .child(
                div()
                    .id("open")
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .items_center()
                    .gap_2()
                    .pl_3()
                    .py_1()
                    // Without a trailing timestamp nothing reserves room for the
                    // overlaid actions button, so the title would run under it.
                    .map(|d| if has_trailing { d.pr_1p5() } else { d.pr_8() })
                    .cursor_pointer()
                    .when(running, |d| {
                        let dot = if workspace.view.approval_pending() {
                            status_ring().into_any_element()
                        } else {
                            self.indicators.pulse_dot(
                                SharedString::from(format!("row-pulse-{ws}")),
                                pal().accent,
                                cx,
                            )
                        };
                        d.child(dot).child(
                            div()
                                .flex_none()
                                .text_color(rgb(if workspace.view.approval_pending() {
                                    pal().text
                                } else {
                                    pal().muted
                                }))
                                .whitespace_nowrap()
                                .child(workspace.phase().unwrap_or_default()),
                        )
                    })
                    .when(pinned, |d| {
                        d.child(
                            icon_sm(IconName::Pin)
                                .text_color(rgb(pal().faint))
                                .flex_none(),
                        )
                    })
                    .tooltip({
                        let full = title.clone();
                        move |window, cx| Tooltip::new(full.clone()).build(window, cx)
                    })
                    .child(div().flex_1().min_w_0().truncate().child(title))
                    .when_some(finished, |d, (label, color)| {
                        d.child(
                            div()
                                .flex_none()
                                .flex()
                                .items_center()
                                .gap_1()
                                .text_meta()
                                .text_color(rgb(color))
                                .whitespace_nowrap()
                                .child(status_dot(color))
                                .child(label),
                        )
                    })
                    .when_some(trailing, |d, el| {
                        d.child(
                            div()
                                .flex_none()
                                .when(!selected, |d| d.group_hover(key.clone(), |s| s.invisible()))
                                .when(selected, |d| d.invisible())
                                .child(el),
                        )
                    })
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.open_session(ws, open_path.clone(), cx);
                        this.notify(Dirty::ALL, cx);
                    })),
            )
            .child(
                div()
                    .absolute()
                    .top_0()
                    .bottom_0()
                    .right_0()
                    .pr_1()
                    .pl_1()
                    .r_button()
                    .bg(if selected {
                        selected_bg()
                    } else {
                        sidebar_hover_bg()
                    })
                    .flex()
                    .items_center()
                    .when(!selected, |d| {
                        d.invisible().group_hover(key, |s| s.visible())
                    })
                    .child(actions),
            )
            .into_any_element()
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
                format!("「{name}」的历史记录将永久删除，无法恢复。")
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
                        app.notify(Dirty::ALL, cx);
                    });
                    true
                })
        });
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
