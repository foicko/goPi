use super::*;

impl DesktopApp {
    pub fn open_session(&mut self, id: u64, path: String, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id) {
            w.navigation.request(path);
        }
        self.select(id, cx);
    }

    pub fn new_session(&mut self, id: u64, cx: &mut Context<Self>) {
        self.show_archived = false;
        let Some(w) = self.ws_mut(id) else { return };
        if w.view.running {
            w.error = Some("请结束或停止运行，再新建会话。".into());
            return;
        }
        let was_ready = w.status == Status::Ready && w.client.is_some();
        let was_loading = w.navigation.loading();
        let was_closing = w.preparing_close();
        let already_empty = was_ready
            && !was_loading
            && !w.changing_session()
            && !w.navigation.has_queued()
            && w.session_file.is_none()
            && w.view.items.is_empty();
        // Cancel any queued session switch before select() so resume_open() cannot race with new_session.
        if was_closing {
            w.navigation.queue_new();
        } else {
            w.navigation.request_new();
        }
        w.expanded = true;
        w.focus_input = true;
        self.select(id, cx);
        if was_ready && !was_loading && !was_closing && !already_empty {
            self.send(id, "new_session", Value::Null, Pending::SessionChange);
        }
    }

    pub fn delete_session(&mut self, id: u64, session_id: &str, cx: &mut Context<Self>) {
        self.start(id, cx);
        let Some(w) = self.ws_mut(id) else { return };
        if w.sessions
            .iter()
            .any(|s| s.id == session_id && w.navigation.queued() == Some(s.path.as_str()))
        {
            w.navigation.cancel_queued();
        }
        if w.has_process() {
            self.send(
                id,
                "delete_session",
                json!({ "sessionId": session_id }),
                Pending::SessionDeleted(session_id.into()),
            );
        }
    }

    pub fn session_action(
        &mut self,
        id: u64,
        sid: &str,
        name: Option<String>,
        cx: &mut Context<Self>,
    ) {
        let Some(target) = self
            .ws(id)
            .and_then(|w| w.sessions.iter().find(|s| s.id == sid))
        else {
            self.flash("找不到该会话", cx);
            return;
        };
        let (fields, kind) = if let Some(name) = name {
            if name.trim().is_empty() {
                self.flash("会话名称不能为空", cx);
                return;
            }
            self.rename = None;
            (
                json!({"action":"rename","name":name.trim()}),
                Pending::Renamed,
            )
        } else {
            (
                json!({"action":"export"}),
                Pending::Export(crate::display::export_name(&target.title)),
            )
        };
        self.manage_session(id, sid, fields, kind, cx);
    }

    pub fn archive(&mut self, id: u64, sid: &str, archived: bool, cx: &mut Context<Self>) {
        self.manage_session(
            id,
            sid,
            json!({"action":"archive","archived":archived}),
            Pending::Archived(archived),
            cx,
        );
    }

    fn manage_session(
        &mut self,
        id: u64,
        sid: &str,
        mut fields: Value,
        kind: Pending,
        cx: &mut Context<Self>,
    ) {
        self.start(id, cx);
        let Some(w) = self.ws(id) else { return };
        if !w.has_process()
            || w.preparing_close()
            || (w.composer.session == sid && w.phase().is_some())
        {
            self.flash("工作区不可用或目标会话正在运行，请稍后重试", cx);
            return;
        }
        fields["sessionId"] = json!(sid);
        self.send(id, "manage_session", fields, kind);
        self.notify(Dirty::ALL, cx);
    }
}
