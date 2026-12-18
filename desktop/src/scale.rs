use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::{Icon, Sizable, Size};
use gpui_kit::*;

use crate::theme::{is_dark, pal};

// Sizes are rems on a 16 px root: Inter's 14 / 13 / 12 px, the mono
// coordinate size of 11 px, and Instrument Serif's 24 / 32 / 48 px headings.
const TEXT_TITLE: Rems = rems(1.125);
const TEXT_BODY: Rems = rems(0.875);
const TEXT_LABEL: Rems = rems(0.8125);
const TEXT_META: Rems = rems(0.75);
const TEXT_COORD: Rems = rems(0.6875);
const SERIF_SM: Rems = rems(1.5);
const SERIF_MD: Rems = rems(2.);
const SERIF_LG: Rems = rems(3.);
// The dark look keeps the original sans headings, one step apart.
const SANS_SM: Rems = rems(1.);
const SANS_MD: Rems = rems(1.25);
const SANS_LG: Rems = rems(1.5);

/// The three type layers. Instrument Serif, Inter and JetBrains Mono are not
/// bundled, so each uses the style's named substitute that Windows ships:
/// Georgia (CJK falls back to a serif Song face), the system UI face, and
/// Consolas. GPUI cannot track letters, so the style's tracking is not applied.
pub(crate) const SERIF: &str = "Georgia";
const SERIF_CJK: [&str; 2] = ["Noto Serif SC", "SimSun"];
pub(crate) const MONO: &str = "Consolas";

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
    /// The display face: the light style's serif at regular weight, or
    /// semibold UI sans in the dark look.
    fn serif(mut self) -> Self {
        let style = self.text_style();
        if is_dark() {
            style.font_weight = Some(FontWeight::SEMIBOLD);
            return self;
        }
        style.font_family = Some(SERIF.into());
        style.font_fallbacks = Some(FontFallbacks::from_fonts(
            SERIF_CJK.iter().map(|s| s.to_string()).collect(),
        ));
        style.font_weight = Some(FontWeight::NORMAL);
        self
    }
    fn heading_sm(self) -> Self {
        let size = if is_dark() { SANS_SM } else { SERIF_SM };
        self.serif().text_size(size).line_height(relative(1.2))
    }
    fn heading(self) -> Self {
        let size = if is_dark() { SANS_MD } else { SERIF_MD };
        self.serif().text_size(size).line_height(relative(1.15))
    }
    fn heading_lg(self) -> Self {
        let size = if is_dark() { SANS_LG } else { SERIF_LG };
        self.serif().text_size(size).line_height(relative(1.1))
    }
    /// The goPi wordmark in the title bar.
    fn wordmark(self) -> Self {
        let size = if is_dark() { TEXT_BODY } else { rems(1.375) };
        self.serif().text_size(size)
    }
    fn mono(self) -> Self {
        self.font_family(MONO)
    }
    /// Coordinates, parameters and measurements: 11 px mono.
    fn coord(self) -> Self {
        self.mono().text_size(TEXT_COORD).line_height(relative(1.4))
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
        .text_color(rgb(pal().muted))
        .tooltip(label)
}

pub(crate) fn nav_button(id: impl Into<ElementId>, icon: IconName, label: &'static str) -> Button {
    icon_button(id, icon, label)
        .with_size(Size::Medium)
        .size(CONTROL)
}
