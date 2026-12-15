use crate::{
    app::{DesktopApp, Menu, Pending, View, Workspace},
    composer::{self, Attachment, Suggestion},
    scale::{TextScale as _, icon_button},
    state::Item,
    ui::{HOVER, MUTED, OK, ghost},
};
use gpui_kit::assets::IconName;
use gpui_kit::prelude::FluentBuilder as _;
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
                        let mut redraw = false;
                        for w in &mut app.workspaces {
                            if let Err(err) = w.composer.autosave() {
                                w.error = Some(format!("草稿保存失败：{err}"));
                                redraw = true;
                            }
                            redraw |=
                                (w.view.running || w.slow_open()) && Some(w.id) == app.current;
                        }
                        if redraw {
                            cx.notify();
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
                    cx.notify();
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
                    cx.notify();
                }
            });
        })
        .detach();
        cx.notify();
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
                cx.notify();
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
            cx.notify();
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
            cx.notify();
        }
    }
    fn pick(&mut self, s: Suggestion, window: &mut Window, cx: &mut Context<Self>) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        if w.input.is_none() {
            return;
        }
        let mut text = w.input().read(cx).value().to_string();
        if text.get(s.start..s.end).is_none() {
            return;
        }
        let value = if s.command {
            format!("{} ", s.value)
        } else if s.value.contains(char::is_whitespace) {
            format!("@\"{}\" ", s.value)
        } else {
            format!("@{} ", s.value)
        };
        text.replace_range(s.start..s.end, &value);
        let pos = s.start + value.len();
        w.composer.change().text = text;
        self.sync_editor(window, cx);
        if let Some(w) = self.current_ws() {
            w.input()
                .update(cx, |s, cx| s.set_selections(vec![(pos..pos, false)], cx));
        }
    }
    fn choices(w: &Workspace, cx: &App) -> Vec<Suggestion> {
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
                if let Some(w) = self.ws_mut(id) {
                    w.composer.change().text.clear();
                }
                self.sync_editor(window, cx);
                match text.trim() {
                    "/new" => self.new_session(id, cx),
                    "/compact" => self.compact(),
                    "/model" => self.menu = Some(Menu::Model),
                    "/settings" => self.open_settings(cx),
                    "/stop" => self.abort(),
                    _ => {}
                }
                cx.notify();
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
                        || ed
                            .models
                            .iter()
                            .any(|m| m.id.read(cx).is_composing() || m.window.read(cx).is_composing());
                    if composing {
                        return false;
                    }
                    self.settings.editor = None;
                    self.settings.error = None;
                } else {
                    self.view = View::Chat;
                }
                cx.notify();
                return true;
            }
            return false;
        }
        if let Some((id, sid, input)) = self.rename.clone()
            && input.focus_handle(cx).is_focused(window)
            && !input.read(cx).is_composing()
            && matches!(key, "enter" | "escape")
        {
            if key == "escape" {
                self.rename = None;
            } else {
                self.session_action(id, &sid, Some(input.read(cx).value().to_string()), cx);
            }
            cx.notify();
            return true;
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
                let has_suggestions = !Self::choices(w, cx).is_empty() || w.composer.scanning;
                let expanded = w.composer.expanded;
                let running = w.view.running;
                if has_suggestions {
                    if let Some(id) = self.current
                        && let Some(w) = self.ws_mut(id)
                    {
                        w.composer.dismissed = true;
                    }
                    cx.notify();
                    return true;
                }
                if self.menu.take().is_some() {
                    cx.notify();
                    return true;
                }
                if expanded {
                    self.expand_editor(window, cx);
                    return true;
                }
                if running {
                    self.abort();
                    cx.notify();
                    return true;
                }
            } else if self.menu.take().is_some() {
                cx.notify();
                return true;
            }
            return false;
        }
        if !keystroke.modifiers.control {
            return false;
        }
        if !keystroke.modifiers.shift && matches!(key, "b" | "k") {
            if key == "b" {
                self.config.sidebar_collapsed = !self.config.sidebar_collapsed;
            } else {
                self.config.sidebar_collapsed = false;
                cx.on_next_frame(window, |app, window, cx| {
                    app.search.update(cx, |s, cx| {
                        s.focus(window, cx);
                        s.select_all(window, cx);
                    });
                });
            }
            self.save_config();
            cx.notify();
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
        cx.notify();
        true
    }
    fn expand_editor(&mut self, window: &mut Window, cx: &mut Context<Self>) {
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
            cx.notify();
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
            "escape" if n > 0 || w.composer.scanning => w.composer.dismissed = true,
            "escape" if w.composer.expanded => self.expand_editor(window, cx),
            "escape" => {
                if self.menu.take().is_none() {
                    self.abort();
                }
            }
            "tab" if n > 0 => {
                let s = choices[w.composer.selected % n].clone();
                self.pick(s, window, cx);
            }
            "up" | "down" if n > 0 => {
                w.composer.selected =
                    (w.composer.selected + if key == "up" { n - 1 } else { 1 }) % n
            }
            "up" | "down" if {
                let value = editor.value();
                if value.is_empty() {
                    key == "up"
                } else if w.composer.history_pos.is_some() {
                    let cursor = editor.cursor().min(value.len());
                    if key == "up" {
                        value.get(..cursor).is_some_and(|before| !before.contains('\n'))
                    } else {
                        value.get(cursor..).is_some_and(|after| !after.contains('\n'))
                    }
                } else {
                    false
                }
            } => {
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
        cx.notify();
    }
    fn choose_files(&mut self, id: u64, cx: &mut Context<Self>) {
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
    pub(crate) fn composer_tools(&self, w: &Workspace, cx: &mut Context<Self>) -> AnyElement {
        let id = w.id;
        let c = &w.composer;
        let mut col = div().flex().flex_col().gap_1().text_label();
        if self.menu == Some(Menu::Add) {
            let mut menu = div()
                .flex()
                .flex_wrap()
                .gap_1()
                .rounded_md()
                .bg(rgb(HOVER))
                .p_1()
                .child(ghost("attach", "添加图片或文件").on_click(cx.listener(
                    move |app, _, _, cx| {
                        app.menu = None;
                        app.choose_files(id, cx);
                        cx.notify();
                    },
                )));
            for (label, value, icon) in [
                ("引用文件", "@", IconName::AtSign),
                ("选择命令", "/", IconName::Slash),
            ] {
                menu = menu.child(
                    ghost(label, label)
                        .child(crate::scale::icon_sm(icon))
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.menu = None;
                            if let Some(w) = this.ws_mut(id) {
                                let draft = w.composer.change();
                                if value == "/" {
                                    draft.text.insert_str(0, "/ ");
                                } else {
                                    if !draft.text.is_empty() {
                                        draft.text.push(' ')
                                    }
                                    draft.text.push('@');
                                }
                            }
                            this.sync_editor(window, cx);
                            if value == "@" {
                                this.index_files(id, cx);
                            } else if let Some(w) = this.ws(id).filter(|w| w.input.is_some()) {
                                w.input()
                                    .update(cx, |s, cx| s.set_selections(vec![(1..1, false)], cx));
                            }
                        })),
                );
            }

            col = col.child(menu);
        }
        let bar = div()
            .flex()
            .items_center()
            .gap_1()
            .text_color(rgb(MUTED))
            .child(
                icon_button("add-menu", IconName::Plus, "添加附件、引用文件或选择命令").on_click(
                    cx.listener(|app, _, _, cx| {
                        app.menu = (app.menu != Some(Menu::Add)).then_some(Menu::Add);
                        cx.notify();
                    }),
                ),
            )
            .child(div().flex_1())
            .when(c.loading > 0, |d| d.child("正在处理附件…"))
            .when(c.scanning && c.index.is_none(), |d| d.child("索引文件中…"))
            .child(
                icon_button(
                    "expand",
                    if c.expanded {
                        IconName::Shrink
                    } else {
                        IconName::Expand
                    },
                    if c.expanded {
                        "收起编辑器  Ctrl+Shift+Enter"
                    } else {
                        "展开编辑器  Ctrl+Shift+Enter"
                    },
                )
                .on_click(cx.listener(|this, _, window, cx| this.expand_editor(window, cx))),
            );
        let choices = Self::choices(w, cx);
        if !choices.is_empty() {
            let selected = c.selected % choices.len();
            let mut menu = div().rounded_md().bg(rgb(HOVER)).p_1();
            for (i, s) in choices.into_iter().enumerate() {
                menu =
                    menu.child(
                        ghost(("suggest", i), s.value.clone())
                            .truncate()
                            .flex()
                            .items_center()
                            .when(i == selected, |d| {
                                d.bg(rgb(crate::ui::BORDER)).text_color(rgb(OK))
                            })
                            .child(
                                div()
                                    .ml_2()
                                    .truncate()
                                    .text_color(rgb(MUTED))
                                    .child(s.hint.clone()),
                            )
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.pick(s.clone(), window, cx)
                            })),
                    );
            }
            col = col.child(menu);
        }
        if !c.draft().files.is_empty() {
            let mut files = div()
                .id("attachment-list")
                .flex()
                .flex_wrap()
                .gap_1()
                .max_h(rems(5.5))
                .overflow_y_scroll();
            for (i, f) in c.draft().files.iter().enumerate() {
                let mut chip = div()
                    .flex()
                    .items_center()
                    .rounded_md()
                    .bg(rgb(HOVER))
                    .pl_2()
                    .child(div().truncate().max_w(rems(13.)).child(f.label()));
                if matches!(f, Attachment::Paste(_)) {
                    chip = chip.child(ghost(("paste", i), "展开").on_click(cx.listener(
                        move |this, _, window, cx| {
                            if let Some(w) = this.ws_mut(id)
                                && matches!(
                                    w.composer.draft().files.get(i),
                                    Some(Attachment::Paste(_))
                                )
                                && let Attachment::Paste(text) = w.composer.change().files.remove(i)
                            {
                                let draft = w.composer.change();
                                if !draft.text.is_empty() {
                                    draft.text.push('\n');
                                }
                                draft.text.push_str(&text);
                            }
                            this.sync_editor(window, cx);
                        },
                    )));
                }
                files = files.child(chip.child(
                    icon_button(("remove", i), IconName::Close, "移除附件").on_click(cx.listener(
                        move |this, _, _, cx| {
                            if let Some(w) = this.ws_mut(id)
                                && i < w.composer.draft().files.len()
                            {
                                w.composer.change().files.remove(i);
                            }
                            cx.notify();
                        },
                    )),
                ));
            }
            col = col.child(files);
        }
        col.child(bar).into_any_element()
    }
}
