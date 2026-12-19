use std::io;
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct WorkspaceEntry {
    pub path: PathBuf,
    pub name: String,
}

impl WorkspaceEntry {
    pub fn new(path: PathBuf) -> Self {
        let name = folder_name(&path);
        Self { path, name }
    }
}

pub fn find_workspace<'a>(
    entries: impl Iterator<Item = &'a WorkspaceEntry>,
    path: &Path,
) -> Option<usize> {
    let resolved = path.canonicalize().ok();
    entries.enumerate().find_map(|(index, entry)| {
        (entry.path == path
            || resolved.as_ref().is_some_and(|target| {
                entry
                    .path
                    .canonicalize()
                    .as_ref()
                    .is_ok_and(|saved| saved == target)
            }))
        .then_some(index)
    })
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct Last {
    pub workspace: PathBuf,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub session: Option<String>,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct DesktopConfig {
    #[serde(default)]
    pub font_delta: i8,
    #[serde(default)]
    pub sidebar_collapsed: bool,
    #[serde(default)]
    pub pinned_sessions: std::collections::BTreeSet<String>,
    #[serde(default)]
    pub workspaces: Vec<WorkspaceEntry>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last: Option<Last>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub idle_minutes: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub restore_last: Option<bool>,
    /// "light", "dark" or "system"; missing means light.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub theme: Option<String>,
    #[serde(default)]
    pub thinking_mode: ThinkingMode,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum ThinkingMode {
    #[default]
    Compact,
    Live,
    Full,
}

pub fn user_config_dir() -> Option<PathBuf> {
    if cfg!(windows) {
        return std::env::var_os("APPDATA").map(PathBuf::from);
    }
    let home = std::env::var_os("HOME").map(PathBuf::from);
    if cfg!(target_os = "macos") {
        return home.map(|h| h.join("Library/Application Support"));
    }
    std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .or_else(|| home.map(|h| h.join(".config")))
}

pub fn default_path() -> PathBuf {
    if cfg!(feature = "portable") {
        return std::env::current_exe()
            .expect("无法定位便携程序")
            .with_file_name("data")
            .join("desktop.json");
    }
    if let Some(p) = std::env::var_os("GOPI_DESKTOP_CONFIG") {
        return PathBuf::from(p);
    }
    user_config_dir()
        .unwrap_or_else(|| PathBuf::from("."))
        .join("gopi")
        .join("desktop.json")
}

pub fn folder_name(path: &Path) -> String {
    path.file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .unwrap_or_else(|| path.display().to_string())
}

impl DesktopConfig {
    pub fn idle_limit(&self) -> Option<std::time::Duration> {
        match self.idle_minutes.unwrap_or(10) {
            0 => None,
            m => Some(std::time::Duration::from_secs(u64::from(m) * 60)),
        }
    }

    // Keep session references relocatable. Workspace paths refer to user projects,
    // not the portable installation. Never follow a stale absolute session path.
    fn map_sessions(&mut self, root: &Path, loading: bool) {
        let map = |s: &str| -> Option<String> {
            let path = Path::new(s);
            let relative = path.strip_prefix(root).unwrap_or(path);
            if !relative.starts_with("sessions")
                || !relative
                    .components()
                    .all(|c| matches!(c, std::path::Component::Normal(_)))
            {
                return None;
            }
            let result = if loading {
                root.join(relative)
            } else {
                relative.to_owned()
            };
            Some(result.to_string_lossy().into_owned())
        };
        if let Some(last) = self.last.as_mut() {
            last.session = last.session.as_deref().and_then(map);
        }
        self.pinned_sessions = self.pinned_sessions.iter().filter_map(|p| map(p)).collect();
    }

    pub fn load(path: &Path) -> io::Result<DesktopConfig> {
        match std::fs::read(path) {
            Ok(b) => {
                let mut cfg: Self = serde_json::from_slice(&b)
                    .map_err(|e| io::Error::new(io::ErrorKind::InvalidData, e))?;
                if cfg!(feature = "portable")
                    && let Some(root) = path.parent()
                {
                    cfg.map_sessions(root, true);
                }
                Ok(cfg)
            }
            Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(DesktopConfig::default()),
            Err(e) => Err(e),
        }
    }

    pub fn save(&self, path: &Path) -> io::Result<()> {
        if let Some(dir) = path.parent() {
            std::fs::create_dir_all(dir)?;
        }
        let tmp = path.with_extension("json.tmp");
        let mut portable;
        let config = if cfg!(feature = "portable")
            && let Some(root) = path.parent()
        {
            portable = self.clone();
            portable.map_sessions(root, false);
            &portable
        } else {
            self
        };
        std::fs::write(&tmp, serde_json::to_vec_pretty(config)?)?;
        std::fs::rename(&tmp, path)
    }
}

// The UI queues snapshots. One writer at a time owns the temporary file.
#[derive(Default)]
pub(crate) struct ConfigWriter {
    saved: Option<DesktopConfig>,
    pending: Option<DesktopConfig>,
    writer: Option<std::thread::JoinHandle<io::Result<DesktopConfig>>>,
}

impl ConfigWriter {
    pub fn queue(&mut self, config: &DesktopConfig) {
        if self.pending.is_none() && self.saved.as_ref() == Some(config) {
            return;
        }
        if self.pending.as_ref() != Some(config) {
            self.pending = Some(config.clone());
        }
    }

    pub fn save(&mut self, path: &Path, closing: bool) -> io::Result<()> {
        if !closing && self.writer.as_ref().is_some_and(|w| !w.is_finished()) {
            return Ok(());
        }
        if let Some(writer) = self.writer.take() {
            self.saved = Some(
                writer
                    .join()
                    .map_err(|_| io::Error::other("配置写入线程退出"))??,
            );
        }
        let Some(next) = self.pending.as_ref() else {
            return Ok(());
        };
        if self.saved.as_ref() == Some(next) {
            self.pending = None;
        } else if closing {
            next.save(path)?;
            self.saved = self.pending.take();
        } else {
            let path = path.to_owned();
            let snapshot = next.clone();
            self.writer = Some(
                std::thread::Builder::new()
                    .name("gopi-config".into())
                    .spawn(move || {
                        snapshot.save(&path)?;
                        Ok(snapshot)
                    })?,
            );
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn portable_session_references_follow_the_folder() {
        let a = Path::new("old/data");
        let b = Path::new("new/data");
        let mut c = DesktopConfig::default();
        let p = a
            .join("sessions/proj/one.jsonl")
            .to_string_lossy()
            .into_owned();
        c.last = Some(Last {
            workspace: "project".into(),
            session: Some(p.clone()),
        });
        c.pinned_sessions.extend([
            p,
            "sessions/../../other.jsonl".into(),
            "unrelated/file".into(),
        ]);
        c.map_sessions(a, false);
        c.map_sessions(b, true);
        let expected = b
            .join("sessions/proj/one.jsonl")
            .to_string_lossy()
            .into_owned();
        assert_eq!(c.last.unwrap().session, Some(expected.clone()));
        assert_eq!(c.pinned_sessions, [expected].into());
    }
    #[test]
    fn config_coalesces_and_flushes_latest_on_exit() {
        let root = std::env::temp_dir().join(format!("gopi-config-writer-{}", std::process::id()));
        let path = root.join("desktop.json");
        let mut writer = ConfigWriter::default();
        let mut config = DesktopConfig::default();
        writer.queue(&config);
        config.font_delta = 1;
        writer.queue(&config);
        writer.save(&path, false).unwrap();
        config.font_delta = 2;
        writer.queue(&config);
        writer.save(&path, true).unwrap();
        assert_eq!(DesktopConfig::load(&path).unwrap(), config);
        writer.queue(&config);
        writer.save(&path, false).unwrap();
        assert!(writer.writer.is_none());
        std::fs::remove_file(path).unwrap();
        std::fs::remove_dir(root).unwrap();
    }
    #[test]
    fn round_trip_add_remove() {
        let dir = std::env::temp_dir().join(format!("gopi-desktop-test-{}", std::process::id()));
        let file = dir.join("desktop.json");
        assert_eq!(
            DesktopConfig::load(&file).unwrap(),
            DesktopConfig::default()
        );

        let mut c = DesktopConfig::default();
        c.workspaces
            .push(WorkspaceEntry::new(PathBuf::from("/x/goPi")));
        c.workspaces
            .push(WorkspaceEntry::new(PathBuf::from("/x/blog")));
        assert_eq!(
            find_workspace(c.workspaces.iter(), Path::new("/x/goPi")),
            Some(0)
        );
        assert_eq!(c.workspaces[1].name, "blog");
        c.workspaces.swap(0, 1);
        c.font_delta = 3;
        c.last = Some(Last {
            workspace: PathBuf::from("/x/blog"),
            session: Some(dir.join("sessions/s.jsonl").to_string_lossy().into_owned()),
        });
        c.save(&file).unwrap();
        assert_eq!(DesktopConfig::load(&file).unwrap(), c);

        let nested = dir.join("nested");
        std::fs::create_dir(&nested).unwrap();
        let entry = WorkspaceEntry::new(dir.clone());
        assert_eq!(
            find_workspace([&entry].into_iter(), &nested.join("..")),
            Some(0)
        );

        std::fs::remove_dir_all(&dir).unwrap();
    }
}

#[cfg(test)]
mod mode_tests {
    use super::{DesktopConfig, ThinkingMode};
    #[test]
    fn defaults_and_roundtrip() {
        let mut cfg: DesktopConfig = serde_json::from_str("{}").unwrap();
        assert_eq!(cfg.thinking_mode, ThinkingMode::Compact);
        for mode in [ThinkingMode::Live, ThinkingMode::Full] {
            cfg.thinking_mode = mode;
            assert_eq!(
                serde_json::from_value::<DesktopConfig>(serde_json::to_value(&cfg).unwrap())
                    .unwrap(),
                cfg
            );
        }
    }
}
