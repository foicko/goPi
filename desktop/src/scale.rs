use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::{Icon, Sizable, Size};
use gpui_kit::*;

use crate::ui::MUTED;

const TEXT_TITLE: Rems = rems(1.125);
const TEXT_BODY: Rems = rems(0.875);
const TEXT_LABEL: Rems = rems(0.8125);
const TEXT_META: Rems = rems(0.75);

pub(crate) const CONTROL_SM: Rems = rems(1.5);
pub(crate) const CONTROL: Rems = rems(1.75);
pub(crate) const ROW: Rems = rems(2.);
pub(crate) const DOT: Rems = rems(0.4375);
pub(crate) const LOGO: Rems = rems(1.125);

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

pub(crate) fn icon_sm(icon: IconName) -> Icon {
    Icon::new(icon).with_size(Size::Small)
}

pub(crate) fn icon_md(icon: IconName) -> Icon {
    Icon::new(icon).with_size(Size::Medium)
}

pub(crate) fn icon_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    Button::new(id)
        .icon(icon)
        .ghost()
        .with_size(Size::Small)
        .text_color(rgb(MUTED))
        .tooltip(label)
}

pub(crate) fn nav_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    icon_button(id, icon, label)
        .with_size(Size::Medium)
        .size(CONTROL)
}
