mod events;
mod lifecycle;
mod navigation;
mod session_actions;
use navigation::Navigation;

use std::collections::{HashMap, VecDeque};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use futures::StreamExt;
use gpui_kit::component::WindowExt as _;
use gpui_kit::component::input::{InputEvent, InputState, TextareaState};
use gpui_kit::*;
use serde_json::{Value, json};

use crate::composer::{Composer, Draft};
use crate::rpc::{Incoming, RpcClient, gopi_bin};
use crate::state::SessionView;
use crate::workspaces::{DesktopConfig, Last, WorkspaceEntry, find_workspace};

#[derive(Clone, Debug, PartialEq)]
pub enum Status {
    Stopped,
    Starting,
    Ready,
    Missing,
    Failed(String),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum CloseAction {
    Idle,
    Remove,
    Check,
    Exit,
}

#[derive(Clone, Debug)]
pub(crate) enum Pending {
    Close(CloseAction),
    Renamed,
    Export(String),
    Archived(bool),
    ListSessions,
    State,
    Models,
    SessionChange,
    Switch,
    SessionDeleted(String),
    Submission(Draft),
    Edit,
    Commands,
    Approval,
    Page,
    Detail(u64, u64),
    Plain,
    Settings(crate::settings::SettingsReply),
}

pub struct DetailEntry {
    pub index: u64,
    pub text: String,
    pub images: Vec<Arc<Image>>,
}

#[derive(Clone, Debug)]
pub struct SessionInfo {
    pub archived: bool,
    pub modified: i64,
    pub id: String,
    pub path: String,
    pub title: String,
}

#[derive(Clone, Debug)]
pub struct ModelInfo {
    pub provider: String,
    pub provider_name: String,
    pub id: String,
    pub name: String,
    pub reasoning: bool,
    pub has_key: bool,
}

#[derive(Clone, Debug, Default)]
pub struct Stats {
    pub context_tokens: u64,
    pub context_window: u64,
    pub reserve_tokens: u64,
    pub system_tokens: u64,
    pub compactions: u64,
    pub auto_compaction: bool,
    /// Token totals of the whole session file, all branches included.
    pub usage: crate::state::TokenDetails,
}

impl Stats {
    pub(crate) fn from_state(data: &Value) -> Option<Self> {
        let stats = data.get("stats")?;
        if stats["sessionId"] != data["sessionId"] {
            return None;
        }
        Some(Self {
            context_tokens: stats["contextTokens"].as_u64()?,
            context_window: stats["contextWindow"].as_u64()?,
            reserve_tokens: stats["reserveTokens"].as_u64()?,
            system_tokens: stats["systemTokens"].as_u64().unwrap_or_default(),
            compactions: stats["compactions"].as_u64().unwrap_or_default(),
            auto_compaction: stats["autoCompaction"].as_bool().unwrap_or(true),
            usage: crate::state::TokenDetails::read(&stats["tokens"]),
        })
    }
}

pub struct Workspace {
    pub(crate) input: Option<(Entity<TextareaState>, Subscription)>,
    pub(crate) sync_input: bool,
    pub(crate) focus_input: bool,
    pub composer: Composer,
    pub timeline: crate::timeline::Timeline,
    pub stopping: bool,
    pub details: VecDeque<DetailEntry>,
    /// Explicit open/closed overrides keyed by stable timeline item id.
    pub fold_state: HashMap<String, bool>,
    pub last_fold: Option<(String, std::time::Instant)>,
    saved_threads: std::collections::VecDeque<(String, HashMap<String, bool>, Option<ListOffset>)>,

    pub id: u64,
    pub entry: WorkspaceEntry,
    pub status: Status,
    pub expanded: bool,
    client: Option<Arc<RpcClient>>,
    spawning: bool,
    queued_sends: Vec<(String, Value, Pending)>,
    generation: u64,
    closing: bool,
    pending: HashMap<String, Pending>,
    pub view: SessionView,
    pub sessions: Vec<SessionInfo>,
    pub session_file: Option<String>,
    pub session_name: Option<String>,
    navigation: Navigation,
    pub model_label: Option<String>,
    pub model_key: Option<(String, String)>,
    pub thinking: String,
    pub approval_mode: String,
    pub session_approval: Option<String>,
    catalog_loaded: bool,
    pub models: Vec<ModelInfo>,
    pub stats: Option<Stats>,
    pub error: Option<String>,

    last_active: Instant,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum View {
    Chat,
    Settings,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Menu {
    Add,
    Model,
    Context,
    Approval,
}

/// Regions of the window that can be invalidated independently.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Dirty(u8);

impl Dirty {
    pub(crate) const CHROME: Self = Self(1 << 0);
    pub(crate) const SIDEBAR: Self = Self(1 << 1);
    pub(crate) const THREAD: Self = Self(1 << 2);
    pub(crate) const COMPOSER: Self = Self(1 << 3);
    pub(crate) const STATUS: Self = Self(1 << 4);
    pub(crate) const ALL: Self =
        Self(Self::CHROME.0 | Self::SIDEBAR.0 | Self::THREAD.0 | Self::COMPOSER.0 | Self::STATUS.0);

    pub(crate) fn contains(self, other: Self) -> bool {
        (self.0 & other.0) == other.0
    }
}

impl std::ops::BitOr for Dirty {
    type Output = Self;
    fn bitor(self, rhs: Self) -> Self {
        Self(self.0 | rhs.0)
    }
}

pub struct DesktopApp {
    pub show_archived: bool,
    base_font: Pixels,
    pub(crate) metrics: crate::display::Metrics,
    zoom_wheel: crate::display::ZoomWheel,
    window_active: bool,
    exiting: Option<AnyWindowHandle>,
    pub search: Entity<InputState>,
    pub rename: Option<(u64, String, Entity<InputState>)>,
    pub feedback: Option<String>,
    feedback_timer: Option<Task<()>>,
    config_path: PathBuf,
    config_writer: crate::workspaces::ConfigWriter,
    pub config: DesktopConfig,
    pub workspaces: Vec<Workspace>,
    pub current: Option<u64>,
    next_id: u64,
    pub(crate) gopi_args: Vec<String>,

    pub menu: Option<Menu>,
    pub config_error: Option<String>,
    pub view: View,
    pub settings: crate::settings::SettingsState,

    pub(crate) sidebar_view: Entity<crate::ui::SidebarView>,
    pub(crate) thread_view: Entity<crate::ui::ThreadView>,
    pub(crate) composer_view: Entity<crate::ui::ComposerView>,
    pub(crate) status_view: Entity<crate::ui::StatusBarView>,
    pub(crate) indicators: crate::motion::Indicators,
}

pub fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

fn same_session_path(a: &str, b: &str) -> bool {
    if cfg!(windows) {
        a.eq_ignore_ascii_case(b)
    } else {
        a == b
    }
}

impl Workspace {
    fn new(id: u64, entry: WorkspaceEntry, config: &std::path::Path) -> Self {
        let status = if entry.path.is_dir() {
            Status::Stopped
        } else {
            Status::Missing
        };
        Self {
            input: None,
            sync_input: false,
            focus_input: false,
            timeline: Default::default(),
            stopping: false,
            composer: Composer::new(config, entry.path.clone()),
            details: VecDeque::new(),
            fold_state: HashMap::new(),
            last_fold: None,
            saved_threads: Default::default(),
            id,
            entry,
            status,
            expanded: false,
            client: None,
            spawning: false,
            queued_sends: Vec::new(),
            generation: 0,
            closing: false,
            pending: HashMap::new(),
            view: SessionView::default(),
            sessions: Vec::new(),
            session_file: None,
            session_name: None,
            navigation: Navigation::default(),
            model_label: None,
            model_key: None,
            thinking: String::new(),
            approval_mode: String::new(),
            session_approval: None,
            catalog_loaded: false,
            models: Vec::new(),
            stats: None,
            error: None,

            last_active: Instant::now(),
        }
    }
    pub fn listing(&self) -> bool {
        self.pending
            .values()
            .chain(self.queued_sends.iter().map(|(_, _, k)| k))
            .any(|p| matches!(p, Pending::ListSessions))
    }
    pub fn phase(&self) -> Option<&'static str> {
        if self.stopping {
            return Some("正在停止");
        }
        if self.view.running {
            if self.view.question.is_some() {
                return Some("等待回答");
            }
            if self.view.approval_pending() {
                return Some("等待审批");
            }
            if self.view.compacting.is_some() {
                return Some("压缩上下文");
            }
            if self.view.retry.is_some() {
                return Some("等待重试");
            }
            if self.view.active_tools > 0 {
                return Some("执行工具");
            }
            return Some(match self.view.streaming {
                Some("text") => "生成回复",
                Some("thinking") => "思考中",
                Some("tool") => "准备工具",
                _ => self.view.request_phase.unwrap_or("等待模型响应"),
            });
        }
        if self
            .pending
            .values()
            .any(|p| matches!(p, Pending::Submission(_)))
        {
            return Some("正在提交");
        }
        None
    }
    pub fn input(&self) -> &Entity<TextareaState> {
        &self.input.as_ref().expect("composer initialized").0
    }
    pub fn loading_page(&self) -> bool {
        self.pending.values().any(|k| matches!(k, Pending::Page))
    }
    pub fn detail(&self, index: u64) -> Option<&DetailEntry> {
        self.details.iter().find(|d| d.index == index)
    }
    pub fn loading_detail(&self, index: u64) -> bool {
        self.pending
            .values()
            .any(|k| matches!(k, Pending::Detail(_, idx) if *idx == index))
    }
    pub(crate) fn store_detail(&mut self, entry: DetailEntry) {
        if let Some(pos) = self.details.iter().position(|d| d.index == entry.index) {
            self.details.remove(pos);
        }
        self.details.push_front(entry);
        self.details.truncate(16);
    }
    pub fn flush_draft(&mut self) {
        if let Err(e) = self.composer.flush() {
            self.error = Some(format!("草稿保存失败：{e}"));
        }
    }
    fn disconnect(&mut self) {
        for (_, kind) in self.pending.drain() {
            if let Pending::Submission(text) = kind {
                self.composer.recover(text);
            }
        }
        for (_, _, kind) in self.queued_sends.drain(..) {
            if let Pending::Submission(text) = kind {
                self.composer.recover(text);
            }
        }
        self.details.clear();
    }

    pub(crate) fn discovering(&self, editor: EntityId) -> bool {
        use crate::settings::SettingsReply;
        self.pending.values().any(|pending| {
            matches!(pending, Pending::Settings(SettingsReply::Discovered(id)) if *id == editor)
        })
    }

    pub fn has_process(&self) -> bool {
        self.client.is_some() || self.spawning
    }

    pub fn is_item_open(&self, key: &str, default: bool) -> bool {
        self.fold_state.get(key).copied().unwrap_or(default)
    }

    pub fn is_open(&self, s: &SessionInfo) -> bool {
        if !self.composer.session.is_empty() && !s.id.is_empty() {
            self.composer.session == s.id
        } else {
            self.session_file.as_deref() == Some(s.path.as_str())
        }
    }

    fn matches_path(&self, path: &str) -> bool {
        self.sessions
            .iter()
            .find(|s| same_session_path(&s.path, path))
            .map_or_else(
                || {
                    self.session_file
                        .as_deref()
                        .is_some_and(|f| same_session_path(f, path))
                },
                |s| self.is_open(s),
            )
    }

    fn preparing_close(&self) -> bool {
        self.pending
            .values()
            .any(|p| matches!(p, Pending::Close(_)))
    }
    fn prepare_close(&mut self, action: CloseAction) -> std::io::Result<()> {
        if let Some(client) = &self.client {
            let id = client.send(
                "prepare_close",
                json!({"cancelRunning":action==CloseAction::Exit,"checkOnly":action==CloseAction::Check}),
            )?;
            self.pending.insert(id, Pending::Close(action));
        }
        Ok(())
    }
    pub fn changing_session(&self) -> bool {
        self.pending
            .values()
            .chain(self.queued_sends.iter().map(|(_, _, k)| k))
            .any(|k| {
                matches!(
                    k,
                    Pending::SessionChange
                        | Pending::Switch
                        | Pending::SessionDeleted(_)
                        | Pending::Edit
                        | Pending::Close(_)
                )
            })
    }
    pub fn can_submit(&self) -> bool {
        self.status == Status::Ready
            && self.composer.loading == 0
            && !self.stopping
            && !self.changing_session()
            && !self
                .pending
                .values()
                .any(|k| matches!(k, Pending::Submission(_)))
    }
}

impl DesktopApp {
    pub fn new(
        config_path: PathBuf,
        folder: Option<PathBuf>,
        gopi_args: Vec<String>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let (config, load_error) = match DesktopConfig::load(&config_path) {
            Ok(c) => (c, None),
            Err(e) => (
                DesktopConfig::default(),
                Some(format!("读取 {} 失败：{e}", config_path.display())),
            ),
        };
        let search = cx.new(|cx| InputState::new(window, cx).placeholder("搜索会话  Ctrl+K"));
        cx.subscribe(&search, |this, _, ev: &InputEvent, cx| {
            if matches!(ev, InputEvent::Change) {
                this.notify(Dirty::SIDEBAR, cx);
            }
        })
        .detach();
        let app = cx.weak_entity();
        window.on_window_should_close(cx, move |window, cx| {
            app.update(cx, |app, cx| app.request_exit(window.window_handle(), cx))
                .unwrap_or(true)
        });
        let app = cx.weak_entity();
        cx.intercept_keystrokes(move |ev, window, cx| {
            let dialog = window.has_active_dialog(cx);
            let handled = app.update(cx, |app, cx| {
                app.zoom_key(&ev.keystroke, cx)
                    || (!dialog && app.shortcut(&ev.keystroke, window, cx))
            });
            if handled.unwrap_or(false) {
                cx.stop_propagation();
            }
        })
        .detach();
        cx.observe_window_activation(window, |app, window, _| {
            app.window_active = window.is_window_active()
        })
        .detach();
        cx.observe_window_bounds(window, |app, window, cx| {
            let metrics = crate::display::Metrics::for_window(window);
            if app.metrics != metrics {
                app.metrics = metrics;
                app.apply_scale(cx);
            }
        })
        .detach();
        let base_font = gpui_kit::component::theme::Theme::global(cx).font_size;
        let handle = cx.entity();
        let sidebar_view = cx.new(|_| crate::ui::SidebarView::new(handle.clone()));
        let thread_view = cx.new(|_| crate::ui::ThreadView::new(handle.clone()));
        let composer_view = cx.new(|_| crate::ui::ComposerView::new(handle.clone()));
        let status_view = cx.new(|_| crate::ui::StatusBarView::new(handle));
        let mut app = DesktopApp {
            show_archived: false,
            base_font,
            metrics: crate::display::Metrics::for_window(window),
            zoom_wheel: Default::default(),
            window_active: window.is_window_active(),
            exiting: None,
            search,
            rename: None,
            feedback: None,
            feedback_timer: None,
            config_path,
            config_writer: Default::default(),
            config: DesktopConfig::default(),
            workspaces: Vec::new(),
            current: None,
            next_id: 1,
            gopi_args,
            menu: None,
            config_error: load_error,
            view: View::Chat,
            settings: Default::default(),
            sidebar_view,
            thread_view,
            composer_view,
            status_view,
            indicators: Default::default(),
        };
        for entry in config.workspaces.clone() {
            app.push_workspace(entry, cx);
        }
        app.config = config;
        app.apply_theme_pref(window, cx);
        cx.observe_window_appearance(window, |app, window, cx| {
            if app.theme_pref() == crate::theme::Preference::System {
                app.apply_theme_pref(window, cx);
            }
        })
        .detach();
        app.config.font_delta = app
            .config
            .font_delta
            .clamp(crate::display::ZOOM_MIN, crate::display::ZOOM_MAX);
        app.apply_scale(cx);
        let last = app.config.last.clone();
        let previous = last.and_then(|last| {
            let index = find_workspace(app.workspaces.iter().map(|w| &w.entry), &last.workspace)?;
            let w = &mut app.workspaces[index];
            if app.config.restore_last != Some(false) {
                w.navigation.restore(last.session);
            }
            Some(w.id)
        });
        if let Some(folder) = folder {
            app.open_folder(folder, cx);
        } else if let Some(id) = previous.or_else(|| app.workspaces.first().map(|w| w.id)) {
            app.select(id, cx);
        }
        if let Ok(tab) = std::env::var("GOPI_DESKTOP_SETTINGS") {
            app.settings.tab = crate::settings::Tab::from_name(&tab);
            app.open_settings(cx);
        }
        app.start_idle_timer(cx);
        app.start_draft_timer(cx);
        app
    }

    pub fn ensure_input(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(id) = self.current else { return };
        let can_focus =
            self.view == View::Chat && self.rename.is_none() && !window.has_active_dialog(cx);
        let Some(w) = self.ws_mut(id) else { return };
        if let Some((input, _)) = &w.input {
            let input = input.clone();
            let sync = std::mem::take(&mut w.sync_input);
            let focus = can_focus && std::mem::take(&mut w.focus_input);
            let text = sync.then(|| w.composer.draft().text.clone());
            let expanded = w.composer.expanded;
            let index = sync && w.composer.draft().text.contains('@');
            if let Some(text) = text {
                input.update(cx, |s, cx| {
                    s.set_value(text, window, cx);
                    s.set_auto_grow(1, if expanded { 100 } else { 8 }, cx);
                });
            }
            if focus {
                input.update(cx, |s, cx| s.focus(window, cx));
            }
            if index {
                self.index_files(id, cx);
            }
            return;
        }
        w.sync_input = false;
        let focus = can_focus && std::mem::take(&mut w.focus_input);
        let input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .default_value(w.composer.draft().text.clone())
                .auto_grow(1, 8)
                .submit_on_enter(true)
                .placeholder("给 goPi 发消息（Enter 发送，Shift+Enter 换行）")
        });
        let sub = cx.subscribe_in(
            &input,
            window,
            move |this: &mut Self, editor, ev: &InputEvent, window, cx| match ev {
                InputEvent::PressEnter {
                    secondary,
                    shift: false,
                } => {
                    if this.current == Some(id)
                        && this
                            .current_ws()
                            .and_then(|w| w.input.as_ref())
                            .is_some_and(|(input, _)| input == editor)
                        && !editor.read(cx).is_composing()
                    {
                        this.enter(*secondary, window, cx);
                    }
                }
                InputEvent::Change => {
                    if let Some(w) = this.ws_mut(id)
                        && w.input.as_ref().is_some_and(|(input, _)| input == editor)
                    {
                        let text = editor.read(cx).value().to_string();
                        if text != w.composer.draft().text {
                            w.composer.change().text = text;
                            w.composer.history_pos = None;
                        }
                        if !editor.read(cx).is_composing()
                            && crate::composer::token(
                                &w.composer.draft().text,
                                editor.read(cx).cursor(),
                            )
                            .is_some_and(|(_, t)| t.starts_with('@'))
                        {
                            this.index_files(id, cx);
                        }
                    }
                    this.notify(Dirty::COMPOSER, cx);
                }
                _ => {}
            },
        );
        let index = w.composer.draft().text.contains('@');
        if focus {
            input.update(cx, |s, cx| s.focus(window, cx));
        }
        w.input = Some((input, sub));
        if index {
            self.index_files(id, cx);
        }
    }

    fn push_workspace(&mut self, entry: WorkspaceEntry, cx: &Context<Self>) -> u64 {
        let id = self.next_id;
        self.next_id += 1;
        let ws = Workspace::new(id, entry, &self.config_path);
        ws.timeline.bind_scroll(cx.weak_entity());
        self.workspaces.push(ws);
        id
    }

    pub fn ws(&self, id: u64) -> Option<&Workspace> {
        self.workspaces.iter().find(|w| w.id == id)
    }

    pub(crate) fn ws_mut(&mut self, id: u64) -> Option<&mut Workspace> {
        self.workspaces.iter_mut().find(|w| w.id == id)
    }

    pub fn current_ws(&self) -> Option<&Workspace> {
        self.current.and_then(|id| self.ws(id))
    }

    pub(crate) fn leave_settings(&mut self) {
        self.view = View::Chat;
        self.settings.close_backend();
    }

    pub fn config_path(&self) -> &std::path::Path {
        &self.config_path
    }

    pub(crate) fn theme_pref(&self) -> crate::theme::Preference {
        crate::theme::Preference::from_stored(self.config.theme.as_deref())
    }

    /// Applies the stored theme choice, resolving "system" against the
    /// window's appearance.
    pub(crate) fn apply_theme_pref(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let dark = self.theme_pref().dark(window);
        if crate::theme::set(dark, Some(window), cx) {
            for w in &self.workspaces {
                w.timeline.forget_markdown();
            }
        }
        self.notify(Dirty::ALL, cx);
    }

    pub(crate) fn set_theme(
        &mut self,
        pref: crate::theme::Preference,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.config.theme = Some(pref.stored().to_owned());
        self.save_config();
        self.apply_theme_pref(window, cx);
    }

    pub(crate) fn save_config(&mut self) {
        self.config.workspaces = self.workspaces.iter().map(|w| w.entry.clone()).collect();
        // Keep the last confirmed location while a different session is loading.
        if self.current_ws().is_none_or(|w| w.opening_path().is_none()) {
            self.config.last = self.current_ws().map(|w| Last {
                workspace: w.entry.path.clone(),
                session: w.session_file.clone(),
            });
        }
        if self.config_error.is_some() {
            return;
        }
        self.config_writer.queue(&self.config);
    }

    pub(crate) fn persist_config(&mut self, closing: bool) {
        if let Err(e) = self.config_writer.save(&self.config_path, closing) {
            eprintln!("保存 {} 失败：{e}", self.config_path.display());
        }
    }

    pub fn submit(&mut self, follow_up: bool, window: &mut Window, cx: &mut Context<Self>) {
        if self.exiting.is_some() {
            return;
        }
        let Some(w) = self
            .current_ws()
            .filter(|w| w.can_submit() && w.input.is_some())
        else {
            return;
        };
        let id = w.id;
        let input = w.input().clone();
        if input.read(cx).is_composing() {
            return;
        }
        let Some(w) = self.ws_mut(id) else { return };
        let mut draft = std::mem::take(w.composer.change());
        draft.text = input.read(cx).value().to_string();
        if draft.empty() {
            return;
        }
        w.composer.history_pos = None;
        if w.composer.expanded {
            w.composer.expanded = false;
            input.update(cx, |s, cx| s.set_auto_grow(1, 8, cx));
        }
        let has_image = draft
            .files
            .iter()
            .any(|f| matches!(f, crate::composer::Attachment::Picture { .. }));
        // While the agent waits on a question, Enter answers it. Images cannot
        // be part of an answer, so a draft with images still steers.
        if !follow_up
            && !has_image
            && let Some(q) = w.view.question.as_ref()
        {
            let tool_call_id = q.tool_call_id.clone();
            let answer = draft.payload()["message"]
                .as_str()
                .unwrap_or_default()
                .to_owned();
            w.error = None;
            self.send(
                id,
                "answer",
                json!({ "toolCallId": tool_call_id, "answer": answer }),
                Pending::Plain,
            );
            input.update(cx, |s, cx| s.set_value("", window, cx));
            self.notify(Dirty::ALL, cx);
            return;
        }
        let running = w.view.running;
        let ty = match (running, follow_up) {
            (false, _) => "prompt",
            (true, false) => "steer",
            (true, true) => "follow_up",
        };
        w.error = None;
        self.send(id, ty, draft.payload(), Pending::Submission(draft));
        input.update(cx, |s, cx| s.set_value("", window, cx));
        if let Some(w) = self.ws(id) {
            w.timeline.list.set_follow_mode(FollowMode::Tail);
        }
        self.notify(Dirty::ALL, cx);
    }

    pub fn abort(&mut self) {
        if let Some(id) = self.current {
            if let Some(w) = self.ws_mut(id) {
                w.stopping = w.view.running;
            }
            self.send(id, "abort", Value::Null, Pending::Plain);
        }
    }

    /// Answers the pending ask_user question; None skips it.
    pub fn answer_question(&mut self, tool_call_id: &str, answer: Option<&str>) {
        if let Some(id) = self.current {
            let args = match answer {
                Some(text) => json!({ "toolCallId": tool_call_id, "answer": text }),
                None => json!({ "toolCallId": tool_call_id, "skip": true }),
            };
            self.send(id, "answer", args, Pending::Plain);
        }
    }

    pub fn approve(&mut self, tool_call_id: &str, decision: &str) {
        if let Some(id) = self.current {
            self.send(
                id,
                "approve",
                json!({ "toolCallId": tool_call_id, "decision": decision }),
                Pending::Plain,
            );
        }
    }

    pub fn set_model(&mut self, provider: &str, model: &str) {
        if let Some(id) = self.current {
            self.send(
                id,
                "set_model",
                json!({ "provider": provider, "modelId": model }),
                Pending::Plain,
            );
            self.send(id, "get_state", Value::Null, Pending::State);
        }
    }

    pub fn set_thinking(&mut self, level: &str) {
        if let Some(id) = self.current {
            self.send(
                id,
                "set_thinking_level",
                json!({ "level": level }),
                Pending::Plain,
            );
            self.send(id, "get_state", Value::Null, Pending::State);
        }
    }

    /// Shift+Tab toggles this session between asking and auto edit. It never
    /// turns on turbo, and from turbo it goes back to asking.
    pub fn cycle_approval(&mut self) {
        let Some(w) = self.current_ws() else { return };
        let next = match w.approval_mode.as_str() {
            "auto_edit" | "turbo" => "default",
            _ => "auto_edit",
        };
        self.set_session_approval(next);
    }

    pub fn set_session_approval(&mut self, mode: &str) {
        self.menu = None;
        let Some(w) = self
            .current_ws()
            .filter(|w| w.can_submit() && !w.view.running)
        else {
            return;
        };
        self.send(
            w.id,
            "set_session_approval",
            json!({"sessionId":w.composer.session,"mode":mode}),
            Pending::Approval,
        );
    }

    pub fn load_older_history(&mut self) {
        let Some(w) = self.current_ws() else { return };
        let id = w.id;
        let history = w.view.history_id;
        if !w.loading_page() && w.view.before > 0 {
            self.send(
                id,
                "history_page",
                json!({"historyId":history,"before":w.view.before}),
                Pending::Page,
            );
        }
    }

    pub fn load_detail(&mut self, index: u64) {
        let Some(w) = self.current_ws() else { return };
        if w.detail(index).is_some() || w.loading_detail(index) {
            return;
        }
        let id = w.id;
        let history = w.view.history_id;
        self.send(
            id,
            "history_detail",
            json!({"historyId":history,"index":index}),
            Pending::Detail(history, index),
        );
    }

    pub fn compact(&mut self) {
        self.menu = None;
        if let Some(id) = self.current {
            self.send(id, "compact", Value::Null, Pending::Plain);
        }
    }

    pub fn restore_text(&mut self, text: &str, window: &mut Window, cx: &mut Context<Self>) {
        let Some(w) = self.current_ws() else { return };
        let Some((input, _)) = w.input.as_ref() else {
            return;
        };
        let existing = input.read(cx).value().to_string();
        let text = if existing.is_empty() {
            text.to_owned()
        } else {
            format!("{existing}\n{text}")
        };
        if let Some(id) = self.current
            && let Some(w) = self.ws_mut(id)
        {
            w.composer.change().text = text;
        }
        self.sync_editor(window, cx);
    }

    pub fn toggle(&mut self, row: usize, key: &str, default: bool) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        w.timeline.anchor_fold(row);
        let next = !w.is_item_open(key, default);
        w.last_fold = Some((key.to_owned(), std::time::Instant::now()));
        w.fold_state.insert(key.to_string(), next);
    }

    pub fn toggle_tool(&mut self, row: usize, key: &str, default: bool, detail: Option<u64>) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        w.timeline.anchor_fold(row);
        let next = !w.is_item_open(key, default);
        w.last_fold = Some((key.to_owned(), std::time::Instant::now()));
        w.fold_state.insert(key.to_string(), next);
        if next && let Some(index) = detail {
            self.load_detail(index);
        }
    }

    pub fn set_folds(&mut self, row: usize, entries: Vec<(String, bool)>, details: Vec<u64>) {
        let Some(id) = self.current else { return };
        let Some(w) = self.ws_mut(id) else { return };
        w.timeline.anchor_fold(row);
        for (key, open) in entries {
            w.fold_state.insert(key, open);
        }
        for index in details.into_iter().rev().take(16) {
            self.load_detail(index);
        }
    }
}

impl DesktopApp {
    /// Invalidates only the selected window regions so local updates (streaming
    /// deltas, typing, popovers, sidebar filtering) do not re-render unaffected
    /// panes.
    pub(crate) fn notify(&self, dirty: Dirty, cx: &mut Context<Self>) {
        if dirty.contains(Dirty::CHROME) {
            cx.notify();
        }
        if dirty.contains(Dirty::SIDEBAR) {
            self.sidebar_view.update(cx, |_, cx| cx.notify());
        }
        if dirty.contains(Dirty::THREAD) {
            self.thread_view.update(cx, |_, cx| cx.notify());
        }
        if dirty.contains(Dirty::COMPOSER) {
            self.composer_view.update(cx, |_, cx| cx.notify());
        }
        if dirty.contains(Dirty::STATUS) {
            self.status_view.update(cx, |_, cx| cx.notify());
        }
    }

    pub fn flash(&mut self, text: &str, cx: &mut Context<Self>) {
        self.feedback = Some(text.to_owned());
        self.feedback_timer = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(2)).await;
            let _ = this.update(cx, |app, cx| {
                app.feedback = None;
                app.notify(Dirty::CHROME, cx);
            });
        }));
        self.notify(Dirty::CHROME, cx);
    }
}

impl DesktopApp {
    fn zoom_key(&mut self, key: &Keystroke, cx: &mut Context<Self>) -> bool {
        let m = &key.modifiers;
        if !m.control || m.alt || m.shift || m.platform {
            return false;
        }
        let delta = match key.key.as_str() {
            "0" => 0,
            "-" => self.config.font_delta - 1,
            "=" | "+" => self.config.font_delta + 1,
            _ => return false,
        };
        self.zoom_to(delta, cx);
        true
    }

    pub fn zoom_wheel(&mut self, lines: f32, cx: &mut Context<Self>) {
        let step = self.zoom_wheel.step(lines, std::time::Instant::now());
        if step != 0 {
            self.zoom_to(self.config.font_delta + step, cx);
        }
    }

    pub fn zoom_to(&mut self, delta: i8, cx: &mut Context<Self>) {
        let next = delta.clamp(crate::display::ZOOM_MIN, crate::display::ZOOM_MAX);
        if self.config.font_delta != next {
            self.config.font_delta = next;
            self.save_config();
            self.apply_scale(cx);
        }
        let root = f32::from(self.base_font) + self.metrics.extra;
        self.flash(&crate::display::zoom_label(root, next), cx);
    }

    fn apply_scale(&self, cx: &mut Context<Self>) {
        gpui_kit::component::theme::Theme::global_mut(cx).font_size =
            self.base_font + px(self.metrics.extra + self.config.font_delta as f32);
        for w in &self.workspaces {
            w.timeline.list.remeasure();
        }
        self.notify(Dirty::ALL, cx);
        cx.refresh_windows();
    }

    pub fn reorder(&mut self, id: u64, step: isize, cx: &mut Context<Self>) {
        let Some(i) = self.workspaces.iter().position(|w| w.id == id) else {
            return;
        };
        if let Some(j) = i
            .checked_add_signed(step)
            .filter(|&j| j < self.workspaces.len())
        {
            self.workspaces.swap(i, j);
            self.save_config();
            self.notify(Dirty::SIDEBAR, cx);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{CloseAction, Pending, Stats, Status, Workspace, WorkspaceEntry};
    fn workspace() -> Workspace {
        let dir = std::env::temp_dir();
        Workspace::new(1, WorkspaceEntry::new(dir.clone()), &dir.join("test.json"))
    }
    #[test]
    fn opening_waits_for_startup_and_idle_close() {
        let mut w = workspace();
        w.navigation.request("a".into());
        assert!(w.take_open().is_none());
        w.status = Status::Starting;
        assert!(w.take_open().is_none());
        w.status = Status::Ready;
        w.pending
            .insert("idle".into(), Pending::Close(CloseAction::Idle));
        assert!(w.take_open().is_none());
        w.pending.clear();
        assert_eq!(w.take_open().as_deref(), Some("a"));
    }
    #[test]
    fn rapid_clicks_only_open_last_target() {
        let mut w = workspace();
        w.status = Status::Ready;
        w.navigation.begin("a".into());
        w.pending.insert("switch".into(), Pending::Switch);
        w.navigation.request("b".into());
        assert!(w.take_open().is_none());
        w.navigation.request("c".into());
        w.pending.clear();
        assert_eq!(w.navigation.finish().as_deref(), Some("a"));
        w.session_file = Some("a".into());
        assert_eq!(w.take_open().as_deref(), Some("c"));
        w.navigation.request("a".into());
        assert!(w.take_open().is_none());
        assert!(w.opening_path().is_none());
    }
    use serde_json::json;

    #[test]
    fn retry_and_restart_preserve_only_the_most_recent_destination() {
        let mut w = workspace();
        w.status = Status::Ready;
        w.navigation = super::Navigation::Failed("a".into());
        assert_eq!(w.failed_open(), Some("a"));
        assert!(w.opening_path().is_none());
        w.navigation.request("a".into());
        assert!(w.failed_open().is_none());
        w.navigation
            .begin(w.navigation.queued().unwrap().to_owned());
        assert!(!w.show_open_hint());
        w.navigation.request("b".into());
        w.restore_target();
        assert_eq!(w.take_open().as_deref(), Some("b"));
        assert!(w.opening_path().is_none());
    }
    #[test]
    fn slow_open_is_only_reported_for_stalled_loads() {
        let mut w = workspace();
        w.status = Status::Ready;
        w.last_active = std::time::Instant::now() - std::time::Duration::from_secs(16);
        assert!(!w.slow_open());
        w.navigation.begin("b".into());
        if let super::Navigation::Loading { since, .. } = &mut w.navigation {
            *since = w.last_active;
        }
        w.pending.insert("switch".into(), Pending::Switch);
        assert!(w.show_open_hint());
        assert!(w.slow_open());
        w.view.running = true;
        assert!(!w.slow_open());
    }
    #[test]
    fn context_stats_belong_to_the_active_session() {
        let mut data = json!({"sessionId":"a","stats":{"sessionId":"a","contextTokens":25,"contextWindow":100,"reserveTokens":5}});
        let stats = Stats::from_state(&data).unwrap();
        assert_eq!(
            (
                stats.context_tokens,
                stats.context_window,
                stats.reserve_tokens
            ),
            (25, 100, 5)
        );
        data["sessionId"] = json!("b");
        assert!(Stats::from_state(&data).is_none());
        assert!(Stats::from_state(&json!({})).is_none());
    }
    #[test]
    fn new_session_cancels_queued_and_queues_behind_loading() {
        let mut w = workspace();
        w.status = Status::Ready;
        w.navigation.request("old.jsonl".into());
        w.navigation.request_new();
        assert!(w.opening_path().is_none());
        assert!(w.take_open_target().is_none());

        w.navigation.begin("slow.jsonl".into());
        w.pending.insert("sw".into(), Pending::Switch);
        w.navigation.request_new();
        assert!(w.opening_path().is_none());
        assert!(w.navigation.has_queued());
        w.pending.clear();
        assert_eq!(w.navigation.finish().as_deref(), Some("slow.jsonl"));
        assert_eq!(w.take_open_target(), Some(super::navigation::Target::New));

        w.navigation.queue_new();
        assert_eq!(w.take_open_target(), Some(super::navigation::Target::New));
    }
    #[test]
    fn detail_cache_keeps_multiple_entries_with_lru_cap() {
        let mut w = workspace();
        for i in 0..20 {
            w.store_detail(super::DetailEntry {
                index: i,
                text: format!("entry-{i}"),
                images: vec![],
            });
        }
        assert_eq!(w.details.len(), 16);
        assert!(w.detail(0).is_none());
        assert_eq!(w.detail(19).unwrap().text, "entry-19");
        assert_eq!(w.detail(4).unwrap().text, "entry-4");
    }
}
