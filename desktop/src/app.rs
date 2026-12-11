//! 桌面端的应用状态：工作区列表、每个工作区的 gopi 子进程、当前视图。渲染在 ui.rs。
//!
//! 数据流（docs/desktop-prototype.md 第 2、4 节）：
//!
//! ```text
//! 用户操作 ──send(命令)──▶ RpcClient.stdin ──▶ gopi -rpc -cwd <文件夹>
//!                                                    │ stdout（回应 + 事件）
//! 界面 ◀── cx.notify() ◀── handle(记录) ◀── 通道 ◀── 读线程
//! ```
//!
//! - 每个工作区一个 `Workspace`，有自己的子进程、会话列表和 `SessionView`；不同工作区互不影响，可以同时运行。
//! - 事件合批：通道里攒了多少记录就一次处理多少，最后只 `cx.notify()` 一次，流式输出时每帧最多重绘一次。
//! - 回应按 id 对应：发命令时记下"回来后做什么"（`Pending`），回应到了按它更新状态。
//! - 按需启动、空闲关闭：只启动用到的工作区；不是当前工作区、没在运行、空闲超过 desktop.json 的
//!   `idle_minutes`（默认 10 分钟，再用时重启约 80 ms）的进程关掉。
//! - 设置页（settings.rs）的命令也走某个工作区的 gopi 进程：设置是所有工作区共用的 settings.json。

use std::collections::{HashMap, HashSet};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use futures::StreamExt;
use gpui_kit::component::input::{InputEvent, TextareaState};
use gpui_kit::*;
use serde_json::{Value, json};

use crate::rpc::{Incoming, RpcClient, gopi_bin};
use crate::state::SessionView;
use crate::workspaces::{DesktopConfig, Last, WorkspaceEntry, find_workspace};

#[derive(Clone, Debug, PartialEq)]
pub enum Status {
    /// 没有子进程（还没用过，或空闲关掉了）。
    Stopped,
    /// 已启动，还没收到第一条记录 `session_loaded`。
    Starting,
    Ready,
    /// 文件夹不见了：标灰，可以移除。
    Missing,
    /// 子进程意外退出或启动失败。
    Failed(String),
}

/// 回应到了以后要做的事。
#[derive(Clone, Debug)]
pub(crate) enum Pending {
    ListSessions,
    State,
    Stats,
    Models,
    SessionChange,
    SessionDeleted,
    /// 只看成功与否，失败就显示错误。
    Plain,
    /// 设置页的命令：回应交给 settings.rs（不显示在工作区的错误条上）。
    Settings(crate::settings::SettingsReply),
}

#[derive(Clone, Debug)]
pub struct SessionInfo {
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

pub struct Workspace {
    /// 进程内唯一的编号：工作区在列表里的位置会变，读通道的任务靠它找回自己的工作区。
    pub id: u64,
    pub entry: WorkspaceEntry,
    pub status: Status,
    pub expanded: bool,
    client: Option<Arc<RpcClient>>,
    /// 每次启动加一：旧进程的通道里迟到的记录不会写进新进程的状态。
    generation: u64,
    /// 主动关掉的（空闲关闭、移除），它的退出不算失败。
    closing: bool,
    pending: HashMap<String, Pending>,
    pub view: SessionView,
    pub sessions: Vec<SessionInfo>,
    /// 当前会话的文件（get_state 的 sessionFile；新会话发第一条消息前没有）。
    pub session_file: Option<String>,
    pub session_name: Option<String>,
    /// 启动后要切到的会话（上次打开的）。
    want_session: Option<String>,
    pub model_label: Option<String>,
    pub model_key: Option<(String, String)>,
    pub thinking: String,
    /// 审批模式：default / turbo（get_state 的 approvalMode）。
    pub approval_mode: String,
    pub models: Vec<ModelInfo>,
    pub stats: Option<Stats>,
    pub error: Option<String>,
    last_active: Instant,
}

/// 主区域显示什么。
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum View {
    Chat,
    Settings,
}

/// 输入栏底部打开的菜单。
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Menu {
    Model,
    Context,
}

pub struct DesktopApp {
    config_path: PathBuf,
    pub config: DesktopConfig,
    pub workspaces: Vec<Workspace>,
    /// 当前工作区的 id。
    pub current: Option<u64>,
    next_id: u64,
    /// 传给每个 gopi 的额外参数（桌面端自己的命令行参数原样转过去，例如 `-demo`）。
    gopi_args: Vec<String>,
    pub input: Entity<TextareaState>,
    pub scroll: ScrollHandle,
    pub menu: Option<Menu>,
    /// 展开了的工具卡片和思考块（按 id），界面状态，不属于事件。
    pub expanded: HashSet<String>,
    /// 读 desktop.json 出错时的说明（显示在侧栏，不覆盖用户的文件）。
    pub config_error: Option<String>,
    pub view: View,
    pub settings: crate::settings::SettingsState,
    _subscriptions: Vec<Subscription>,
}

pub fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

impl Workspace {
    /// 子进程在不在。
    pub fn has_process(&self) -> bool {
        self.client.is_some()
    }

    pub fn can_submit(&self) -> bool {
        self.status == Status::Ready
            && !self
                .pending
                .values()
                .any(|kind| matches!(kind, Pending::SessionChange | Pending::SessionDeleted))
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
        let input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(1, 8)
                .submit_on_enter(true)
                .placeholder("给 goPi 发消息（Enter 发送，Shift+Enter 换行）")
        });
        let sub = cx.subscribe_in(
            &input,
            window,
            |this: &mut Self, _, ev: &InputEvent, window, cx| match ev {
                InputEvent::PressEnter {
                    secondary,
                    shift: false,
                } => {
                    this.submit(*secondary, window, cx);
                }
                InputEvent::Change => cx.notify(),
                _ => {}
            },
        );
        let mut app = DesktopApp {
            config_path,
            config: DesktopConfig::default(),
            workspaces: Vec::new(),
            current: None,
            next_id: 1,
            gopi_args,
            input,
            scroll: ScrollHandle::new(),
            menu: None,
            expanded: HashSet::new(),
            config_error: load_error,
            view: View::Chat,
            settings: Default::default(),
            _subscriptions: vec![sub],
        };
        for entry in config.workspaces.clone() {
            app.push_workspace(entry);
        }
        app.config = config;
        // 启动时只拉起上次用的工作区（没有记录就用第一个），并回到上次的会话。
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
        // 冒烟测试：GOPI_DESKTOP_SETTINGS=providers|chat|workspaces|general 启动后直接打开设置页的那一页。
        if let Ok(tab) = std::env::var("GOPI_DESKTOP_SETTINGS") {
            app.settings.tab = crate::settings::Tab::from_name(&tab);
            app.open_settings(cx);
        }
        app.start_idle_timer(cx);
        app
    }

    fn push_workspace(&mut self, entry: WorkspaceEntry) -> u64 {
        let id = self.next_id;
        self.next_id += 1;
        let status = if entry.path.is_dir() {
            Status::Stopped
        } else {
            Status::Missing
        };
        self.workspaces.push(Workspace {
            id,
            entry,
            status,
            expanded: true,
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
        });
        id
    }

    pub fn ws(&self, id: u64) -> Option<&Workspace> {
        self.workspaces.iter().find(|w| w.id == id)
    }

    fn ws_mut(&mut self, id: u64) -> Option<&mut Workspace> {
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
            session: w.session_file.clone().or_else(|| w.want_session.clone()),
        });
        if self.config_error.is_some() {
            return; // 读坏了的文件不要用空配置覆盖掉
        }
        if let Err(e) = self.config.save(&self.config_path) {
            eprintln!("保存 {} 失败：{e}", self.config_path.display());
        }
    }

    // ---- 子进程 ----

    /// 启动工作区的 gopi 子进程，并开一个任务把它的记录合批送进 `handle`。
    pub(crate) fn start(&mut self, id: u64, cx: &mut Context<Self>) {
        let args: Vec<String> = self.gopi_args.clone();
        let Some(w) = self.ws_mut(id) else { return };
        if w.client.is_some() || w.status == Status::Missing {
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
        w.pending.clear();
        w.last_active = Instant::now();
        let generation = w.generation;
        cx.spawn(async move |this, cx| {
            while let Some(first) = rx.next().await {
                // 合批：把此刻通道里已有的记录一起取出来。
                let mut batch = vec![first];
                while let Ok(rec) = rx.try_recv() {
                    batch.push(rec);
                }
                let alive = this.update(cx, |app, cx| {
                    for rec in batch {
                        app.handle(id, generation, rec, cx);
                    }
                    cx.notify();
                });
                if alive.is_err() {
                    break; // 窗口关了
                }
            }
        })
        .detach();
    }

    /// 主动关掉子进程（关 stdin，gopi 收尾后自己退出）。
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
            w.pending.clear();
        }
    }

    /// 每分钟检查一次，关掉空闲的子进程。
    fn start_idle_timer(&mut self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor()
                    .timer(Duration::from_secs(60))
                    .await;
                let alive = this.update(cx, |app, cx| {
                    let Some(limit) = app.config.idle_limit() else {
                        return;
                    };
                    let idle: Vec<u64> = app
                        .workspaces
                        .iter()
                        .filter(|w| {
                            Some(w.id) != app.current
                                && w.client.is_some()
                                && !w.view.running
                                && w.last_active.elapsed() > limit
                        })
                        .map(|w| w.id)
                        .collect();
                    for id in idle {
                        app.stop(id);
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

    /// 给工作区的子进程发命令；没有进程或写失败时把错误显示在界面上。
    pub(crate) fn send(&mut self, id: u64, ty: &str, fields: Value, kind: Pending) {
        let Some(w) = self.ws_mut(id) else { return };
        w.last_active = Instant::now();
        let Some(client) = w.client.clone() else {
            w.error = Some("gopi 没有在运行".into());
            return;
        };
        match client.send(ty, fields) {
            Ok(cmd_id) => {
                w.pending.insert(cmd_id, kind);
            }
            Err(e) => w.error = Some(format!("{ty}：{e}")),
        }
    }

    /// 处理子进程的一条记录。
    fn handle(&mut self, id: u64, generation: u64, rec: Incoming, cx: &mut Context<Self>) {
        let is_current = self.current == Some(id);
        let Some(w) = self.ws_mut(id) else { return };
        if w.generation != generation {
            return; // 旧进程的迟到记录
        }
        w.last_active = Instant::now();
        match rec {
            Incoming::Event(ev) => {
                let ty = ev["type"].as_str().unwrap_or("").to_string();
                let at_bottom = is_current && self.near_bottom();
                let Some(w) = self.ws_mut(id) else { return };
                w.view.apply(&ev, now_ms());
                match ty.as_str() {
                    "session_loaded" => {
                        let starting = w.status == Status::Starting;
                        w.status = Status::Ready;
                        w.error = None;
                        let smoke_prompt =
                            starting && is_current && w.generation == 1 && w.want_session.is_none();
                        if let Some(path) = w.want_session.take() {
                            self.send(
                                id,
                                "switch_session",
                                json!({ "sessionPath": path }),
                                Pending::SessionChange,
                            );
                        }
                        self.refresh(id, true);
                        // 设置页开着却还没读到设置（打开时没有就绪的进程）：现在读。
                        if starting && self.view == View::Settings && self.settings.data.is_none() {
                            self.load_settings();
                        }
                        if smoke_prompt {
                            if let Ok(text) = std::env::var("GOPI_DESKTOP_PROMPT") {
                                self.send(id, "prompt", json!({ "message": text }), Pending::Plain);
                            }
                        }
                        if is_current {
                            self.scroll.scroll_to_bottom();
                        }
                        return;
                    }
                    "agent_settled" | "compaction_end" => self.refresh(id, false),
                    _ => {}
                }
                if at_bottom {
                    self.scroll.scroll_to_bottom();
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
                if let Pending::Settings(reply) = kind {
                    self.on_settings_reply(reply, success, data, error);
                    return;
                }
                if !success {
                    w.error = Some(format!("{command}：{}", error.unwrap_or_default()));
                    return;
                }
                match kind {
                    Pending::ListSessions => {
                        w.sessions = data["sessions"]
                            .as_array()
                            .into_iter()
                            .flatten()
                            .filter(|s| !s["archived"].as_bool().unwrap_or(false))
                            .map(|s| SessionInfo {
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
                        w.session_file = data["sessionFile"]
                            .as_str()
                            .filter(|s| !s.is_empty())
                            .map(str::to_string);
                        w.session_name = data["sessionName"].as_str().map(str::to_string);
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
                    Pending::Stats => {
                        w.stats = Some(Stats {
                            context_tokens: data["contextTokens"].as_u64().unwrap_or(0),
                            context_window: data["contextWindow"].as_u64().unwrap_or(0),
                            reserve_tokens: data["reserveTokens"].as_u64().unwrap_or(0),
                        });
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
                    Pending::SessionDeleted => self.refresh(id, false),
                    Pending::Plain | Pending::SessionChange | Pending::Settings(_) => {}
                }
            }
            Incoming::Closed => {
                let expected = w.closing;
                w.client = None;
                w.pending.clear();
                w.view.running = false;
                if !expected && w.status != Status::Missing {
                    w.status = Status::Failed("gopi 意外退出".into());
                }
            }
        }
        let _ = cx;
    }

    /// 重新取侧栏和输入栏底部要的信息：会话列表、模型、上下文用量；`models` 为真时也取模型列表。
    pub(crate) fn refresh(&mut self, id: u64, models: bool) {
        self.send(id, "list_sessions", Value::Null, Pending::ListSessions);
        self.send(id, "get_state", Value::Null, Pending::State);
        self.send(id, "get_session_stats", Value::Null, Pending::Stats);
        if models {
            self.send(id, "get_available_models", Value::Null, Pending::Models);
        }
    }

    fn near_bottom(&self) -> bool {
        let off = self.scroll.offset().y;
        let max = self.scroll.max_offset().y;
        // offset 是负数（向上滚了多少）；离底部 80px 以内算"在底部"，新内容来了就跟着滚。
        max - (-off) < px(80.)
    }

    // ---- 用户操作 ----

    /// 选中一个工作区（必要时启动它的子进程）。
    pub fn select(&mut self, id: u64, cx: &mut Context<Self>) {
        self.current = Some(id);
        self.view = View::Chat;
        self.menu = None;
        self.start(id, cx);
        self.scroll.scroll_to_bottom();
        self.save_config();
    }

    pub fn toggle_expanded(&mut self, id: u64) {
        if let Some(w) = self.ws_mut(id) {
            w.expanded = !w.expanded;
        }
    }

    /// 在工作区里打开一个会话。运行中不能换（RPC 的 switch_session 也会拒绝）。
    pub fn open_session(&mut self, id: u64, path: String, cx: &mut Context<Self>) {
        if self.ws(id).is_some_and(|w| w.status != Status::Ready) {
            if let Some(w) = self.ws_mut(id) {
                w.want_session = Some(path);
            }
            self.select(id, cx);
            return;
        }
        self.select(id, cx);
        let Some(w) = self.ws_mut(id) else { return };
        if w.session_file.as_deref() == Some(path.as_str()) && w.can_submit() {
            return;
        }
        if w.view.running {
            w.error = Some("这个工作区正在运行，等它结束或中断后再切换会话".into());
            return;
        }
        self.send(
            id,
            "switch_session",
            json!({ "sessionPath": path }),
            Pending::SessionChange,
        );
    }

    pub fn new_session(&mut self, id: u64, cx: &mut Context<Self>) {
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
                Pending::SessionDeleted,
            );
        }
    }

    /// 系统的文件夹选择框；选中的加进工作区列表并切过去。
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

    /// 从列表移除工作区（不删文件）。运行中的先中断：关 stdin 时 gopi 会中断并写完会话文件。
    pub fn remove_workspace(&mut self, id: u64, cx: &mut Context<Self>) {
        self.stop(id);
        self.workspaces.retain(|w| w.id != id);
        if self.current == Some(id) {
            self.current = self.workspaces.first().map(|w| w.id);
            self.menu = None;
            if let Some(next) = self.current {
                self.start(next, cx);
                self.scroll.scroll_to_bottom();
            }
        }
        self.save_config();
    }

    /// 重启失败的子进程。
    pub fn restart(&mut self, id: u64, cx: &mut Context<Self>) {
        if let Some(w) = self.ws_mut(id) {
            w.client = None;
            w.status = if w.entry.path.is_dir() {
                Status::Stopped
            } else {
                Status::Missing
            };
            w.want_session = w.session_file.clone();
        }
        self.start(id, cx);
    }

    /// Enter：空闲时发送；运行中插话（Ctrl+Enter 追加）。
    pub fn submit(&mut self, follow_up: bool, window: &mut Window, cx: &mut Context<Self>) {
        let Some(w) = self.current_ws().filter(|w| w.can_submit()) else {
            return;
        };
        let id = w.id;
        let text = self.input.read(cx).value().trim().to_string();
        if text.is_empty() {
            return;
        }
        let running = w.view.running;
        let ty = match (running, follow_up) {
            (false, _) => "prompt",
            (true, false) => "steer",
            (true, true) => "follow_up",
        };
        if let Some(w) = self.ws_mut(id) {
            w.error = None;
        }
        self.send(id, ty, json!({ "message": text }), Pending::Plain);
        self.input.update(cx, |s, cx| s.set_value("", window, cx));
        self.scroll.scroll_to_bottom();
        cx.notify();
    }

    pub fn abort(&mut self) {
        if let Some(id) = self.current {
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
            self.send(id, "get_session_stats", Value::Null, Pending::Stats);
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

    /// 在"默认审批"和 Turbo 之间切换（写进 settings.json，所有工作区共用；下一个工具调用就生效）。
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
            Pending::Plain,
        );
        self.send(id, "get_state", Value::Null, Pending::State);
    }

    pub fn compact(&mut self) {
        self.menu = None;
        if let Some(id) = self.current {
            self.send(id, "compact", Value::Null, Pending::Plain);
        }
    }

    /// 放回输入框：没送出去的排队消息。
    pub fn restore_text(&mut self, text: &str, window: &mut Window, cx: &mut Context<Self>) {
        let text = text.to_string();
        self.input.update(cx, |s, cx| s.set_value(text, window, cx));
    }

    pub fn toggle(&mut self, key: &str) {
        if !self.expanded.remove(key) {
            self.expanded.insert(key.to_string());
        }
    }
}
