use gpui_kit::{
    AssetSource, Result, SharedString,
    assets::{Assets, icon_assets},
};
use std::borrow::Cow;

icon_assets!(
    Toolbar,
    [
        Archive,
        AtSign,
        Brain,
        Expand,
        FilePen,
        FolderPlus,
        Hourglass,
        Image,
        MessageCircleQuestionMark,
        Paperclip,
        Pencil,
        Pin,
        ShieldAlert,
        ShieldCheck,
        Shrink,
        Slash,
        Sparkles,
        SquarePen,
        Terminal,
        Wrench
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
            ArrowDown,
            ArrowLeft,
            ArrowUp,
            AtSign,
            Brain,
            Check,
            ChevronDown,
            ChevronRight,
            CircleAlert,
            CircleCheck,
            CircleX,
            Close,
            Copy,
            Info,
            Ellipsis,
            Expand,
            FilePen,
            FileText,
            Folder,
            FolderOpen,
            FolderPlus,
            Image,
            LoaderCircle,
            PanelLeftClose,
            PanelLeftOpen,
            Paperclip,
            Pencil,
            Pin,
            Plus,
            Search,
            Settings,
            ShieldAlert,
            ShieldCheck,
            Shrink,
            Slash,
            Sparkles,
            SquarePen,
            Terminal,
            TriangleAlert,
            Wrench,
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
