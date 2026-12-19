use crate::{
    app::{DesktopApp, Dirty, Menu, Pending, View, Workspace},
    composer::{self, Attachment, Suggestion},
    state::Item,
};
use gpui_kit::*;
use serde_json::json;
use std::{path::PathBuf, time::Duration};

impl DesktopApp {
    pub(crate) fn start_draft_timer(&self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor()
                    .timer(Duration::from_millis(650))
                    .await;
                if this
                    .update(cx, |app, cx| {
                        app.persist_config(false);
                        let mut chrome = false;
                        let mut status = false;
                        for w in &mut app.workspaces {
                            if let Err(err) = w.composer.autosave() {
                                w.error = Some(format!("草稿保存失败：{err}"));
                                chrome = true;
                            }
                            if Some(w.id) == app.current {
                                chrome |= w.slow_open();
                                status |= w.view.running;
                            }
                        }
                        if chrome && status {
                            app.notify(Dirty::CHROME | Dirty::STATUS, cx);
                        } else if chrome {
                            app.notify(Dirty::CHROME, cx);
                        } else if status {
                            app.notify(Dirty::STATUS, cx);
                        }
                    })
                    .is_err()
                {
                    break;
                }
            }
        })
        .detach();
    }

    pub(crate) fn index_files(&mut self, id: u64, cx: &mut Context<Self>) {
        let Some(w) = self.ws_mut(id) else { return };
        if !w.composer.needs_index() {
            return;
        }
        w.composer.scanning = true;
        let root = w.entry.path.clone();
        let previous = w.composer.index.clone();
        let scan = cx
            .background_executor()
            .spawn(async move { crate::file_index::FileIndex::refresh(&root, previous) });
        cx.spawn(async move |this, cx| {
            let paths = scan.await;
            let _ = this.update(cx, |app, cx| {
                if let Some(w) = app.ws_mut(id) {
                    w.composer.index = Some(paths);
                    w.composer.checked_at = Some(std::time::Instant::now());
                    w.composer.scanning = false;
                    app.notify(Dirty::COMPOSER, cx);
                }
            });
        })
        .detach();
    }

    fn attach(
        &mut self,
        id: u64,
        raw: Vec<(String, Vec<u8>)>,
        paths: Vec<PathBuf>,
        cx: &mut Context<Self>,
    ) {
        let Some(w) = self.ws_mut(id) else { return };
        let key = w.composer.session.clone();
        w.composer.loading += 1;
        let job = cx.background_executor().spawn(async move {
            raw.into_iter()
                .map(|(name, data)| Attachment::picture(name, &data))
                .chain(paths.into_iter().map(Attachment::from_path))
                .collect::<Vec<_>>()
        });
        cx.spawn(async move |this, cx| {
            let files = job.await;
            let _ = this.update(cx, |app, cx| {
                if let Some(w) = app.ws_mut(id)
                    && w.composer.session == key
                {
                    w.composer.loading = w.composer.loading.saturating_sub(1);
                    for file in files {
                        if let Err(e) = file.and_then(|f| w.composer.add(f)) {
                            w.error = Some(e);
                        }
                    }
                    app.notify(Dirty::CHROME | Dirty::COMPOSER, cx);
                }
            });
        })
        .detach();
        self.notify(Dirty::COMPOSER, cx);
    }
    pub(crate) fn attach_paths(&mut self, id: u64, paths: Vec<PathBuf>, cx: &mut Context<Self>) {
        self.attach(id, vec![], paths, cx)
    }
    pub(crate) fn paste(&mut self, id: u64, item: &ClipboardItem, cx: &mut Context<Self>) -> bool {
        let mut raw = vec![];
        let mut paths = vec![];
        for entry in item.entries() {
            match entry {
                ClipboardEntry::Image(i) => raw.push(("剪贴板".to_string(), i.bytes.clone())),
                ClipboardEntry::ExternalPaths(p) => paths.extend_from_slice(p.paths()),
                _ => {}
            }
        }
        if !raw.is_empty() || !paths.is_empty() {
            self.attach(id, raw, paths, cx);
            return true;
        }
        if let Some(text) = item.text()
            && (text.len() > 4000 || text.lines().count() > 40)
        {
            if let Some(w) = self.ws_mut(id) {
                let _ = w.composer.add(Attachment::Paste(text.to_string()));
                self.notify(Dirty::COMPOSER, cx);
            }
            return true;
        }
        false
    }
    pub(crate) fn sync_editor(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(w) = self.current_ws()
            && w.input.is_some()
        {
            let text = w.composer.draft().text.clone();
            w.input().update(cx, |s, cx| {
                s.set_value(text, window, cx);
                s.focus(window, cx);
            });
            self.notify(Dirty::COMPOSER, cx);
        }
    }
    pub(crate) fn edit_message(&mut self, entry_id: Option<&str>, ts: i64, cx: &mut Context<Self>) {
        if let Some(w) = self.current_ws()
            && w.can_submit()
            && !w.view.running
        {
            self.send(
                w.id,
                "fork_for_edit",
                json!({"entryId":entry_id,"editTimestamp":ts}),
                Pending::Edit,
            );
            self.notify(Dirty::ALL, cx);
        }
    }
    pub(crate) fn pick(&mut self, s: Suggestion, window: &mut Window, cx: &mut Context<Self>) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        if w.input.is_none() {
            return;
        }
        let mut text = w.input().read(cx).value().to_string();
        if text.get(s.start..s.end).is_none() {
            return;
        }
        let trailing_space = text[s.end..].starts_with(' ');
        let pad = if trailing_space { "" } else { " " };
        let value = if s.command {
            format!("{}{pad}", s.value)
        } else if s.value.contains(char::is_whitespace) {
            format!("@\"{}\"{pad}", s.value)
        } else {
            format!("@{}{pad}", s.value)
        };
        text.replace_range(s.start..s.end, &value);
        let pos = s.start + value.len() + usize::from(trailing_space);
        w.composer.change().text = text;
        self.sync_editor(window, cx);
        if let Some(w) = self.current_ws() {
            w.input()
                .update(cx, |s, cx| s.set_selections(vec![(pos..pos, false)], cx));
        }
    }
    pub(crate) fn choices(w: &Workspace, cx: &App) -> Vec<Suggestion> {
        if w.input.is_none() {
            return vec![];
        }
        let editor = w.input().read(cx);
        if editor.is_composing() {
            return vec![];
        }
        w.composer
            .suggestions(&w.composer.draft().text, editor.cursor())
    }
    pub(crate) fn enter(&mut self, secondary: bool, window: &mut Window, cx: &mut Context<Self>) {
        let Some(w) = self.current_ws() else { return };
        let id = w.id;
        if w.input.is_none() {
            return;
        }
        let text = w.input().read(cx).value();
        if !secondary {
            if w.composer.scanning
                && w.composer.index.is_none()
                && composer::token(&text, w.input().read(cx).cursor())
                    .is_some_and(|(_, s)| s.starts_with('@'))
                && !w.composer.dismissed
            {
                return;
            }
            let choices = Self::choices(w, cx);
            if !choices.is_empty()
                && let Some(choice) = choices.get(w.composer.selected % choices.len()).cloned()
                && choice.value != text.trim()
            {
                self.pick(choice, window, cx);
                return;
            }
            if composer::BUILTINS
                .iter()
                .any(|(name, _)| text.trim().strip_prefix('/') == Some(*name))
            {
                let cmd = text.trim().to_string();
                if matches!(cmd.as_str(), "/new" | "/compact") && w.view.running {
                    self.flash("运行中，请先停止当前任务", cx);
                    return;
                }
                if let Some(w) = self.ws_mut(id) {
                    w.composer.change().text.clear();
                }
                self.sync_editor(window, cx);
                match cmd.as_str() {
                    "/new" => self.new_session(id, cx),
                    "/compact" => self.compact(),
                    "/model" => self.menu = Some(Menu::Model),
                    "/settings" => self.open_settings(cx),
                    "/stop" => self.abort(),
                    _ => {}
                }
                self.notify(Dirty::ALL, cx);
                return;
            }
        }
        self.submit(secondary, window, cx);
    }
    pub(crate) fn shortcut(
        &mut self,
        keystroke: &Keystroke,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        let key = keystroke.key.as_str();
        let plain = !keystroke.modifiers.control
            && !keystroke.modifiers.shift
            && !keystroke.modifiers.alt
            && !keystroke.modifiers.platform;
        if self.view == View::Settings {
            if plain && key == "escape" {
                if let Some(ed) = &self.settings.editor {
                    let composing = ed.id_input.read(cx).is_composing()
                        || ed.name.read(cx).is_composing()
                        || ed.base_url.read(cx).is_composing()
                        || ed.api_key.read(cx).is_composing()
                        || ed.models.iter().any(|m| {
                            m.id.read(cx).is_composing() || m.window.read(cx).is_composing()
                        });
                    if composing {
                        return false;
                    }
                    self.settings.editor = None;
                    self.settings.error = None;
                    self.settings.confirm_delete = None;
                } else if self.settings.confirm_delete.take().is_some() {
                    // Cancel inline provider delete confirmation first.
                } else {
                    self.view = View::Chat;
                }
                self.notify(Dirty::ALL, cx);
                return true;
            }
            return false;
        }
        if let Some((id, sid, input)) = self.rename.clone()
            && !input.read(cx).is_composing()
        {
            if plain && key == "escape" {
                self.rename = None;
                self.notify(Dirty::SIDEBAR, cx);
                return true;
            }
            if plain && key == "enter" && input.focus_handle(cx).is_focused(window) {
                self.session_action(id, &sid, Some(input.read(cx).value().to_string()), cx);
                self.notify(Dirty::SIDEBAR, cx);
                return true;
            }
        }
        let search_focused = self.search.focus_handle(cx).is_focused(window);
        if search_focused && !self.search.read(cx).is_composing() {
            if plain && key == "escape" {
                let had_query = !self.search.read(cx).value().is_empty();
                if had_query {
                    self.search.update(cx, |s, cx| s.set_value("", window, cx));
                }
                if let Some(w) = self.current_ws()
                    && w.input.is_some()
                {
                    w.input().update(cx, |s, cx| s.focus(window, cx));
                } else {
                    window.blur(cx);
                }
                self.notify(Dirty::SIDEBAR, cx);
                return true;
            }
            if plain && key == "enter" {
                let query = self.search.read(cx).value().trim().to_lowercase();
                let hit = self.workspaces.iter().find_map(|w| {
                    w.sessions
                        .iter()
                        .find(|s| {
                            s.archived == self.show_archived
                                && (query.is_empty() || s.title.to_lowercase().contains(&query))
                        })
                        .map(|s| (w.id, s.path.clone()))
                });
                if let Some((ws_id, path)) = hit {
                    self.open_session(ws_id, path, cx);
                    self.notify(Dirty::ALL, cx);
                    return true;
                }
            }
        }
        if plain && key == "escape" {
            if self.search.read(cx).is_composing() {
                return false;
            }
            if let Some(w) = self.current_ws() {
                if w.input
                    .as_ref()
                    .is_some_and(|(input, _)| input.read(cx).is_composing())
                {
                    return false;
                }
                let has_suggestions = !Self::choices(w, cx).is_empty()
                    || (w.composer.scanning && !w.composer.dismissed);
                let expanded = w.composer.expanded;
                let running = w.view.running;
                if has_suggestions {
                    if let Some(id) = self.current
                        && let Some(w) = self.ws_mut(id)
                    {
                        w.composer.dismissed = true;
                    }
                    self.notify(Dirty::COMPOSER, cx);
                    return true;
                }
                if self.menu.take().is_some() {
                    self.notify(Dirty::COMPOSER, cx);
                    return true;
                }
                if expanded {
                    self.expand_editor(window, cx);
                    return true;
                }
                if running {
                    self.abort();
                    self.notify(Dirty::ALL, cx);
                    return true;
                }
            } else if self.menu.take().is_some() {
                self.notify(Dirty::COMPOSER, cx);
                return true;
            }
            return false;
        }
        if key == "tab"
            && keystroke.modifiers.shift
            && !keystroke.modifiers.control
            && !keystroke.modifiers.alt
            && self.menu.is_none()
            && let Some(w) = self.current_ws()
            && w.input
                .as_ref()
                .is_some_and(|(input, _)| input.focus_handle(cx).is_focused(window))
        {
            self.cycle_approval();
            self.notify(Dirty::THREAD | Dirty::COMPOSER, cx);
            return true;
        }
        if plain
            && !search_focused
            && self.rename.is_none()
            && self.menu.is_none()
            && let Some(w) = self.current_ws()
        {
            let input_empty = w
                .input
                .as_ref()
                .is_none_or(|(input, _)| !input.read(cx).is_composing() && input.read(cx).value().is_empty());
            let input_focused = w
                .input
                .as_ref()
                .is_some_and(|(input, _)| input.focus_handle(cx).is_focused(window));
            if input_empty || !input_focused {
                if let Some(q) = w.view.question.clone()
                    && let Some(idx) = match key {
                        "1" => Some(0),
                        "2" => Some(1),
                        "3" => Some(2),
                        "4" => Some(3),
                        _ => None,
                    }
                    && let Some((label, _)) = q.options.get(idx)
                {
                    self.answer_question(&q.tool_call_id, Some(label));
                    self.notify(Dirty::ALL, cx);
                    return true;
                }
                if let Some(call_id) = w.view.pending_tool().map(|t| t.id.clone())
                    && let Some(decision) = match key {
                        "y" => Some("once"),
                        "a" => Some("always"),
                        "n" => Some("deny"),
                        _ => None,
                    }
                {
                    self.approve(&call_id, decision);
                    self.notify(Dirty::ALL, cx);
                    return true;
                }
            }
        }
        if !keystroke.modifiers.control {
            return false;
        }
        if !keystroke.modifiers.shift && matches!(key, "b" | "k") {
            if key == "b" {
                self.config.sidebar_collapsed = !self.config.sidebar_collapsed;
                self.save_config();
                self.notify(Dirty::ALL, cx);
            } else {
                self.focus_search(window, cx);
            }
            return true;
        }
        let Some(w) = self.current_ws() else {
            return false;
        };
        if w.input.is_none() || w.input().read(cx).is_composing() {
            return false;
        }
        let id = w.id;
        match (keystroke.key.as_str(), keystroke.modifiers.shift) {
            ("n", false) => self.new_session(id, cx),
            ("l", false) => w.input().update(cx, |s, cx| s.focus(window, cx)),
            ("enter", true) => self.expand_editor(window, cx),
            _ => return false,
        }
        self.notify(Dirty::ALL, cx);
        true
    }
    pub(crate) fn expand_editor(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(id) = self.current
            && let Some(w) = self.ws_mut(id)
        {
            if w.input.is_none() {
                return;
            }
            w.composer.expanded = !w.composer.expanded;
            let big = w.composer.expanded;
            w.input().update(cx, |s, cx| {
                s.set_auto_grow(1, if big { 100 } else { 8 }, cx);
                s.focus(window, cx)
            });
            self.notify(Dirty::ALL, cx);
        }
    }
    pub(crate) fn composer_key(
        &mut self,
        ev: &KeyDownEvent,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        let Some((input, _)) = &w.input else { return };
        let editor = input.read(cx);
        if editor.is_composing() || ev.keystroke.modifiers.shift || ev.keystroke.modifiers.control {
            return;
        }
        let choices = Self::choices(w, cx);
        let n = choices.len();
        let key = ev.keystroke.key.as_str();
        match key {
            "tab" if n > 0 => {
                let s = choices[w.composer.selected % n].clone();
                self.pick(s, window, cx);
            }
            "up" | "down" if n > 0 => {
                w.composer.selected =
                    (w.composer.selected + if key == "up" { n - 1 } else { 1 }) % n
            }
            "up" | "down"
                if {
                    let value = editor.value();
                    if value.is_empty() {
                        key == "up"
                    } else if w.composer.history_pos.is_some() {
                        let cursor = editor.cursor().min(value.len());
                        if key == "up" {
                            value
                                .get(..cursor)
                                .is_some_and(|before| !before.contains('\n'))
                        } else {
                            value
                                .get(cursor..)
                                .is_some_and(|after| !after.contains('\n'))
                        }
                    } else {
                        false
                    }
                } =>
            {
                let pos = match (w.composer.history_pos, key) {
                    (Some(0), "down") => None,
                    (Some(i), "down") => Some(i - 1),
                    (Some(i), _) => Some(i + 1),
                    (None, "up") => Some(0),
                    _ => return,
                };
                let text = if let Some(i) = pos {
                    let Some(text) = w
                        .view
                        .items
                        .iter()
                        .rev()
                        .filter_map(|item| match item {
                            Item::User { text, .. } if !text.is_empty() => Some(text),
                            _ => None,
                        })
                        .nth(i)
                    else {
                        return;
                    };
                    text.clone()
                } else {
                    String::new()
                };
                w.composer.change().text = text;
                w.composer.history_pos = pos;
                w.composer.dismissed = true;
                self.sync_editor(window, cx);
            }
            _ => return,
        }
        cx.stop_propagation();
        window.prevent_default();
        self.notify(Dirty::COMPOSER, cx);
    }
    pub(crate) fn choose_files(&mut self, id: u64, cx: &mut Context<Self>) {
        let key = self.ws(id).map(|w| w.composer.session.clone());
        let rx = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: true,
            prompt: Some("添加文件或图片".into()),
        });
        cx.spawn(async move |this, cx| {
            if let Ok(Ok(Some(paths))) = rx.await {
                let _ = this.update(cx, |app, cx| {
                    if app.ws(id).map(|w| &w.composer.session) == key.as_ref() {
                        app.attach_paths(id, paths, cx);
                    }
                });
            }
        })
        .detach();
    }
    /// Inserts `@` (file reference) or `/` (command) and opens its completions.
    pub(crate) fn insert_trigger(
        &mut self,
        id: u64,
        value: &'static str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.menu = None;
        if let Some(w) = self.ws_mut(id) {
            let draft = w.composer.change();
            if value == "/" {
                if draft.text.is_empty() {
                    draft.text.push('/');
                } else {
                    draft.text.insert_str(0, "/ ");
                }
            } else {
                if !draft.text.is_empty() && !draft.text.ends_with(char::is_whitespace) {
                    draft.text.push(' ')
                }
                draft.text.push('@');
            }
            w.composer.dismissed = false;
        }
        self.sync_editor(window, cx);
        if value == "@" {
            self.index_files(id, cx);
        } else if let Some(w) = self.ws(id).filter(|w| w.input.is_some()) {
            w.input()
                .update(cx, |s, cx| s.set_selections(vec![(1..1, false)], cx));
        }
    }
    /// Moves a collapsed paste back into the editor.
    pub(crate) fn expand_paste(
        &mut self,
        id: u64,
        index: usize,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if let Some(w) = self.ws_mut(id)
            && matches!(
                w.composer.draft().files.get(index),
                Some(Attachment::Paste(_))
            )
            && let Attachment::Paste(text) = w.composer.change().files.remove(index)
        {
            let draft = w.composer.change();
            if !draft.text.is_empty() {
                draft.text.push('\n');
            }
            draft.text.push_str(&text);
        }
        self.sync_editor(window, cx);
    }
    pub(crate) fn remove_attachment(&mut self, id: u64, index: usize, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id)
            && index < w.composer.draft().files.len()
        {
            w.composer.change().files.remove(index);
        }
        self.notify(Dirty::COMPOSER, cx);
    }
}
