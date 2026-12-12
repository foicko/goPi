//! GPUI Kit 默认仅打包组件用到的图标，额外的工具栏图标需要显式嵌入。
use gpui_kit::{
    AssetSource, Result, SharedString,
    assets::{Assets, icon_assets},
};
use std::borrow::Cow;

icon_assets!(
    Toolbar,
    [
        Archive, AtSign, Expand, FolderPlus, Paperclip, Pencil, Shrink, Slash, SquarePen
    ]
);

pub struct DesktopAssets;
impl AssetSource for DesktopAssets {
    fn load(&self, path: &str) -> Result<Option<Cow<'static, [u8]>>> {
        match Toolbar.load(path)? {
            Some(svg) => Ok(Some(svg)),
            None => Assets.load(path),
        }
    }
    fn list(&self, path: &str) -> Result<Vec<SharedString>> {
        let mut paths = Assets.list(path)?;
        paths.extend(Toolbar.list(path)?);
        paths.sort();
        paths.dedup();
        Ok(paths)
    }
}

#[cfg(test)]
mod tests {
    use super::{AssetSource, DesktopAssets};
    use gpui_kit::assets::IconName::*;
    #[test]
    fn desktop_icons_are_embedded() {
        for icon in [
            Archive,
            ArrowLeft,
            AtSign,
            ChevronDown,
            ChevronRight,
            Close,
            Copy,
            Info,
            Ellipsis,
            Expand,
            FolderPlus,
            PanelLeftClose,
            PanelLeftOpen,
            Paperclip,
            Pencil,
            Plus,
            Settings,
            Shrink,
            Slash,
            SquarePen,
        ] {
            let path = icon.path();
            assert!(
                DesktopAssets
                    .load(&path)
                    .unwrap()
                    .is_some_and(|b| !b.is_empty()),
                "{path}"
            );
        }
    }
}
