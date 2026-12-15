use std::{
    collections::{BTreeMap, BTreeSet},
    path::{Path, PathBuf},
    sync::Arc,
    time::{Duration, Instant, SystemTime},
};

const LIMIT: usize = 50_000;

const REBUILD: Duration = Duration::from_secs(30);

// References only need names. Check directory changes on demand, with a periodic
// rebuild for ignore rules, coarse filesystem clocks and truncated indexes.
#[derive(Clone)]
pub struct FileIndex {
    pub paths: Vec<String>,
    pub lower: Vec<String>,
    dirs: BTreeMap<PathBuf, SystemTime>,
    built: Instant,
}

impl FileIndex {
    pub fn refresh(root: &Path, previous: Option<Arc<Self>>) -> Arc<Self> {
        let now = Instant::now();
        if let Some(old) = previous.filter(|i| i.built.elapsed() < REBUILD && i.paths.len() < LIMIT)
        {
            let mut changed = BTreeSet::new();
            for (dir, stamp) in &old.dirs {
                if dir.ancestors().any(|p| changed.contains(p)) {
                    continue;
                }
                if std::fs::symlink_metadata(dir)
                    .ok()
                    .filter(|m| m.is_dir())
                    .and_then(|m| m.modified().ok())
                    != Some(*stamp)
                {
                    changed.insert(dir.clone());
                }
            }
            if !changed.contains(root) && changed.len() <= 32 {
                if changed.is_empty() {
                    return old;
                }
                let mut next = Arc::unwrap_or_clone(old);
                next.paths.retain(|p| {
                    !root
                        .join(p)
                        .ancestors()
                        .skip(1)
                        .any(|a| changed.contains(a))
                });
                next.dirs
                    .retain(|p, _| !p.ancestors().any(|a| changed.contains(a)));
                for dir in changed {
                    if std::fs::symlink_metadata(&dir).is_ok_and(|m| m.is_dir()) {
                        next.scan(root, &dir);
                    } else {
                        return Self::refresh(root, None);
                    }
                }
                next.paths.sort_unstable();
                next.rebuild_lower();
                return Arc::new(next);
            }
        }
        let mut index = Self {
            paths: vec![],
            lower: vec![],
            dirs: BTreeMap::new(),
            built: now,
        };
        index.scan(root, root);
        index.paths.sort_unstable();
        index.rebuild_lower();
        Arc::new(index)
    }

    fn rebuild_lower(&mut self) {
        self.lower = self.paths.iter().map(|p| p.to_lowercase()).collect();
    }

    fn scan(&mut self, root: &Path, subtree: &Path) {
        for entry in ignore::WalkBuilder::new(subtree)
            .require_git(false)
            .follow_links(false)
            .filter_entry(|e| {
                e.depth() == 0
                    || !matches!(
                        e.file_name().to_str(),
                        Some(
                            "node_modules" | "target" | "dist" | "vendor" | "__pycache__" | ".git"
                        )
                    )
            })
            .build()
            .flatten()
            .take(LIMIT - self.paths.len() + 1)
        {
            if entry.file_type().is_some_and(|t| t.is_dir())
                && let Ok(time) = entry.path().metadata().and_then(|m| m.modified())
            {
                self.dirs.insert(entry.path().to_owned(), time);
            }
            if entry.depth() > 0
                && let Ok(rel) = entry.path().strip_prefix(root)
            {
                self.paths.push(rel.to_string_lossy().replace('\\', "/"));
            }
        }
    }

    #[cfg(test)]
    pub fn fixture(path: &str) -> Arc<Self> {
        Arc::new(Self {
            paths: vec![path.into()],
            lower: vec![path.to_lowercase()],
            dirs: Default::default(),
            built: Instant::now(),
        })
    }

    #[cfg(test)]
    pub fn fixture_many(paths: &[&str]) -> Arc<Self> {
        let mut index = Self {
            paths: paths.iter().map(|p| (*p).into()).collect(),
            lower: vec![],
            dirs: Default::default(),
            built: Instant::now(),
        };
        index.rebuild_lower();
        Arc::new(index)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    #[test]
    fn refresh_matches_full_scan_after_rename_and_delete() {
        let root = std::env::temp_dir().join(format!("gopi-tree-{}", std::process::id()));
        fs::create_dir_all(root.join("src/nested")).unwrap();
        fs::write(root.join(".gitignore"), "*.tmp").unwrap();
        fs::write(root.join("src/a.rs"), "").unwrap();
        fs::write(root.join("other"), "").unwrap();
        let mut previous = FileIndex::refresh(&root, None);
        let reused = FileIndex::refresh(&root, Some(previous.clone()));
        assert!(Arc::ptr_eq(&previous, &reused));
        fs::rename(root.join("src/a.rs"), root.join("src/b.rs")).unwrap();
        fs::write(root.join("src/new.tmp"), "").unwrap();
        fs::remove_dir(root.join("src/nested")).unwrap();
        Arc::make_mut(&mut previous)
            .dirs
            .insert(root.join("src"), SystemTime::UNIX_EPOCH);
        let fresh = FileIndex::refresh(&root, Some(previous.clone()));
        assert_eq!(fresh.built, previous.built);
        assert_eq!(fresh.paths, FileIndex::refresh(&root, None).paths);
        assert_eq!(fresh.paths, ["other", "src", "src/b.rs"]);
        for name in ["src/b.rs", "src/new.tmp", ".gitignore", "other"] {
            fs::remove_file(root.join(name)).unwrap();
        }
        fs::remove_dir(root.join("src")).unwrap();
        fs::remove_dir(root).unwrap();
    }

    #[test]
    #[ignore = "manual workspace benchmark"]
    fn measure_refresh() {
        let root = Path::new(env!("CARGO_MANIFEST_DIR")).parent().unwrap();
        let start = Instant::now();
        let mut index = FileIndex::refresh(root, None);
        let full = start.elapsed();
        let start = Instant::now();
        for _ in 0..10 {
            Arc::make_mut(&mut index)
                .dirs
                .insert(root.join("desktop/src/app"), SystemTime::UNIX_EPOCH);
            index = FileIndex::refresh(root, Some(index));
        }
        eprintln!(
            "paths={} full={full:?} one_subtree={:?}",
            index.paths.len(),
            start.elapsed() / 10
        );
    }
}
