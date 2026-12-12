//! 界面的尺寸层级：字号、图标、控件高度只在这里定义（docs/desktop-polish.md「尺寸规范」）。
//!
//! 全部用 rem：窗口变大（`Metrics::extra`）和 Ctrl+滚轮都只改根字号，文字、图标、控件按同一比例缩放。
//! 注释里的像素按默认根字号 16px 计。
//!
//! 图标只有两档，按旁边的文字选，不按图标种类选：
//! - `Small`（14px，按钮 24px）：和文字同一行，例如输入栏工具、消息操作、折叠箭头、列表行内的按钮；
//! - `Medium`（16px，按钮 28px）：单独成组的导航，例如侧栏顶部、收起后的侧栏、「设置」入口。

use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::{Icon, Sizable, Size};
use gpui_kit::*;

use crate::ui::MUTED;

/// 页面标题、空状态标题，18px。
const TEXT_TITLE: Rems = rems(1.125);
/// 正文、输入框、列表标题、设置项名称，14px。
const TEXT_BODY: Rems = rems(0.875);
/// 按钮、说明、状态、会话标题、工具卡片和代码，13px。需要阅读的文字最小用这一档。
const TEXT_LABEL: Rems = rems(0.8125);
/// 只给扫一眼的附注：时间、用量、徽标、快捷键提示，12px。
const TEXT_META: Rems = rems(0.75);

/// 次要按钮和行内图标按钮的高度，24px。
pub(crate) const CONTROL_SM: Rems = rems(1.5);
/// 主按钮、导航图标按钮、会话行、侧栏搜索框的高度，28px。
pub(crate) const CONTROL: Rems = rems(1.75);
/// 工作区行、设置分页、侧栏「设置」的高度，32px（和设置页的输入框相同）。
pub(crate) const ROW: Rems = rems(2.);
/// 状态圆点，7px。
pub(crate) const DOT: Rems = rems(0.4375);
/// 标题栏的 π 标志，18px。
pub(crate) const LOGO: Rems = rems(1.125);

/// 字号四档。界面代码用这几个方法，不直接写 `text_xs` / `text_size`。
pub(crate) trait TextScale: Styled + Sized {
    fn text_title(self) -> Self {
        self.text_size(TEXT_TITLE)
    }
    fn text_body(self) -> Self {
        self.text_size(TEXT_BODY)
    }
    fn text_label(self) -> Self {
        self.text_size(TEXT_LABEL)
    }
    fn text_meta(self) -> Self {
        self.text_size(TEXT_META)
    }
}

impl<T: Styled> TextScale for T {}

/// 和文字同一行的图标，14px。
pub(crate) fn icon_sm(icon: IconName) -> Icon {
    Icon::new(icon).with_size(Size::Small)
}

/// 导航图标，16px。
pub(crate) fn icon_md(icon: IconName) -> Icon {
    Icon::new(icon).with_size(Size::Medium)
}

/// 行内图标按钮：14px 图标，24px 点击区。颜色和次要文字相同，悬停时由组件提亮。
pub(crate) fn icon_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    Button::new(id)
        .icon(icon)
        .ghost()
        .with_size(Size::Small)
        .text_color(rgb(MUTED))
        .tooltip(label)
}

/// 导航图标按钮：16px 图标，28px 点击区（组件的 Medium 档是 32px，这里收成 `CONTROL`）。
pub(crate) fn nav_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    icon_button(id, icon, label)
        .with_size(Size::Medium)
        .size(CONTROL)
}
