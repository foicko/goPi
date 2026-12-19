use base64::{Engine as _, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{
    fs, io,
    path::{Path, PathBuf},
};

const MAX_IMAGE: usize = 12 * 1024 * 1024;

#[derive(Clone)]
pub struct Thumb(pub std::sync::Arc<gpui_kit::Image>);

impl std::fmt::Debug for Thumb {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Thumb(..)")
    }
}

impl PartialEq for Thumb {
    fn eq(&self, _: &Self) -> bool {
        true
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub enum Attachment {
    Reference(PathBuf),
    Paste(String),
    Picture {
        name: String,
        mime: String,
        data: std::sync::Arc<str>,
        #[serde(skip)]
        thumb: Option<Thumb>,
    },
}
impl Attachment {
    pub fn label(&self) -> String {
        match self {
            Self::Reference(path) => path
                .file_name()
                .unwrap_or(path.as_os_str())
                .to_string_lossy()
                .into_owned(),
            Self::Paste(s) => format!("粘贴文本 · {} 字", s.chars().count()),
            Self::Picture { name, .. } => format!("图片 · {name}"),
        }
    }
    pub fn picture(name: String, bytes: &[u8]) -> Result<Self, String> {
        if bytes.len() > MAX_IMAGE {
            return Err("单张图片不能超过 12 MiB".into());
        }
        let format = image::guess_format(bytes).map_err(|_| "无法识别图片格式")?;
        let (mime, data, thumb) = match format {
            image::ImageFormat::Png
            | image::ImageFormat::Jpeg
            | image::ImageFormat::WebP
            | image::ImageFormat::Gif => {
                let mime = format.to_mime_type();
                let thumb = gpui_kit::ImageFormat::from_mime_type(mime)
                    .map(|f| Thumb(std::sync::Arc::new(gpui_kit::Image::from_bytes(f, bytes.to_vec()))));
                (mime, STANDARD.encode(bytes), thumb)
            }
            image::ImageFormat::Bmp => {
                let img = image::load_from_memory(bytes).map_err(|_| "无法读取位图")?;
                let mut png = io::Cursor::new(Vec::new());
                img.write_to(&mut png, image::ImageFormat::Png)
                    .map_err(|_| "无法转换位图")?;
                let png_bytes = png.into_inner();
                let encoded = STANDARD.encode(&png_bytes);
                let thumb = Some(Thumb(std::sync::Arc::new(gpui_kit::Image::from_bytes(
                    gpui_kit::ImageFormat::Png,
                    png_bytes,
                ))));
                ("image/png", encoded, thumb)
            }
            _ => return Err("暂不支持这个图片格式".into()),
        };
        Ok(Self::Picture {
            name,
            mime: mime.into(),
            data: data.into(),
            thumb,
        })
    }
    pub fn from_path(path: PathBuf) -> Result<Self, String> {
        let ext = path
            .extension()
            .and_then(|v| v.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if path.is_file()
            && matches!(
                ext.as_str(),
                "png" | "jpg" | "jpeg" | "webp" | "gif" | "bmp"
            )
        {
            let meta = path.metadata().map_err(|e| e.to_string())?;
            if meta.len() > MAX_IMAGE as u64 {
                return Err("单张图片不能超过 12 MiB".into());
            }
            let bytes = fs::read(&path).map_err(|e| e.to_string())?;
            return Self::picture(
                path.file_name()
                    .unwrap_or_default()
                    .to_string_lossy()
                    .into_owned(),
                &bytes,
            );
        }
        Ok(Self::Reference(path))
    }
}

#[derive(Clone, Default, Debug, Serialize, Deserialize, PartialEq)]
pub struct Draft {
    pub text: String,
    pub files: Vec<Attachment>,
}
impl Draft {
    pub fn empty(&self) -> bool {
        self.text.trim().is_empty() && self.files.is_empty()
    }
    pub fn payload(&self) -> Value {
        let mut parts = vec![self.text.trim().to_owned()];
        let mut images = vec![];
        for f in &self.files {
            match f {
                Attachment::Reference(p) => parts.push(format!("引用路径：{}", p.display())),
                Attachment::Paste(s) => parts.push(s.clone()),
                Attachment::Picture { mime, data, .. } => {
                    images.push(json!({"type":"image","mimeType":mime,"data":data}))
                }
            }
        }
        json!({"message":parts.join("\n\n").trim(),"images":images})
    }
    pub fn edited(data: &Value) -> Self {
        let files = data["images"]
            .as_array()
            .into_iter()
            .flatten()
            .enumerate()
            .map(|(i, img)| {
                let mime = img["mimeType"].as_str().unwrap_or_default();
                let data = img["data"].as_str().unwrap_or_default();
                let thumb = gpui_kit::ImageFormat::from_mime_type(mime)
                    .and_then(|f| STANDARD.decode(data).ok().map(|b| (f, b)))
                    .map(|(f, b)| Thumb(std::sync::Arc::new(gpui_kit::Image::from_bytes(f, b))));
                Attachment::Picture {
                    name: format!("原图 {}", i + 1),
                    mime: mime.into(),
                    data: data.into(),
                    thumb,
                }
            })
            .collect();
        Self {
            text: data["text"].as_str().unwrap_or_default().into(),
            files,
        }
    }
    pub fn merge(&mut self, other: Draft) {
        if !self.text.is_empty() && !other.text.is_empty() {
            self.text.push('\n');
        }
        self.text.push_str(&other.text);
        self.files.extend(other.files);
    }
}

#[derive(Clone, Default, Serialize, Deserialize)]
struct Record {
    workspace: PathBuf,
    key: String,
    draft: Draft,
    #[serde(default)]
    recovered: Vec<Draft>,
}
#[derive(Default)]
pub struct Composer {
    dir: PathBuf,
    record: Record,
    blocked: bool,
    dirty: bool,
    writer: Option<std::thread::JoinHandle<io::Result<()>>>,
    unsaved: std::collections::HashMap<String, Record>,
    pub session: String,
    pub expanded: bool,
    pub selected: usize,
    pub dismissed: bool,
    pub history_pos: Option<usize>,
    pub commands: Vec<(String, String)>,
    pub index: Option<std::sync::Arc<crate::file_index::FileIndex>>,
    pub scanning: bool,
    pub checked_at: Option<std::time::Instant>,

    pub loading: usize,
}
impl Composer {
    pub fn new(config: &Path, workspace: PathBuf) -> Self {
        let mut c = Self {
            dir: config.with_extension("drafts"),
            ..Self::default()
        };
        c.record.workspace = workspace;
        c
    }
    pub fn draft(&self) -> &Draft {
        &self.record.draft
    }
    pub fn change(&mut self) -> &mut Draft {
        self.dirty = true;
        self.dismissed = false;
        self.selected = 0;
        &mut self.record.draft
    }
    pub fn recover(&mut self, draft: Draft) {
        self.dirty = true;
        self.record.recovered.push(draft);
    }
    pub fn recoveries(&self) -> usize {
        self.record.recovered.len()
    }
    pub fn restore(&mut self) -> Result<(), String> {
        if let Some(d) = self.record.recovered.last() {
            self.check_images(&d.files)?;
        }
        if let Some(d) = self.record.recovered.pop() {
            self.change().merge(d);
        }
        Ok(())
    }
    fn file(&self, key: &str) -> PathBuf {
        let id = self
            .record
            .workspace
            .to_string_lossy()
            .bytes()
            .chain([0])
            .chain(key.bytes())
            .fold(0xcbf29ce484222325u64, |hash, b| {
                (hash ^ u64::from(b)).wrapping_mul(0x100000001b3)
            });
        self.dir.join(format!("{id:016x}.json"))
    }
    pub fn switch(&mut self, session: String, persisted: bool) -> io::Result<()> {
        let key = if persisted {
            session.clone()
        } else {
            String::new()
        };
        if self.session == session && self.record.key == key {
            return Ok(());
        }
        if self.blocked
            && self.dirty
            && (!self.record.draft.empty() || !self.record.recovered.is_empty())
        {
            return Err(io::Error::other("草稿读取失败，请先保留输入后再切换会话"));
        }
        let previous_error = self.flush().err();
        if previous_error.is_some() && self.dirty {
            self.unsaved
                .insert(self.record.key.clone(), self.record.clone());
        }
        self.dirty = false;
        self.session = session;
        self.loading = 0;
        self.history_pos = None;
        self.expanded = false;
        self.selected = 0;
        self.dismissed = false;
        let path = self.file(&key);
        self.record = Record {
            workspace: self.record.workspace.clone(),
            key,
            ..Record::default()
        };
        if let Some(record) = self.unsaved.remove(&self.record.key) {
            self.record = record;
            self.dirty = true;
            self.blocked = false;
            return Ok(());
        }
        self.blocked = true;
        match fs::read(&path) {
            Ok(bytes) => {
                let record: Record = serde_json::from_slice(&bytes)?;
                if record.workspace != self.record.workspace || record.key != self.record.key {
                    return Err(io::Error::other("草稿归属不匹配"));
                }
                self.record = record;
            }
            Err(e) if e.kind() == io::ErrorKind::NotFound => {}
            Err(e) => return Err(e),
        }
        self.blocked = false;
        if let Some(err) = previous_error {
            return Err(err);
        }
        Ok(())
    }
    pub fn promote(&mut self, id: &str) -> io::Result<()> {
        if self.session != id || !self.record.key.is_empty() || id.is_empty() || self.blocked {
            return Ok(());
        }
        self.finish_write()?;
        let old = self.file("");
        self.record.key = id.into();
        self.dirty = true;
        self.flush()?;
        remove(&old)
    }
    fn finish_write(&mut self) -> io::Result<()> {
        if let Some(handle) = self.writer.take() {
            let result = handle
                .join()
                .unwrap_or_else(|_| Err(io::Error::other("草稿写入线程异常")));
            if result.is_err() {
                self.dirty = true;
            }
            result?;
        }
        Ok(())
    }
    pub fn autosave(&mut self) -> io::Result<()> {
        if self.writer.as_ref().is_some_and(|h| !h.is_finished()) {
            return Ok(());
        }
        self.finish_write()?;
        if self.dirty && !self.blocked && !self.session.is_empty() {
            let record = self.record.clone();
            let path = self.file(&record.key);
            self.writer = Some(
                std::thread::Builder::new()
                    .name("gopi-draft".into())
                    .spawn(move || record.save(&path))?,
            );
            self.dirty = false;
        }
        Ok(())
    }
    pub fn flush(&mut self) -> io::Result<()> {
        self.finish_write()?;
        if self.blocked {
            if self.dirty && (!self.record.draft.empty() || !self.record.recovered.is_empty()) {
                return Err(io::Error::other("无法确认草稿归属，请先保留当前输入"));
            }
            return Ok(());
        }
        if self.dirty && !self.session.is_empty() {
            self.record.save(&self.file(&self.record.key))?;
            self.dirty = false;
        }
        Ok(())
    }
    pub fn flush_before_close(&mut self) -> io::Result<()> {
        if self.loading != 0 {
            return Err(io::Error::other("附件仍在处理中，请稍后重试"));
        }
        self.flush()?;
        for (key, record) in &self.unsaved {
            record.save(&self.file(key))?;
        }
        self.unsaved.clear();
        Ok(())
    }
    pub fn delete(&self, id: &str) -> io::Result<()> {
        if id.is_empty() {
            return Ok(());
        }
        remove(&self.file(id))
    }
    pub fn add(&mut self, f: Attachment) -> Result<(), String> {
        let draft = self.draft();
        if draft.files.contains(&f) {
            return Ok(());
        }
        self.check_images(std::slice::from_ref(&f))?;
        self.change().files.push(f);
        Ok(())
    }
    fn check_images(&self, extra: &[Attachment]) -> Result<(), String> {
        let total = self
            .draft()
            .files
            .iter()
            .chain(extra)
            .map(|a| match a {
                Attachment::Picture { data, .. } => data.len(),
                _ => 0,
            })
            .sum::<usize>();
        if total > 16 * 1024 * 1024 {
            return Err("图片编码后合计不能超过 16 MiB，请减少图片数量".into());
        }
        Ok(())
    }
}
impl Record {
    fn save(&self, path: &Path) -> io::Result<()> {
        if self.draft.empty() && self.recovered.is_empty() {
            return remove(path);
        }
        if let Some(parent) = path.parent() {
            fs::create_dir_all(parent)?;
        }
        let tmp = path.with_extension("tmp");
        fs::write(&tmp, serde_json::to_vec(self)?)?;
        fs::rename(tmp, path)
    }
}

fn remove(path: &Path) -> io::Result<()> {
    match fs::remove_file(path) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(()),
        other => other,
    }
}

pub const BUILTINS: [(&str, &str); 5] = [
    ("new", "新建会话"),
    ("compact", "压缩上下文"),
    ("model", "切换模型"),
    ("settings", "打开设置"),
    ("stop", "停止当前任务"),
];
#[derive(Clone, Debug)]
pub struct Suggestion {
    pub start: usize,
    pub end: usize,
    pub value: String,
    pub hint: String,
    pub command: bool,
}
pub fn token(text: &str, cursor: usize) -> Option<(usize, &str)> {
    let left = text.get(..cursor)?;
    if let Some((prefix, suffix)) = left.rsplit_once('@')
        && !suffix.contains(char::is_whitespace)
        && prefix
            .chars()
            .next_back()
            .is_none_or(|c| !c.is_ascii_alphanumeric() && c != '_' && c != '.')
    {
        return Some((prefix.len(), &left[prefix.len()..]));
    }
    let token = left.split_whitespace().next_back()?;
    if !left.ends_with(token) {
        return None;
    }
    let start = cursor - token.len();
    (token.starts_with('@') || start == 0 && token.starts_with('/')).then_some((start, token))
}
impl Composer {
    pub fn needs_index(&self) -> bool {
        !self.scanning
            && self
                .checked_at
                .is_none_or(|t| t.elapsed() >= std::time::Duration::from_secs(3))
    }

    pub fn suggestions(&self, text: &str, cursor: usize) -> Vec<Suggestion> {
        if self.dismissed {
            return vec![];
        }
        let Some((start, word)) = token(text, cursor) else {
            return vec![];
        };
        let needle = word[1..].to_lowercase();
        let make = |value: String, hint: String, command| Suggestion {
            start,
            end: cursor,
            value,
            hint,
            command,
        };
        if word.starts_with('/') {
            const MAX_CMD: usize = 24;
            BUILTINS
                .iter()
                .copied()
                .chain(self.commands.iter().map(|(a, b)| (a.as_str(), b.as_str())))
                .filter(|(name, _)| {
                    let lower = name.to_lowercase();
                    lower.contains(&needle) || fuzzy_subsequence(&lower, &needle)
                })
                .take(MAX_CMD)
                .map(|(name, hint)| make(format!("/{name}"), hint.to_string(), true))
                .collect()
        } else {
            let Some(index) = self.index.as_ref() else {
                return vec![];
            };
            const MAX: usize = 12;
            if needle.is_empty() {
                return index
                    .paths
                    .iter()
                    .take(MAX)
                    .map(|p| make(p.clone(), String::new(), false))
                    .collect();
            }
            let mut prefix_hits = Vec::with_capacity(MAX);
            let mut name_hits = Vec::with_capacity(MAX);
            let mut path_hits = Vec::with_capacity(MAX);
            let mut fuzzy_hits = Vec::with_capacity(MAX);
            for (path, lower) in index.paths.iter().zip(index.lower.iter()) {
                let base = lower.rsplit('/').next().unwrap_or(lower.as_str());
                if base.starts_with(&needle) {
                    prefix_hits.push(path);
                    if prefix_hits.len() == MAX {
                        break;
                    }
                } else if base.contains(&needle) {
                    if name_hits.len() < MAX {
                        name_hits.push(path);
                    }
                } else if lower.contains(&needle) {
                    if path_hits.len() < MAX {
                        path_hits.push(path);
                    }
                } else if fuzzy_hits.len() < MAX && fuzzy_subsequence(lower, &needle) {
                    fuzzy_hits.push(path);
                }
            }
            prefix_hits
                .into_iter()
                .chain(name_hits)
                .chain(path_hits)
                .chain(fuzzy_hits)
                .take(MAX)
                .map(|p| make(p.clone(), String::new(), false))
                .collect()
        }
    }
}

fn fuzzy_subsequence(haystack: &str, needle: &str) -> bool {
    if needle.is_empty() {
        return true;
    }
    let mut chars = needle.chars();
    let mut want = chars.next().unwrap();
    for c in haystack.chars() {
        if c == want {
            match chars.next() {
                Some(next) => want = next,
                None => return true,
            }
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn persisted_drafts_are_scoped_and_clear_after_send() {
        let root = std::env::temp_dir().join(format!("gopi-draft-test-{}", std::process::id()));
        let config = root.join("test.json");
        let open = || Composer::new(&config, root.clone());
        let mut c = open();
        c.switch("a".into(), false).unwrap();
        c.change().text = "你好".into();
        c.add(Attachment::Reference("中文 文件.md".into())).unwrap();
        c.autosave().unwrap();
        c.promote("a").unwrap();
        c.switch("b".into(), true).unwrap();
        assert!(c.draft().empty());
        c.recover(Draft {
            text: "恢复".into(),
            files: vec![Attachment::Paste("code".into())],
        });
        c.autosave().unwrap();
        c.flush().unwrap();
        let mut c = open();
        c.switch("b".into(), true).unwrap();
        assert_eq!(c.recoveries(), 1);
        c.change().text = "后续输入".into();
        c.restore().unwrap();
        assert_eq!(c.draft().text, "后续输入\n恢复");
        c.switch("a".into(), true).unwrap();
        assert_eq!(
            c.draft().payload()["message"],
            "你好\n\n引用路径：中文 文件.md"
        );
        let mut other = Composer::new(&config, root.join("another"));
        other.switch("a".into(), true).unwrap();
        assert!(other.draft().empty());
        *c.change() = Draft::default();
        c.flush().unwrap();
        assert!(!c.file("a").exists());
        c.delete("b").unwrap();
        assert!(!c.file("").exists());
        let _ = fs::remove_dir(config.with_extension("drafts"));
        let _ = fs::remove_dir(root);
    }
    #[test]
    fn close_retries_drafts_from_other_sessions() {
        let root = std::env::temp_dir().join(format!("gopi-close-draft-{}", std::process::id()));
        let config = root.join("test.json");
        let mut c = Composer::new(&config, root.clone());
        c.switch("a".into(), true).unwrap();
        c.change().text = "pending".into();
        fs::create_dir_all(&root).unwrap();
        fs::write(&c.dir, b"blocked").unwrap();
        assert!(c.switch("b".into(), true).is_err());
        assert!(c.flush_before_close().is_err());
        fs::remove_file(&c.dir).unwrap();
        c.flush_before_close().unwrap();
        let mut restored = Composer::new(&config, root.clone());
        restored.switch("a".into(), true).unwrap();
        assert_eq!(restored.draft().text, "pending");
        restored.loading = 1;
        assert!(restored.flush_before_close().is_err());
        restored.delete("a").unwrap();
        fs::remove_dir(c.dir).unwrap();
        fs::remove_dir(root).unwrap();
    }

    #[test]
    fn blocked_draft_survives_switch() {
        let mut c = Composer {
            session: "old".into(),
            blocked: true,
            ..Composer::default()
        };
        c.change().text = "unsaved".into();
        assert!(c.switch("new".into(), true).is_err());
        assert_eq!(c.session, "old");
        assert_eq!(c.draft().text, "unsaved");
        assert!(c.flush_before_close().is_err());
    }
    #[test]
    fn restoring_images_respects_budget() {
        let mut c = Composer::default();
        let f = Attachment::Picture {
            name: "a".into(),
            mime: "image/png".into(),
            data: "x".repeat(9 * 1024 * 1024).into(),
            thumb: None,
        };
        c.add(f.clone()).unwrap();
        c.recover(Draft {
            text: "pending".into(),
            files: vec![f],
        });
        assert!(c.restore().is_err());
        assert_eq!(c.recoveries(), 1);
        assert_eq!(c.draft().files.len(), 1);
        assert!(c.draft().text.is_empty());
    }
    #[test]
    fn clipboard_bitmap_becomes_a_real_image() {
        let mut bytes = io::Cursor::new(Vec::new());
        image::DynamicImage::new_rgb8(2, 2)
            .write_to(&mut bytes, image::ImageFormat::Bmp)
            .unwrap();
        let file = Attachment::picture("test".into(), bytes.get_ref()).unwrap();
        let data = Draft {
            text: "".into(),
            files: vec![file],
        }
        .payload();
        let img = &data["images"][0];
        assert_eq!(img["mimeType"], "image/png");
        let png = STANDARD.decode(img["data"].as_str().unwrap()).unwrap();
        assert_eq!(image::guess_format(&png).unwrap(), image::ImageFormat::Png);
        assert!(Attachment::picture("bad".into(), b"bad").is_err());
    }
    #[test]
    fn unicode_completions_respect_token_boundaries() {
        let c = Composer {
            index: Some(crate::file_index::FileIndex::fixture("项目/src/main.rs")),
            commands: vec![("skill:docs".into(), "文档".into())],
            ..Default::default()
        };
        let text = "查看 @MAIN";
        let options = c.suggestions(text, text.len());
        assert_eq!(options[0].value, "项目/src/main.rs");
        assert_eq!(&text[options[0].start..options[0].end], "@MAIN");
        assert!(c.suggestions("a@b", 3).is_empty());
        assert_eq!(c.suggestions("查看@main", "查看@main".len()).len(), 1);
        assert_eq!(c.suggestions("/ski", 4)[0].value, "/skill:docs");
        assert!(c.suggestions("hi /ski", 7).is_empty());
    }
    #[test]
    fn file_suggestions_rank_filename_matches_first() {
        let c = Composer {
            index: Some(crate::file_index::FileIndex::fixture_many(&[
                "a/domain/foo.ts",
                "b/my_main_helper.rs",
                "src/main.rs",
            ])),
            ..Default::default()
        };
        let values: Vec<String> = c
            .suggestions("@main", 5)
            .into_iter()
            .map(|s| s.value)
            .collect();
        assert_eq!(values, ["src/main.rs", "b/my_main_helper.rs", "a/domain/foo.ts"]);
    }
    #[test]
    fn file_cache_survives_session_switch_and_expires() {
        let mut c = Composer::new(&std::env::temp_dir().join("index-test.json"), "proj".into());
        c.index = Some(crate::file_index::FileIndex::fixture("src/main.rs"));
        c.checked_at = Some(std::time::Instant::now());
        c.switch("b".into(), true).unwrap();
        assert!(!c.needs_index());
        c.checked_at = Some(std::time::Instant::now() - std::time::Duration::from_secs(4));
        assert!(c.needs_index());
        c.scanning = true;
        assert!(!c.needs_index());
        assert_eq!(c.suggestions("@main", 5)[0].value, "src/main.rs");
    }

    #[test]
    fn file_index_ignores_artifacts() {
        let root = std::env::temp_dir().join(format!("gopi-index-test-{}", std::process::id()));
        fs::create_dir_all(root.join("target")).unwrap();
        fs::write(root.join(".gitignore"), "*.log\n").unwrap();
        fs::write(root.join("secret.log"), "").unwrap();
        fs::write(root.join("target/out"), "").unwrap();
        fs::write(root.join("main.go"), "").unwrap();
        assert_eq!(
            crate::file_index::FileIndex::refresh(&root, None).paths,
            vec!["main.go"]
        );
        for path in [".gitignore", "secret.log", "target/out", "main.go"] {
            fs::remove_file(root.join(path)).unwrap();
        }
        fs::remove_dir(root.join("target")).unwrap();
        fs::remove_dir(root).unwrap();
    }

    #[test]
    fn fuzzy_file_and_wider_command_suggestions() {
        let mut c = Composer {
            index: Some(crate::file_index::FileIndex::fixture_many(&[
                "desktop/src/ui/thread.rs",
                "desktop/src/ui/sidebar.rs",
            ])),
            ..Default::default()
        };
        assert_eq!(
            c.suggestions("@uithr", 6)[0].value,
            "desktop/src/ui/thread.rs"
        );
        for i in 0..8 {
            c.commands.push((format!("skill:s{i}"), "desc".into()));
        }
        assert!(c.suggestions("/", 1).len() > 6);
    }
}
