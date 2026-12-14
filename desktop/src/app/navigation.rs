use super::*;
impl DesktopApp {
    pub(super) fn resume_open(&mut self, id: u64) -> bool {
        if self.exiting.is_some() {
            return false;
        }
        let Some(w) = self.ws_mut(id) else {
            return false;
        };
        let Some(path) = w.take_open() else {
            return false;
        };

        w.error = None;
        self.send(
            id,
            "switch_session",
            json!({"sessionPath":path}),
            Pending::Switch,
        );
        let Some(w) = self.ws_mut(id) else {
            return false;
        };
        if w.pending.values().any(|p| matches!(p, Pending::Switch)) {
            w.navigation.begin(path);
            true
        } else {
            w.navigation = Navigation::Failed(path);
            false
        }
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
        if self.ws(id).is_some_and(|w| w.opening_path().is_some()) {
            cx.spawn(async move |this, cx| {
                cx.background_executor().timer(navigation::HINT_DELAY).await;
                let _ = this.update(cx, |app, cx| {
                    if app.current == Some(id)
                        && app.ws(id).is_some_and(|w| w.opening_path().is_some())
                    {
                        cx.notify();
                    }
                });
            })
            .detach();
        }
        self.save_config();
    }
}

pub(super) const HINT_DELAY: Duration = Duration::from_millis(200);

#[derive(Default)]
pub(super) enum Navigation {
    #[default]
    Idle,
    Queued(String),
    Loading {
        path: String,
        next: Option<String>,
        since: Instant,
    },
    Failed(String),
}

impl Navigation {
    pub(super) fn request(&mut self, path: String) {
        if let Self::Loading { next, .. } = self {
            *next = Some(path)
        } else {
            *self = Self::Queued(path)
        }
    }
    pub(super) fn restore(&mut self, path: Option<String>) {
        *self = path.map(Self::Queued).unwrap_or_default();
    }
    pub(super) fn queued(&self) -> Option<&str> {
        match self {
            Self::Queued(path) => Some(path),
            Self::Loading { next, .. } => next.as_deref(),
            _ => None,
        }
    }
    pub(super) fn cancel_queued(&mut self) {
        match self {
            Self::Queued(_) => *self = Self::Idle,
            Self::Loading { next, .. } => *next = None,
            _ => {}
        }
    }
    fn take_queued(&mut self) -> Option<String> {
        if !matches!(self, Self::Queued(_)) {
            return None;
        }
        match std::mem::take(self) {
            Self::Queued(p) => Some(p),
            _ => None,
        }
    }
    pub(super) fn loading(&self) -> bool {
        matches!(self, Self::Loading { .. })
    }
    pub(super) fn begin(&mut self, path: String) {
        *self = Self::Loading {
            path,
            next: None,
            since: Instant::now(),
        }
    }
    pub(super) fn finish(&mut self) -> Option<String> {
        if let Self::Loading { path, next, .. } = std::mem::take(self) {
            self.restore(next);
            Some(path)
        } else {
            None
        }
    }
    pub(super) fn dismiss_failure(&mut self) {
        if matches!(self, Self::Failed(_)) {
            *self = Self::Idle
        }
    }
}

impl Workspace {
    pub fn failed_open(&self) -> Option<&str> {
        if let Navigation::Failed(path) = &self.navigation {
            Some(path)
        } else {
            None
        }
    }
    pub fn dismiss_open_error(&mut self) {
        self.navigation.dismiss_failure();
    }
    pub fn opening_path(&self) -> Option<&str> {
        match &self.navigation {
            Navigation::Loading { path, next, .. } => Some(next.as_ref().unwrap_or(path)),
            Navigation::Queued(path) => Some(path),
            _ => None,
        }
    }
    pub(super) fn restore_target(&mut self) {
        let path = self
            .opening_path()
            .map(str::to_owned)
            .or_else(|| self.session_file.clone());
        self.navigation.restore(path);
    }
    fn open_elapsed(&self) -> Duration {
        match &self.navigation {
            Navigation::Loading { since, .. } => since.elapsed(),
            _ => self.last_active.elapsed(),
        }
    }
    pub fn show_open_hint(&self) -> bool {
        self.open_elapsed() >= HINT_DELAY
    }
    pub fn slow_open(&self) -> bool {
        (self.status == Status::Starting
            || self.status == Status::Ready && self.navigation.loading())
            && !self.view.running
            && !self.preparing_close()
            && self.open_elapsed() >= Duration::from_secs(15)
    }
    // The latest click wins while startup, idle shutdown or a previous switch is pending.
    pub(super) fn take_open(&mut self) -> Option<String> {
        if self.status != Status::Ready || self.changing_session() {
            return None;
        }
        let path = self.navigation.take_queued()?;
        if self.matches_path(&path) {
            return None;
        }
        if self.view.running {
            self.error = Some("这个工作区正在运行，等它结束或中断后再切换会话".into());
            return None;
        }
        Some(path)
    }
}
