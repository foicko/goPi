use super::*;
impl DesktopApp {
    pub(crate) fn start(&mut self, id: u64, cx: &mut Context<Self>) {
        if self.exiting.is_some() {
            return;
        }
        let args: Vec<String> = self.gopi_args.clone();
        let Some(w) = self.ws_mut(id) else { return };
        if w.client.is_some() {
            return;
        }
        if !w.entry.path.is_dir() {
            w.status = Status::Missing;
            return;
        }
        let arg_refs: Vec<&str> = args.iter().map(String::as_str).collect();
        let (client, mut rx) = match RpcClient::spawn(&gopi_bin(), &w.entry.path, &arg_refs) {
            Ok(x) => x,
            Err(e) => {
                w.status =
                    Status::Failed(format!("启动 gopi 失败：{e}（请检查配套后端或 GOPI_BIN）"));
                return;
            }
        };
        w.client = Some(Arc::new(client));
        w.status = Status::Starting;
        w.catalog_loaded = false;
        w.closing = false;
        w.generation += 1;
        w.disconnect();
        w.last_active = Instant::now();
        let generation = w.generation;
        cx.spawn(async move |this, cx| {
            while let Some(first) = rx.next().await {
                let mut batch = vec![first];
                while batch.len() < 64 {
                    let Ok(rec) = rx.try_recv() else { break };
                    batch.push(rec);
                }
                let alive = this.update(cx, |app, cx| {
                    for rec in batch {
                        app.handle(id, generation, rec, cx);
                    }
                    cx.notify();
                });
                if alive.is_err() {
                    break;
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
        cx.notify();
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
                        || self.ws(id).is_some_and(|w| w.navigation.queued().is_some()))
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
            w.disconnect();
            w.flush_draft();
            w.client.take();
        }
    }

    fn stop(&mut self, id: u64) {
        if let Some(w) = self.ws_mut(id) {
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
                    cx.notify();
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
        cx.notify();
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
        if self.current == Some(id) {
            self.current = self.workspaces.first().map(|w| w.id);
            self.menu = None;
            if let Some(next) = self.current {
                self.start(next, cx);
            }
        }
        self.save_config();
    }

    pub fn restart(&mut self, id: u64, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id) {
            w.client = None;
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
