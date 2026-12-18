use gpui_kit::assets::IconName;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::{Icon, Sizable, Size};
use gpui_kit::*;

use crate::theme::{is_dark, pal};

// Sizes are rems on a 16 px root.
// Light (Quantized Line Field): 14 / 13 / 12 px sans, 11 px mono, 24 / 32 / 48 px serif.
// Dark (macOS Vibrancy): 17 / 15 / 13 / 11 px sans, 11 px mono, 24 / 32 / 40 px Georgia serif.
const TEXT_TITLE: Rems = rems(1.125);
const TEXT_SUBHEADING_DARK: Rems = rems(1.0625);
const TEXT_BODY: Rems = rems(0.875);
const TEXT_BODY_DARK: Rems = rems(0.9375);
const TEXT_LABEL: Rems = rems(0.8125);
const TEXT_META: Rems = rems(0.75);
const TEXT_COORD: Rems = rems(0.6875);
const SERIF_SM: Rems = rems(1.5);
const SERIF_MD: Rems = rems(2.);
const SERIF_LG: Rems = rems(3.);
const SERIF_LG_DARK: Rems = rems(2.5);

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
        self.text_size(if is_dark() {
            TEXT_SUBHEADING_DARK
        } else {
            TEXT_TITLE
        })
    }
    fn text_body(self) -> Self {
        self.text_size(if is_dark() {
            TEXT_BODY_DARK
        } else {
            TEXT_BODY
        })
    }
    fn text_label(self) -> Self {
        self.text_size(TEXT_LABEL)
    }
    fn text_meta(self) -> Self {
        self.text_size(TEXT_META)
    }
    /// The display face: Georgia (with CJK serif fallback) in both looks.
    fn serif(mut self) -> Self {
        let style = self.text_style();
        style.font_family = Some(SERIF.into());
        style.font_fallbacks = Some(FontFallbacks::from_fonts(
            SERIF_CJK.iter().map(|s| s.to_string()).collect(),
        ));
        style.font_weight = Some(FontWeight::NORMAL);
        self
    }
    fn heading_sm(self) -> Self {
        let lh = if is_dark() { 1.25 } else { 1.2 };
        self.serif().text_size(SERIF_SM).line_height(relative(lh))
    }
    fn heading(self) -> Self {
        let lh = if is_dark() { 1.25 } else { 1.15 };
        self.serif().text_size(SERIF_MD).line_height(relative(lh))
    }
    fn heading_lg(self) -> Self {
        if is_dark() {
            self.serif()
                .font_weight(FontWeight::BOLD)
                .text_size(SERIF_LG_DARK)
                .line_height(relative(1.15))
        } else {
            self.serif()
                .text_size(SERIF_LG)
                .line_height(relative(1.1))
        }
    }
    /// The goPi wordmark in the title bar.
    fn wordmark(self) -> Self {
        let size = if is_dark() {
            TEXT_BODY_DARK
        } else {
            rems(1.375)
        };
        self.serif().text_size(size)
    }
    fn mono(self) -> Self {
        self.font_family(MONO)
    }
    /// Coordinates, parameters and measurements: 11 px mono.
    fn coord(self) -> Self {
        let d = self.mono().text_size(TEXT_COORD).line_height(relative(1.4));
        if is_dark() {
            d.font_weight(FontWeight::MEDIUM)
        } else {
            d
        }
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
