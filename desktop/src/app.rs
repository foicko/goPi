use std::collections::{HashMap, HashSet};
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
    Switch(String),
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
        })
    }
}

pub struct Workspace {
    pub(crate) input: Option<(Entity<TextareaState>, Subscription)>,
    pub composer: Composer,
    pub timeline: crate::timeline::Timeline,
    pub stopping: bool,
    pub detail: Option<(u64, String, Vec<Arc<Image>>)>,

    pub id: u64,
    pub entry: WorkspaceEntry,
    pub status: Status,
    pub expanded: bool,
    client: Option<Arc<RpcClient>>,
    generation: u64,
    closing: bool,
    pending: HashMap<String, Pending>,
    pub view: SessionView,
    pub sessions: Vec<SessionInfo>,
    pub session_file: Option<String>,
    pub session_name: Option<String>,
    want_session: Option<String>,
    pub model_label: Option<String>,
    pub model_key: Option<(String, String)>,
    pub thinking: String,
    pub approval_mode: String,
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
    Model,
    Context,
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
    pub config: DesktopConfig,
    pub workspaces: Vec<Workspace>,
    pub current: Option<u64>,
    next_id: u64,
    gopi_args: Vec<String>,

    pub menu: Option<Menu>,
    pub expanded: HashSet<String>,
    pub config_error: Option<String>,
    pub view: View,
    pub settings: crate::settings::SettingsState,
}

pub fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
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
            timeline: Default::default(),
            stopping: false,
            composer: Composer::new(config, entry.path.clone()),
            detail: None,
            id,
            entry,
            status,
            expanded: false,
            client: None,
            generation: 0,
            closing: false,
            pending: HashMap::new(),
            view: SessionView::default(),
            sessions: Vec::new(),
            session_file: None,
            session_name: None,
            want_session: None,
            model_label: None,
            model_key: None,
            thinking: String::new(),
            approval_mode: String::new(),
            models: Vec::new(),
            stats: None,
            error: None,
            last_active: Instant::now(),
        }
    }
    pub fn opening_path(&self) -> Option<&str> {
        self.want_session.as_deref().or_else(|| {
            self.pending.values().find_map(|p| {
                if let Pending::Switch(path) = p {
                    Some(path.as_str())
                } else {
                    None
                }
            })
        })
    }
    pub fn slow_open(&self) -> bool {
        (self.status == Status::Starting
            || (self.status == Status::Ready
                && self
                    .pending
                    .values()
                    .any(|p| matches!(p, Pending::Switch(_)))))
            && !self.view.running
            && !self.preparing_close()
            && self.last_active.elapsed() >= Duration::from_secs(15)
    }
    pub fn listing(&self) -> bool {
        self.pending
            .values()
            .any(|p| matches!(p, Pending::ListSessions))
    }
    // The latest click wins while startup, idle shutdown or a previous switch is pending.
    fn take_open(&mut self) -> Option<String> {
        if self.status != Status::Ready || self.changing_session() {
            return None;
        }
        let path = self.want_session.take()?;
        if self.matches_path(&path) {
            return None;
        }
        if self.view.running {
            self.error = Some("这个工作区正在运行，等它结束或中断后再切换会话".into());
            return None;
        }
        Some(path)
    }

    pub fn phase(&self) -> Option<&'static str> {
        if self.stopping {
            return Some("正在停止");
        }
        if self.view.running {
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
        self.detail = None;
    }

    pub(crate) fn discovering(&self, editor: EntityId) -> bool {
        use crate::settings::SettingsReply;
        self.pending.values().any(|pending| {
            matches!(pending, Pending::Settings(SettingsReply::Discovered(id)) if *id == editor)
        })
    }

    pub fn has_process(&self) -> bool {
        self.client.is_some()
    }

    pub fn is_open(&self, s: &SessionInfo) -> bool {
        if !self.composer.session.is_empty() && !s.id.is_empty() {
            self.composer.session == s.id
        } else {
            self.session_file.as_deref() == Some(s.path.as_str())
        }
    }

    fn matches_path(&self, path: &str) -> bool {
        self.sessions.iter().find(|s| s.path == path).map_or_else(
            || self.session_file.as_deref() == Some(path),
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
        self.pending.values().any(|k| {
            matches!(
                k,
                Pending::SessionChange
                    | Pending::Switch(_)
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
        let search = cx.new(|cx| InputState::new(window, cx).placeholder("搜索会话标题"));
        cx.subscribe(&search, |_, _, ev: &InputEvent, cx| {
            if matches!(ev, InputEvent::Change) {
                cx.notify();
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
            config: DesktopConfig::default(),
            workspaces: Vec::new(),
            current: None,
            next_id: 1,
            gopi_args,
            menu: None,
            expanded: HashSet::new(),
            config_error: load_error,
            view: View::Chat,
            settings: Default::default(),
        };
        for entry in config.workspaces.clone() {
            app.push_workspace(entry);
        }
        app.config = config;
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
                w.want_session = last.session;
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
        let Some(w) = self.ws_mut(id) else { return };
        if w.input.is_some() {
            return;
        }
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
                        if !editor.read(cx).is_composing() && w.composer.draft().text.contains('@')
                        {
                            this.index_files(id, cx);
                        }
                    }
                    cx.notify();
                }
                _ => {}
            },
        );
        let index = w.composer.draft().text.contains('@');
        w.input = Some((input, sub));
        if index {
            self.index_files(id, cx);
        }
    }

    fn push_workspace(&mut self, entry: WorkspaceEntry) -> u64 {
        let id = self.next_id;
        self.next_id += 1;
        self.workspaces
            .push(Workspace::new(id, entry, &self.config_path));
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

    pub fn config_path(&self) -> &std::path::Path {
        &self.config_path
    }

    pub(crate) fn save_config(&mut self) {
        self.config.workspaces = self.workspaces.iter().map(|w| w.entry.clone()).collect();
        self.config.last = self.current_ws().map(|w| Last {
            workspace: w.entry.path.clone(),
            session: w
                .opening_path()
                .map(str::to_owned)
                .or_else(|| w.session_file.clone()),
        });
        if self.config_error.is_some() {
            return;
        }
        if let Err(e) = self.config.save(&self.config_path) {
            eprintln!("保存 {} 失败：{e}", self.config_path.display());
        }
    }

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

    fn close_failed(&mut self, id: u64, error: String, cx: &mut Context<Self>) {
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
        self.exiting = Some(window);
        self.advance_exit(CloseAction::Check, cx)
    }

    pub(crate) fn exiting(&self) -> bool {
        self.exiting.is_some()
    }

    fn advance_exit(&mut self, stage: CloseAction, cx: &mut Context<Self>) -> bool {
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

    fn finish_close(&mut self, id: u64, action: CloseAction, cx: &mut Context<Self>) {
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
                        || self.ws(id).is_some_and(|w| w.want_session.is_some()))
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
            w.want_session = w.session_file.clone();
            w.view = SessionView::default();
            w.timeline = Default::default();
            w.disconnect();
            w.flush_draft();
        }
    }

    fn start_idle_timer(&mut self, cx: &mut Context<Self>) {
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
            Pending::SessionChange
                | Pending::Switch(_)
                | Pending::Edit
                | Pending::SessionDeleted(_)
        ) && let Err(e) = w.composer.flush_before_close()
        {
            w.error = Some(format!("暂时不能切换会话：{e}"));
            return;
        }
        w.last_active = Instant::now();
        let Some(client) = w.client.clone() else {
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

    fn handle(&mut self, id: u64, generation: u64, rec: Incoming, cx: &mut Context<Self>) {
        let is_current = self.current == Some(id);
        let background = !self.window_active || !is_current || self.view != View::Chat;
        let Some(w) = self.ws_mut(id) else { return };
        if w.generation != generation || w.closing {
            return;
        }
        w.last_active = Instant::now();
        match rec {
            Incoming::Event(ev) => {
                let ty = ev["type"].as_str().unwrap_or("").to_string();
                let notify =
                    ty == "agent_settled" && background && w.view.task_started_at.is_some();
                w.view.apply(&ev, now_ms());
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
                w.timeline.event(&w.view, &ty);
                if matches!(ty.as_str(), "session_loaded" | "agent_settled") {
                    w.stopping = false;
                }
                match ty.as_str() {
                    "prompt_returned" => w.composer.recover(Draft::edited(&ev)),
                    "session_loaded" => {
                        w.detail = None;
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
                        w.input = None;
                        w.composer.paths = None;
                        w.session_file = file;
                        w.session_name = None;
                        w.stats = None;

                        let starting = w.status == Status::Starting;
                        w.status = Status::Ready;
                        let smoke_prompt =
                            starting && is_current && w.generation == 1 && w.want_session.is_none();
                        let switching = w.pending.values().any(|p| matches!(p, Pending::Switch(_)));
                        if !switching && !self.resume_open(id) {
                            self.refresh_loaded(id);
                        }
                        if starting && self.view == View::Settings && self.settings.data.is_none() {
                            self.load_settings();
                        }
                        if smoke_prompt && let Ok(text) = std::env::var("GOPI_DESKTOP_PROMPT") {
                            self.send(id, "prompt", json!({ "message": text }), Pending::Plain);
                        }
                        return;
                    }
                    "message_end"
                        if ev["message"]["role"] == "user" && w.session_file.is_none() =>
                    {
                        self.refresh(id, false);
                    }
                    "agent_settled" | "compaction_end" => self.refresh(id, false),
                    _ => {}
                }
            }
            Incoming::Response {
                id: cmd_id,
                command,
                success,
                data,
                error,
            } => {
                let kind = cmd_id
                    .and_then(|c| w.pending.remove(&c))
                    .unwrap_or(Pending::Plain);
                if let Pending::Switch(path) = kind {
                    if success && !w.matches_path(&path) {
                        w.want_session.get_or_insert(path);
                        w.status = Status::Failed(
                            "后端已确认切换，但没有收到对应的会话内容。请重启工作区重试。".into(),
                        );
                        return;
                    }
                    if !success {
                        w.error = Some(format!("打开会话失败：{}", error.unwrap_or_default()));
                    }
                    if !self.resume_open(id) {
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
                                    let _ =
                                        window.update(cx, |_, window, _| window.remove_window());
                                });
                            }
                        }
                    } else {
                        self.close_failed(id, error.unwrap_or_default(), cx);
                    }
                    if action == CloseAction::Idle && self.exiting.is_none() {
                        self.resume_open(id);
                    }
                    return;
                }
                if let Pending::Settings(reply) = kind {
                    self.on_settings_reply(reply, success, data, error);
                    return;
                }
                if !success {
                    if let Pending::Submission(text) = kind {
                        w.composer.recover(text);
                    }
                    w.error = Some(format!("{command}：{}", error.unwrap_or_default()));
                    self.resume_open(id);
                    return;
                }
                match kind {
                    Pending::Renamed => self.refresh(id, false),
                    Pending::Archived(archived) => {
                        self.show_archived = false;
                        self.refresh(id, false);
                        self.flash(
                            if archived {
                                "已归档，可在侧栏「归档」中恢复"
                            } else {
                                "已恢复会话"
                            },
                            cx,
                        );
                    }
                    Pending::Export(filename) => {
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
                                            w.error =
                                                Some(format!("导出失败，请选择新文件名。{e}"));
                                        }
                                    }
                                }
                                cx.notify();
                            });
                        })
                        .detach();
                    }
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
                    Pending::State => {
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
                        w.approval_mode = data["approvalMode"].as_str().unwrap_or_default().into();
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
                    Pending::Models => {
                        w.models = data["models"]
                            .as_array()
                            .into_iter()
                            .flatten()
                            .map(|m| ModelInfo {
                                provider: m["provider"].as_str().unwrap_or_default().into(),
                                provider_name: m["providerName"]
                                    .as_str()
                                    .unwrap_or_default()
                                    .into(),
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
                        w.input = None;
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
                    Pending::Approval => self.refresh_preferences(false),
                    Pending::Submission(_) => {}
                    Pending::Page => {
                        let old = w.view.items.len();
                        w.view.prepend(&data);
                        w.timeline.prepend(&w.view, w.view.items.len() - old);
                    }
                    Pending::Detail(history, index) => {
                        if w.view.history_id == history {
                            use base64::Engine as _;
                            let mut images = Vec::new();
                            for c in data["content"].as_array().into_iter().flatten() {
                                if let (Some(format), Some(encoded)) = (
                                    c["mimeType"].as_str().and_then(ImageFormat::from_mime_type),
                                    c["data"].as_str(),
                                ) && let Ok(bytes) =
                                    base64::engine::general_purpose::STANDARD.decode(encoded)
                                {
                                    images.push(Arc::new(Image::from_bytes(format, bytes)));
                                }
                            }
                            w.timeline.list.remeasure();
                            w.detail =
                                Some((index, crate::state::text_of(&data["content"]), images));
                        }
                    }
                    Pending::Plain
                    | Pending::Switch(_)
                    | Pending::SessionChange
                    | Pending::Settings(_)
                    | Pending::Close(_) => {}
                }
            }
            Incoming::Closed => {
                w.want_session = w
                    .opening_path()
                    .map(str::to_owned)
                    .or_else(|| w.session_file.clone());
                w.client = None;
                w.disconnect();
                w.view.disconnected(now_ms());
                w.timeline.event(&w.view, "agent_settled");
                w.stopping = false;
                if w.status != Status::Missing {
                    w.status = Status::Failed("gopi 意外退出".into());
                }
                self.exiting = None;
            }
        }
        self.resume_open(id);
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

    fn refresh(&mut self, id: u64, models: bool) {
        self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
        self.refresh_state(id, models);
    }

    fn refresh_state(&mut self, id: u64, models: bool) {
        self.send(id, "get_state", Value::Null, Pending::State);
        if models {
            self.send(id, "get_available_models", Value::Null, Pending::Models);
        }
    }

    fn refresh_loaded(&mut self, id: u64) {
        self.refresh(id, true);
        self.send(id, "get_commands", Value::Null, Pending::Commands);
    }

    fn resume_open(&mut self, id: u64) -> bool {
        if self.exiting.is_some() {
            return false;
        }
        let Some(path) = self.ws_mut(id).and_then(Workspace::take_open) else {
            return false;
        };
        self.send(
            id,
            "switch_session",
            json!({"sessionPath":path}),
            Pending::Switch(path),
        );
        self.ws(id).is_some_and(|w| w.opening_path().is_some())
    }

    pub fn select(&mut self, id: u64, cx: &mut Context<Self>) {
        self.rename = None;
        self.current = Some(id);
        self.view = View::Chat;
        self.menu = None;
        if let Some(w) = self.ws_mut(id) {
            w.expanded = true;
        }
        self.start(id, cx);
        if !self.resume_open(id)
            && self
                .ws(id)
                .is_some_and(|w| w.status == Status::Ready && !w.changing_session())
        {
            self.send(id, "get_state", Value::Null, Pending::State);
        }

        self.save_config();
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

    pub fn open_session(&mut self, id: u64, path: String, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id) {
            w.want_session = Some(path);
        }
        self.select(id, cx);
    }

    pub fn new_session(&mut self, id: u64, cx: &mut Context<Self>) {
        self.show_archived = false;
        self.select(id, cx);
        let Some(w) = self.ws_mut(id) else { return };
        if w.view.running {
            w.error = Some("请结束或停止运行，再新建会话。".into());
            return;
        }
        w.expanded = true;
        w.want_session = None;
        if w.has_process() {
            self.send(id, "new_session", Value::Null, Pending::SessionChange);
        }
    }

    pub fn delete_session(&mut self, id: u64, session_id: &str, cx: &mut Context<Self>) {
        self.select(id, cx);
        let Some(w) = self.ws_mut(id) else { return };
        if w.sessions
            .iter()
            .any(|s| s.id == session_id && w.want_session.as_deref() == Some(s.path.as_str()))
        {
            w.want_session = None;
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
            w.want_session = w
                .opening_path()
                .map(str::to_owned)
                .or_else(|| w.session_file.clone());
        }
        self.start(id, cx);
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
        cx.notify();
    }

    pub fn abort(&mut self) {
        if let Some(id) = self.current {
            if let Some(w) = self.ws_mut(id) {
                w.stopping = w.view.running;
            }
            self.send(id, "abort", Value::Null, Pending::Plain);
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

    pub fn toggle_approval_mode(&mut self) {
        let Some(id) = self.current else { return };
        let next = if self.ws(id).is_some_and(|w| w.approval_mode == "turbo") {
            "default"
        } else {
            "turbo"
        };
        self.send(
            id,
            "set_approval_mode",
            json!({ "mode": next }),
            Pending::Approval,
        );
    }

    pub fn history(&mut self, index: Option<u64>) {
        let Some(w) = self.current_ws() else { return };
        let id = w.id;
        let history = w.view.history_id;
        if let Some(index) = index {
            if w.pending
                .values()
                .any(|kind| matches!(kind, Pending::Detail(..)))
            {
                return;
            }
            self.send(
                id,
                "history_detail",
                json!({"historyId":history,"index":index}),
                Pending::Detail(history, index),
            );
        } else if !w.loading_page() && w.view.before > 0 {
            self.send(
                id,
                "history_page",
                json!({"historyId":history,"before":w.view.before}),
                Pending::Page,
            );
        }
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

    pub fn toggle(&mut self, key: &str) {
        if let Some(w) = self.current_ws() {
            w.timeline.list.remeasure();
        }
        if !self.expanded.remove(key) {
            self.expanded.insert(key.to_string());
        }
    }
}

impl DesktopApp {
    pub fn flash(&mut self, text: &str, cx: &mut Context<Self>) {
        self.feedback = Some(text.to_owned());
        self.feedback_timer = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(2)).await;
            let _ = this.update(cx, |app, cx| {
                app.feedback = None;
                cx.notify();
            });
        }));
        cx.notify();
    }

    pub fn session_action(
        &mut self,
        id: u64,
        path: &str,
        name: Option<String>,
        cx: &mut Context<Self>,
    ) {
        if self.current != Some(id)
            || !self
                .ws(id)
                .is_some_and(|w| w.can_submit() && !w.view.running && w.matches_path(path))
        {
            self.flash("会话已切换或正在运行，请重试", cx);
            return;
        }
        if let Some(name) = name {
            if name.trim().is_empty() {
                self.flash("会话名称不能为空", cx);
                return;
            }
            self.send(
                id,
                "set_session_name",
                json!({"name":name.trim()}),
                Pending::Renamed,
            );
            self.rename = None;
        } else {
            let title = self
                .ws(id)
                .and_then(|w| w.sessions.iter().find(|s| s.path == path))
                .map_or("goPi", |s| s.title.as_str());
            self.send(
                id,
                "export_markdown",
                Value::Null,
                Pending::Export(crate::display::export_name(title)),
            );
        }
        cx.notify();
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
        cx.notify();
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
            cx.notify();
        }
    }
    pub fn archive(&mut self, id: u64, sid: &str, archived: bool, cx: &mut Context<Self>) {
        if !self.current_ws().is_some_and(|w| {
            w.id == id && w.can_submit() && !w.view.running && w.composer.session == sid
        }) {
            self.flash("会话已切换或正在运行，请重试", cx);
            return;
        }
        self.send(
            id,
            "set_session_archived",
            json!({"sessionId":sid,"archived":archived}),
            Pending::Archived(archived),
        );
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
        w.want_session = Some("a".into());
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
        w.pending
            .insert("switch".into(), Pending::Switch("a".into()));
        w.want_session = Some("b".into());
        assert!(w.take_open().is_none());
        w.want_session = Some("c".into());
        w.pending.clear();
        w.session_file = Some("a".into());
        assert_eq!(w.take_open().as_deref(), Some("c"));
        w.want_session = Some("a".into());
        assert!(w.take_open().is_none());
        assert!(w.opening_path().is_none());
    }
    use serde_json::json;

    #[test]
    fn slow_open_is_only_reported_for_stalled_loads() {
        let mut w = workspace();
        w.status = Status::Ready;
        w.last_active = std::time::Instant::now() - std::time::Duration::from_secs(16);
        assert!(!w.slow_open());
        w.pending
            .insert("switch".into(), Pending::Switch("b".into()));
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
}
