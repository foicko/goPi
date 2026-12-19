use super::*;
fn is_stream_delta(rec: &Incoming) -> bool {
    matches!(
        rec,
        Incoming::Event(ev)
            if matches!(
                ev["type"].as_str(),
                Some("message_update" | "tool_execution_update")
            )
    )
}

impl DesktopApp {
    pub(crate) fn start(&mut self, id: u64, cx: &mut Context<Self>) {
        if self.exiting.is_some() {
            return;
        }
        let args: Vec<String> = self.gopi_args.clone();
        let Some(w) = self.ws_mut(id) else { return };
        if w.client.is_some() || w.spawning {
            return;
        }
        if !w.entry.path.is_dir() {
            w.status = Status::Missing;
            return;
        }
        w.spawning = true;
        w.status = Status::Starting;
        w.catalog_loaded = false;
        w.closing = false;
        w.generation += 1;
        w.disconnect();
        w.last_active = Instant::now();
        let generation = w.generation;
        let bin = gopi_bin();
        let cwd = w.entry.path.clone();
        let spawned = cx.background_executor().spawn(async move {
            let arg_refs: Vec<&str> = args.iter().map(String::as_str).collect();
            RpcClient::spawn(&bin, &cwd, &arg_refs)
        });
        cx.spawn(async move |this, cx| {
            let result = spawned.await;
            let mut rx = match result {
                Ok((client, rx)) => {
                    let attached = this.update(cx, |app, cx| {
                        let exiting = app.exiting.is_some();
                        let Some(w) = app.ws_mut(id) else {
                            client.close();
                            return false;
                        };
                        if w.generation != generation || w.closing || exiting {
                            client.close();
                            return false;
                        }
                        w.spawning = false;
                        w.client = Some(Arc::new(client));
                        let queued = std::mem::take(&mut w.queued_sends);
                        for (ty, fields, kind) in queued {
                            app.send(id, &ty, fields, kind);
                        }
                        app.notify(Dirty::ALL, cx);
                        true
                    });
                    if !matches!(attached, Ok(true)) {
                        return;
                    }
                    rx
                }
                Err(e) => {
                    let _ = this.update(cx, |app, cx| {
                        if let Some(w) = app.ws_mut(id)
                            && w.generation == generation
                            && !w.closing
                        {
                            w.spawning = false;
                            w.disconnect();
                            w.status = Status::Failed(format!(
                                "启动 gopi 失败：{e}（请检查配套后端或 GOPI_BIN）"
                            ));
                            app.notify(Dirty::ALL, cx);
                        }
                    });
                    return;
                }
            };

            // Pace high-frequency streaming deltas up to ~240 fps for high-refresh
            // displays (GPUI's vsync naturally caps lower-refresh screens) while
            // keeping the first token and control events immediate.
            const FRAME_BUDGET: Duration = Duration::from_millis(4);
            let mut last_notify = Instant::now() - FRAME_BUDGET;
            while let Some(first) = rx.next().await {
                let first_is_delta = is_stream_delta(&first);
                if first_is_delta {
                    let elapsed = last_notify.elapsed();
                    if elapsed < FRAME_BUDGET {
                        cx.background_executor().timer(FRAME_BUDGET - elapsed).await;
                    }
                }
                let mut batch = vec![first];
                let mut all_deltas = first_is_delta;
                while batch.len() < 256 {
                    let Ok(rec) = rx.try_recv() else { break };
                    all_deltas &= is_stream_delta(&rec);
                    batch.push(rec);
                }
                let alive = this.update(cx, |app, cx| {
                    let phase_before = app.ws(id).and_then(Workspace::phase);
                    for rec in batch {
                        app.handle(id, generation, rec, cx);
                    }
                    let phase_changed = app.ws(id).and_then(Workspace::phase) != phase_before;
                    if app.current == Some(id) && all_deltas && !phase_changed {
                        app.notify(Dirty::THREAD, cx);
                        true
                    } else if app.current == Some(id) || !all_deltas || phase_changed {
                        app.notify(Dirty::ALL, cx);
                        true
                    } else {
                        false
                    }
                });
                match alive {
                    Ok(true) => last_notify = Instant::now(),
                    Ok(false) => {}
                    Err(_) => break,
                }
            }
        })
        .detach();
    }

    pub(super) fn close_failed(&mut self, id: u64, error: String, cx: &mut Context<Self>) {
        if self.exiting.take().is_some() {
            self.current = Some(id);
            self.view = View::Chat;
        }
        if let Some(w) = self.ws_mut(id) {
            w.error = Some(format!("已暂停关闭：{error}"));
        }
        self.notify(Dirty::ALL, cx);
    }

    fn flush_drafts(&mut self, cx: &mut Context<Self>) -> bool {
        for w in &mut self.workspaces {
            if let Err(e) = w.composer.flush_before_close() {
                let id = w.id;
                self.close_failed(id, e.to_string(), cx);
                return false;
            }
        }
        true
    }

    pub(crate) fn request_exit(&mut self, window: AnyWindowHandle, cx: &mut Context<Self>) -> bool {
        if self.exiting.is_some() {
            return false;
        }
        self.persist_config(true);
        self.exiting = Some(window);
        self.advance_exit(CloseAction::Check, cx)
    }

    pub(crate) fn exiting(&self) -> bool {
        self.exiting.is_some()
    }

    pub(super) fn advance_exit(&mut self, stage: CloseAction, cx: &mut Context<Self>) -> bool {
        if self.workspaces.iter().any(Workspace::preparing_close) || !self.flush_drafts(cx) {
            return false;
        }
        for w in &mut self.workspaces {
            if let Err(e) = w.prepare_close(stage) {
                let id = w.id;
                self.close_failed(id, e.to_string(), cx);
                return false;
            }
        }
        !self.workspaces.iter().any(Workspace::preparing_close)
    }

    pub(super) fn finish_close(&mut self, id: u64, action: CloseAction, cx: &mut Context<Self>) {
        match action {
            CloseAction::Check => {}
            CloseAction::Exit => {
                if let Some(window) = self.exiting
                    && !self.workspaces.iter().any(Workspace::preparing_close)
                    && self.flush_drafts(cx)
                {
                    // The window-closed handler updates this entity again.
                    cx.defer(move |cx| {
                        let _ = window.update(cx, |_, window, _| window.remove_window());
                    });
                }
            }
            CloseAction::Idle | CloseAction::Remove => {
                if action == CloseAction::Idle
                    && (self.current == Some(id)
                        || self.ws(id).is_some_and(|w| w.navigation.has_queued()))
                {
                    return;
                }
                let Some(w) = self.ws_mut(id) else { return };
                if let Err(e) = w.composer.flush_before_close() {
                    self.close_failed(id, e.to_string(), cx);
                    return;
                }
                self.stop(id);
                if action == CloseAction::Remove {
                    self.forget_workspace(id, cx);
                }
            }
        }
    }

    pub fn shutdown(&mut self) {
        self.persist_config(true);
        for w in &mut self.workspaces {
            w.closing = true;
            w.spawning = false;
            w.generation += 1;
            w.disconnect();
            w.flush_draft();
            w.client.take();
        }
    }

    fn stop(&mut self, id: u64) {
        if let Some(w) = self.ws_mut(id) {
            w.spawning = false;
            w.generation += 1;
            if let Some(c) = w.client.take() {
                w.closing = true;
                c.close();
            }
            if w.status != Status::Missing {
                w.status = Status::Stopped;
            }
            w.navigation.restore(w.session_file.clone());
            w.view = SessionView::default();
            w.timeline = Default::default();
            w.fold_state.clear();
            w.disconnect();
            w.flush_draft();
        }
    }

    pub(super) fn start_idle_timer(&mut self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor()
                    .timer(Duration::from_secs(60))
                    .await;
                let alive = this.update(cx, |app, cx| {
                    app.notify(Dirty::SIDEBAR, cx);
                    let Some(limit) = app.config.idle_limit() else {
                        return;
                    };
                    if app.exiting.is_some() {
                        return;
                    }
                    let idle: Vec<u64> = app
                        .workspaces
                        .iter()
                        .filter(|w| {
                            Some(w.id) != app.current
                                && w.status == Status::Ready
                                && w.client.is_some()
                                && w.composer.loading == 0
                                && w.pending.is_empty()
                                && !w.view.running
                                && w.last_active.elapsed() > limit
                        })
                        .map(|w| w.id)
                        .collect();
                    for id in idle {
                        if let Some(w) = app.ws_mut(id)
                            && let Err(e) = w.prepare_close(CloseAction::Idle)
                        {
                            w.error = Some(e.to_string());
                        }
                    }
                });
                if alive.is_err() {
                    break;
                }
            }
        })
        .detach();
    }

    pub fn toggle_expanded(&mut self, id: u64, cx: &mut Context<Self>) {
        let Some(w) = self.ws_mut(id) else {
            return;
        };
        w.expanded = !w.expanded;
        if w.expanded {
            if w.status == Status::Ready && !w.listing() {
                self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
            } else {
                self.start(id, cx);
            }
        }
    }

    pub fn add_folder(&mut self, cx: &mut Context<Self>) {
        let rx = cx.prompt_for_paths(PathPromptOptions {
            files: false,
            directories: true,
            multiple: false,
            prompt: Some("添加为工作区".into()),
        });
        cx.spawn(async move |this, cx| {
            let Ok(Ok(Some(paths))) = rx.await else {
                return;
            };
            let Some(path) = paths.into_iter().next() else {
                return;
            };
            let _ = this.update(cx, |app, cx| {
                app.open_folder(path, cx);
            });
        })
        .detach();
    }

    pub fn open_folder(&mut self, path: PathBuf, cx: &mut Context<Self>) {
        let id = match find_workspace(self.workspaces.iter().map(|w| &w.entry), &path) {
            Some(index) => {
                self.workspaces[index].expanded = true;
                self.workspaces[index].id
            }
            None => self.push_workspace(WorkspaceEntry::new(path)),
        };
        self.select(id, cx);
        self.notify(Dirty::ALL, cx);
    }

    pub fn remove_workspace(&mut self, id: u64, cx: &mut Context<Self>) {
        if self.exiting.is_some() {
            return;
        }
        let Some(w) = self.ws_mut(id) else { return };
        if w.preparing_close() {
            return;
        }
        if w.client.is_none() {
            self.finish_close(id, CloseAction::Remove, cx);
        } else if let Err(e) = w.prepare_close(CloseAction::Remove) {
            self.close_failed(id, e.to_string(), cx);
        }
    }

    fn forget_workspace(&mut self, id: u64, cx: &mut Context<Self>) {
        self.workspaces.retain(|w| w.id != id);
        if self.rename.as_ref().is_some_and(|(ws, _, _)| *ws == id) {
            self.rename = None;
        }
        if self.current == Some(id) {
            self.current = None;
            self.menu = None;
            if let Some(next) = self.workspaces.first().map(|w| w.id) {
                self.select(next, cx);
                return;
            }
        }
        self.save_config();
    }

    pub fn restart(&mut self, id: u64, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id) {
            w.spawning = false;
            w.generation += 1;
            if let Some(c) = w.client.take() {
                c.close();
            }
            w.disconnect();
            w.status = if w.entry.path.is_dir() {
                Status::Stopped
            } else {
                Status::Missing
            };
            w.restore_target();
        }
        self.start(id, cx);
    }
}
