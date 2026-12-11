//! 桌面端自己的配置 `desktop.json`：工作区（文件夹）列表和上次打开的位置（docs/desktop-prototype.md 第 2 节）。
//!
//! 它和 gopi 的 `settings.json` 放在同一个目录（`<用户配置目录>/gopi`），但只归桌面端管：
//! 模型、服务商仍由 gopi 的设置决定，所有工作区共用。
//!
//! 一个工作区 = 一个文件夹 = 一个 `gopi -rpc -cwd <文件夹>` 子进程。会话只属于创建它的文件夹，
//! 模型不能改变工作目录，只有用户（宿主）能选文件夹——借鉴 dsh 的 docs/subsystems/working-directory.md。

use std::io;
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct WorkspaceEntry {
    pub path: PathBuf,
    pub name: String,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct Last {
    /// 工作区的文件夹路径。
    pub workspace: PathBuf,
    /// 会话文件的路径（`list_sessions` 给的 `path`），空表示新会话。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub session: Option<String>,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct DesktopConfig {
    #[serde(default)]
    pub workspaces: Vec<WorkspaceEntry>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last: Option<Last>,
}

/// Go 的 `os.UserConfigDir`：Windows 是 %AppData%，macOS 是 ~/Library/Application Support，其他是 $XDG_CONFIG_HOME 或 ~/.config。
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

/// `desktop.json` 的默认位置；环境变量 `GOPI_DESKTOP_CONFIG` 可以换一个（测试时不碰真的那份）。
pub fn default_path() -> PathBuf {
    if let Some(p) = std::env::var_os("GOPI_DESKTOP_CONFIG") {
        return PathBuf::from(p);
    }
    user_config_dir()
        .unwrap_or_else(|| PathBuf::from("."))
        .join("gopi")
        .join("desktop.json")
}

/// 文件夹的显示名：最后一段路径。
pub fn folder_name(path: &Path) -> String {
    path.file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .unwrap_or_else(|| path.display().to_string())
}

impl DesktopConfig {
    /// 读配置；文件不存在时返回空配置，格式坏了时报错（不悄悄覆盖用户的文件）。
    pub fn load(path: &Path) -> io::Result<DesktopConfig> {
        match std::fs::read(path) {
            Ok(b) => serde_json::from_slice(&b)
                .map_err(|e| io::Error::new(io::ErrorKind::InvalidData, e)),
            Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(DesktopConfig::default()),
            Err(e) => Err(e),
        }
    }

    /// 写配置：先写临时文件再改名，写到一半崩溃也不会留下半个文件。
    pub fn save(&self, path: &Path) -> io::Result<()> {
        if let Some(dir) = path.parent() {
            std::fs::create_dir_all(dir)?;
        }
        let tmp = path.with_extension("json.tmp");
        std::fs::write(&tmp, serde_json::to_vec_pretty(self)?)?;
        std::fs::rename(&tmp, path)
    }

    /// 添加一个文件夹；已经在列表里就不重复添加。返回它在列表里的位置。
    pub fn add(&mut self, path: PathBuf) -> usize {
        if let Some(i) = self.workspaces.iter().position(|w| w.path == path) {
            return i;
        }
        let name = folder_name(&path);
        self.workspaces.push(WorkspaceEntry { path, name });
        self.workspaces.len() - 1
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn round_trip_add_remove() {
        let dir = std::env::temp_dir().join(format!("gopi-desktop-test-{}", std::process::id()));
        let file = dir.join("desktop.json");
        assert_eq!(
            DesktopConfig::load(&file).unwrap(),
            DesktopConfig::default()
        );

        let mut c = DesktopConfig::default();
        assert_eq!(c.add(PathBuf::from("/x/goPi")), 0);
        assert_eq!(c.add(PathBuf::from("/x/blog")), 1);
        assert_eq!(c.add(PathBuf::from("/x/goPi")), 0);
        assert_eq!(c.workspaces[1].name, "blog");
        c.last = Some(Last {
            workspace: PathBuf::from("/x/blog"),
            session: Some("s.jsonl".into()),
        });
        c.save(&file).unwrap();
        assert_eq!(DesktopConfig::load(&file).unwrap(), c);

        std::fs::remove_dir_all(&dir).unwrap();
    }
}
