use super::*;
impl DesktopApp {
    pub(crate) fn send(&mut self, id: u64, ty: &str, fields: Value, kind: Pending) {
        if self.exiting.is_some() {
            return;
        }
        let Some(w) = self.ws_mut(id) else { return };
        if w.preparing_close() {
            return;
        }
        if matches!(
            kind,
            Pending::SessionChange | Pending::Switch | Pending::Edit | Pending::SessionDeleted(_)
        ) && let Err(e) = w.composer.flush_before_close()
        {
            w.error = Some(format!("暂时不能切换会话：{e}"));
            return;
        }
        w.last_active = Instant::now();
        let Some(client) = w.client.clone() else {
            if w.spawning {
                w.queued_sends.push((ty.to_owned(), fields, kind));
                return;
            }
            if let Pending::Submission(text) = kind {
                w.composer.recover(text);
            }
            w.error = Some("gopi 没有在运行".into());
            return;
        };
        match client.send(ty, fields) {
            Ok(cmd_id) => {
                w.pending.insert(cmd_id, kind);
            }
            Err(e) => {
                if let Pending::Submission(text) = kind {
                    w.composer.recover(text);
                }
                w.error = Some(format!("{ty}：{e}"));
            }
        }
    }

    pub(super) fn handle(
        &mut self,
        id: u64,
        generation: u64,
        rec: Incoming,
        cx: &mut Context<Self>,
    ) {
        let Some(w) = self.ws_mut(id) else { return };
        if w.generation != generation || w.closing {
            return;
        }
        w.last_active = Instant::now();
        match rec {
            Incoming::Event(ev) => return self.handle_event(id, ev, cx),
            response @ Incoming::Response { .. } => return self.handle_response(id, response, cx),
            Incoming::Closed(stderr) => {
                w.restore_target();
                w.client = None;
                w.disconnect();
                w.view.disconnected(now_ms());
                w.timeline.event(&w.view, "agent_settled");
                w.stopping = false;
                if w.status != Status::Missing {
                    let msg = match stderr {
                        Some(detail) if !detail.is_empty() => format!("gopi 意外退出：{detail}"),
                        _ => "gopi 意外退出".into(),
                    };
                    w.status = Status::Failed(msg);
                }
                if let Some(window) = self.exiting
                    && !self.workspaces.iter().any(Workspace::preparing_close)
                {
                    cx.defer(move |cx| {
                        let _ = window.update(cx, |_, window, _| window.remove_window());
                    });
                }
            }
        }
        self.resume_open(id, cx);
    }

    fn handle_event(&mut self, id: u64, ev: Value, cx: &mut Context<Self>) {
        let auto_thinking = self.config.thinking_mode != crate::workspaces::ThinkingMode::Compact;
        let is_current = self.current == Some(id);
        let background = !self.window_active || !is_current || self.view != View::Chat;
        let Some(w) = self.ws_mut(id) else { return };

        let ty = ev["type"].as_str().unwrap_or("").to_string();
        let notify = ty == "agent_settled" && background && w.view.task_started_at.is_some();
        if ty == "session_loaded" {
            if let Some(file) = w.session_file.clone() {
                let list = &w.timeline.list;
                let pos = (!list.is_following_tail()).then(|| list.logical_scroll_top());
                w.saved_threads.retain(|(f, ..)| *f != file);
                w.saved_threads
                    .push_front((file, std::mem::take(&mut w.fold_state), pos));
                w.saved_threads.truncate(24);
            }
        }
        let now = now_ms();
        w.view.apply(&ev, now);
        w.timeline.track_thinking(&w.view, &ev, now);
        if notify
            && let Some(settled) = &w.view.last_settled
            && !settled.aborted
        {
            let failed = settled.error_message.is_some();
            cx.show_system_notification(SystemNotification {
                tag: format!("gopi-task-{id}").into(),
                title: if failed {
                    "goPi · 任务出错"
                } else {
                    "goPi · 任务完成"
                }
                .into(),
                body: w.entry.name.clone().into(),
                actions: vec![],
            });
        }
        if ty == "tool_approval_request" && background {
            let tool = ev["toolName"].as_str().unwrap_or("工具");
            cx.show_system_notification(SystemNotification {
                tag: format!("gopi-approval-{id}").into(),
                title: "goPi · 等待工具审批".into(),
                body: format!("{} · {tool}", w.entry.name).into(),
                actions: vec![],
            });
        }
        if ty == "user_question" && background {
            cx.show_system_notification(SystemNotification {
                tag: format!("gopi-question-{id}").into(),
                title: "goPi · 等待你回答".into(),
                body: format!(
                    "{} · {}",
                    w.entry.name,
                    ev["question"].as_str().unwrap_or_default()
                )
                .into(),
                actions: vec![],
            });
        }
        if !w
            .timeline
            .delta(&w.view, &ev, id, &w.fold_state, auto_thinking)
        {
            w.timeline.flush_deltas();
            w.timeline.event(&w.view, &ty);
        }
        if matches!(ty.as_str(), "session_loaded" | "agent_settled") {
            w.stopping = false;
        }
        match ty.as_str() {
            "prompt_returned" => w.composer.recover(Draft::edited(&ev)),
            "session_loaded" => {
                w.details.clear();
                w.fold_state.clear();
                w.navigation.dismiss_failure();
                let session = ev["sessionId"].as_str().unwrap_or_default().to_owned();
                let file = ev["sessionFile"]
                    .as_str()
                    .filter(|s| !s.is_empty())
                    .map(str::to_string);
                if let Err(e) = w.composer.switch(session, file.is_some()) {
                    w.error = Some(format!("读取草稿失败：{e}"));
                } else {
                    w.error = None;
                }
                w.sync_input = true;
                if w.session_approval.take().is_some() {
                    w.approval_mode.clear();
                }
                if let Some(ix) = w
                    .saved_threads
                    .iter()
                    .position(|(f, ..)| Some(f) == file.as_ref())
                    && let Some((_, folds, pos)) = w.saved_threads.remove(ix)
                {
                    w.fold_state = folds;
                    if let Some(pos) = pos.filter(|p| p.item_ix < w.timeline.rows.len()) {
                        w.timeline.list.pause_following_tail();
                        w.timeline.list.scroll_to(pos);
                    }
                }
                w.session_file = file;
                w.session_name = None;
                w.stats = None;

                let starting = w.status == Status::Starting;
                w.status = Status::Ready;
                let smoke_prompt =
                    starting && is_current && w.generation == 1 && !w.navigation.has_queued();
                let switching = w.navigation.loading();
                if !switching && !self.resume_open(id, cx) {
                    self.refresh_loaded(id);
                }
                if starting
                    && self.view == View::Settings
                    && (self.settings.data.is_none() || self.settings.backend.is_active())
                {
                    self.load_settings(cx);
                }
                if smoke_prompt && let Ok(text) = std::env::var("GOPI_DESKTOP_PROMPT") {
                    self.send(id, "prompt", json!({ "message": text }), Pending::Plain);
                }
                return;
            }
            "message_end" if ev["message"]["role"] == "user" && w.session_file.is_none() => {
                self.refresh(id, false);
            }
            "agent_settled" | "compaction_end" | "session_renamed" => self.refresh(id, false),
            _ => {}
        }
        self.resume_open(id, cx);
    }
    fn handle_response(&mut self, id: u64, response: Incoming, cx: &mut Context<Self>) {
        let Incoming::Response {
            id: cmd_id,
            command,
            success,
            data,
            error,
        } = response
        else {
            return;
        };
        let is_current = self.current == Some(id);
        let Some(w) = self.ws_mut(id) else { return };

        let kind = cmd_id
            .and_then(|c| w.pending.remove(&c))
            .unwrap_or(Pending::Plain);
        if let Pending::Switch = kind {
            let Some(path) = w.navigation.finish() else {
                return;
            };
            if success && !w.matches_path(&path) {
                if !w.navigation.has_queued() {
                    w.navigation.request(path);
                }
                w.status = Status::Failed(
                    "后端已确认切换，但没有收到对应的会话内容。请重启工作区重试。".into(),
                );
                return;
            }
            if !success && !w.navigation.has_queued() {
                w.navigation = Navigation::Failed(path);
                w.error = Some(format!("打开会话失败：{}", error.unwrap_or_default()));
            }
            if !self.resume_open(id, cx) {
                self.refresh_loaded(id);
            }
            return;
        }
        if let Pending::Close(action) = kind {
            if success {
                self.finish_close(id, action, cx);
                if action != CloseAction::Exit
                    && let Some(window) = self.exiting
                {
                    let stage = if action == CloseAction::Check {
                        CloseAction::Exit
                    } else {
                        CloseAction::Check
                    };
                    if self.advance_exit(stage, cx) {
                        cx.defer(move |cx| {
                            let _ = window.update(cx, |_, window, _| window.remove_window());
                        });
                    }
                }
            } else {
                self.close_failed(id, error.unwrap_or_default(), cx);
            }
            if action == CloseAction::Idle && self.exiting.is_none() {
                self.resume_open(id, cx);
            }
            return;
        }
        if let Pending::Settings(reply) = kind {
            self.on_settings_reply(reply, success, data, error);
            return;
        }
        if !success {
            if matches!(kind, Pending::Models | Pending::Commands) {
                w.catalog_loaded = false;
            }
            if !is_current
                && matches!(
                    kind,
                    Pending::Archived(_)
                        | Pending::Renamed
                        | Pending::Export(_)
                        | Pending::SessionDeleted(_)
                )
            {
                self.flash(&error.unwrap_or_else(|| "会话操作失败".into()), cx);
                return;
            }
            if let Pending::Submission(text) = kind {
                w.composer.recover(text);
            }
            w.error = Some(format!("{command}：{}", error.unwrap_or_default()));
            self.resume_open(id, cx);
            return;
        }
        self.apply_result(id, kind, data, cx);
        self.resume_open(id, cx);
    }
    fn apply_result(&mut self, id: u64, kind: Pending, data: Value, cx: &mut Context<Self>) {
        let Some(w) = self.ws_mut(id) else { return };
        match kind {
            Pending::Renamed => self.refresh(id, false),
            Pending::Archived(archived) => {
                self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
                self.flash(
                    if archived {
                        "已归档，可在侧栏「归档」中恢复"
                    } else {
                        "已恢复会话"
                    },
                    cx,
                );
            }
            Pending::Export(filename) => self.export_markdown(id, filename, data, cx),
            Pending::ListSessions => {
                w.sessions = data["sessions"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(|s| SessionInfo {
                        archived: s["archived"].as_bool().unwrap_or(false),
                        modified: s["modified"].as_i64().unwrap_or_default(),
                        id: s["id"].as_str().unwrap_or_default().into(),
                        path: s["path"].as_str().unwrap_or_default().into(),
                        title: s["name"]
                            .as_str()
                            .filter(|n| !n.is_empty())
                            .or(s["title"].as_str())
                            .unwrap_or("新会话")
                            .into(),
                    })
                    .collect();
            }
            Pending::State => self.apply_state(id, data),
            Pending::Models => {
                w.models = data["models"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(|m| ModelInfo {
                        provider: m["provider"].as_str().unwrap_or_default().into(),
                        provider_name: m["providerName"].as_str().unwrap_or_default().into(),
                        id: m["id"].as_str().unwrap_or_default().into(),
                        name: m["name"]
                            .as_str()
                            .filter(|n| !n.is_empty())
                            .or(m["id"].as_str())
                            .unwrap_or_default()
                            .into(),
                        reasoning: m["reasoning"].as_bool().unwrap_or(false),
                        has_key: m["hasApiKey"].as_bool().unwrap_or(false),
                    })
                    .collect();
            }
            Pending::SessionDeleted(session) => {
                let removed = w
                    .sessions
                    .iter()
                    .find(|s| s.id == session)
                    .map(|s| s.path.clone());
                if let Err(e) = w.composer.delete(&session) {
                    w.error = Some(e.to_string());
                }
                if let Some(path) = removed
                    && self.config.pinned_sessions.remove(&path)
                {
                    self.save_config();
                }
                self.refresh(id, false);
            }
            Pending::Edit => {
                let edited = Draft::edited(&data);
                if !w.composer.draft().empty() {
                    let prior = std::mem::take(w.composer.change());
                    w.composer.recover(prior);
                }
                *w.composer.change() = edited;
                w.sync_input = true;
                w.focus_input = true;
            }
            Pending::Commands => {
                w.composer.commands = data["commands"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(|v| {
                        Some((
                            v["name"].as_str()?.into(),
                            v["description"].as_str().unwrap_or_default().into(),
                        ))
                    })
                    .collect()
            }
            Pending::Approval => self.refresh_state(id, false),
            Pending::Submission(_) => {}
            Pending::Page => {
                let old = w.view.items.len();
                w.view.prepend(&data);
                w.timeline.prepend(&w.view, w.view.items.len() - old);
            }
            Pending::Detail(history, index) => {
                if w.view.history_id == history {
                    let text = crate::state::text_of(&data["content"]);
                    let encoded_images: Vec<(ImageFormat, String)> = data["content"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .filter_map(|c| {
                            let format = c["mimeType"]
                                .as_str()
                                .and_then(ImageFormat::from_mime_type)?;
                            let encoded = c["data"].as_str()?;
                            Some((format, encoded.to_owned()))
                        })
                        .collect();
                    if encoded_images.is_empty() {
                        w.store_detail(DetailEntry {
                            index,
                            text,
                            images: Vec::new(),
                        });
                        if let Some(row) = w.timeline.row_for_detail(&w.view, index) {
                            w.timeline.list.remeasure_items(row..row + 1);
                        }
                    } else {
                        let decoded = cx.background_executor().spawn(async move {
                            use base64::Engine as _;
                            encoded_images
                                .into_iter()
                                .filter_map(|(format, encoded)| {
                                    base64::engine::general_purpose::STANDARD
                                        .decode(encoded)
                                        .ok()
                                        .map(|bytes| Arc::new(Image::from_bytes(format, bytes)))
                                })
                                .collect::<Vec<_>>()
                        });
                        cx.spawn(async move |this, cx| {
                            let images = decoded.await;
                            let _ = this.update(cx, |app, cx| {
                                if let Some(w) = app.ws_mut(id)
                                    && w.view.history_id == history
                                {
                                    w.store_detail(DetailEntry {
                                        index,
                                        text,
                                        images,
                                    });
                                    if let Some(row) = w.timeline.row_for_detail(&w.view, index) {
                                        w.timeline.list.remeasure_items(row..row + 1);
                                    }
                                    app.notify(Dirty::THREAD, cx);
                                }
                            });
                        })
                        .detach();
                    }
                }
            }
            Pending::Plain
            | Pending::Switch
            | Pending::SessionChange
            | Pending::Settings(_)
            | Pending::Close(_) => {}
        }
    }
    fn export_markdown(&mut self, id: u64, filename: String, data: Value, cx: &mut Context<Self>) {
        let Some(w) = self.ws_mut(id) else { return };
        let Some(markdown) = data["markdown"].as_str() else {
            w.error = Some("导出内容为空".into());
            return;
        };
        let rx = cx.prompt_for_new_path(&w.entry.path, Some(&filename));
        let text = markdown.to_owned();
        cx.spawn(async move |this, cx| {
            let result = match rx.await {
                Ok(Ok(Some(mut path))) => {
                    if path.extension().is_none() {
                        path.set_extension("md");
                    }
                    cx.background_executor()
                        .spawn(async move {
                            use std::io::Write;
                            let mut file = std::fs::File::create_new(&path)?;
                            file.write_all(text.as_bytes())
                        })
                        .await
                        .map_err(|e| e.to_string())
                }
                Ok(Err(e)) => Err(e.to_string()),
                _ => return,
            };
            let _ = this.update(cx, |app, cx| {
                match result {
                    Ok(()) => app.flash("已导出 Markdown", cx),
                    Err(e) => {
                        if let Some(w) = app.ws_mut(id) {
                            w.error = Some(format!("导出失败，请选择新文件名。{e}"));
                        }
                    }
                }
                app.notify(Dirty::CHROME, cx);
            });
        })
        .detach();
    }
    fn apply_state(&mut self, id: u64, data: Value) {
        let is_current = self.current == Some(id);
        let Some(w) = self.ws_mut(id) else { return };
        let state_id = data["sessionId"].as_str().unwrap_or_default();
        if state_id != w.composer.session {
            return;
        }
        w.stats = Stats::from_state(&data);
        if data["sessionFile"].as_str().is_some_and(|s| !s.is_empty())
            && let Err(e) = w.composer.promote(state_id)
        {
            w.error = Some(format!("迁移草稿失败：{e}"));
        }
        w.session_file = data["sessionFile"]
            .as_str()
            .filter(|s| !s.is_empty())
            .map(str::to_string);
        w.session_name = data["sessionName"]
            .as_str()
            .filter(|s| !s.trim().is_empty())
            .map(str::to_string);
        w.thinking = data["thinkingLevel"].as_str().unwrap_or_default().into();
        w.session_approval = data["sessionApproval"].as_str().map(str::to_owned);
        w.approval_mode = w
            .session_approval
            .as_deref()
            .or_else(|| data["approvalMode"].as_str())
            .unwrap_or_default()
            .into();
        let m = &data["model"];
        w.model_label = m["label"]
            .as_str()
            .or(m["model"].as_str())
            .map(str::to_string);
        w.model_key = m["provider"]
            .as_str()
            .zip(m["model"].as_str())
            .map(|(p, m)| (p.to_string(), m.to_string()));
        if is_current {
            self.save_config();
        }
    }
    pub(crate) fn refresh_preferences(&mut self, models: bool) {
        let ids: Vec<u64> = self
            .workspaces
            .iter()
            .filter(|w| w.status == Status::Ready && w.has_process())
            .map(|w| w.id)
            .collect();
        for id in ids {
            self.refresh_state(id, models);
        }
    }

    pub(super) fn refresh(&mut self, id: u64, models: bool) {
        // Request state/models before list_sessions so header and composer controls update before directory scanning.
        self.refresh_state(id, models);
        self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
    }

    pub(super) fn refresh_state(&mut self, id: u64, models: bool) {
        self.send(id, "get_state", Value::Null, Pending::State);
        if models {
            self.send(id, "get_available_models", Value::Null, Pending::Models);
        }
    }

    pub(super) fn refresh_loaded(&mut self, id: u64) {
        let Some(w) = self.ws_mut(id) else { return };
        let load_catalog = !w.catalog_loaded;
        w.catalog_loaded = true;
        if load_catalog {
            self.refresh_state(id, true);
            self.send(id, "get_commands", Value::Null, Pending::Commands);
            self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
        } else if w.session_file.is_some() && w.sessions.iter().any(|s| w.is_open(s)) {
            self.refresh_state(id, false);
        } else {
            self.refresh(id, false);
        }
    }
}
