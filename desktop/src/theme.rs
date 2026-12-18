//! The two looks of the desktop app and the switch between them.
//!
//! - Light: StyleKit's "Quantized Line Field" (量化线场, https://www.stylekit.top):
//!   paper canvas, ink text, hairlines, one colored field (Electric Blue),
//!   Detection Blue only as thin lines, serif headings, 17 / 12 / full radii.
//! - Dark: goPi's original neutral dark grays with one soft Go blue accent,
//!   sans headings and small radii, tuned for contrast.
//!
//! Every render reads the active palette through `pal()`, so switching only
//! needs a redraw. The flag is global because the whole app shares one look.

use std::sync::atomic::{AtomicBool, Ordering};

use gpui_kit::component::theme::{Theme, ThemeMode};
use gpui_kit::*;

// Fixed tokens of the Quantized Line Field style. Line fields use them
// directly; everything else goes through a `Palette`.
pub(crate) const PAPER: u32 = 0xfafaf8;
pub(crate) const INK: u32 = 0x202220;
pub(crate) const PALE: u32 = 0xeeeeeb;
pub(crate) const ELECTRIC: u32 = 0x2152e7;
pub(crate) const DETECTION: u32 = 0x267dff;
pub(crate) const SIGNAL: u32 = 0xec353e;
pub(crate) const NIGHT: u32 = 0x111212;
pub(crate) const HAIRLINE: u32 = 0xd9dbd5;
pub(crate) const ANNOTATION: u32 = 0x686b64;

/// Colors by role. `card` is a raised container (tool card, composer), `well`
/// a recessed area inside one (tool output, command preview), `bubble` the
/// user's message.
pub(crate) struct Palette {
    pub bg: u32,
    pub sidebar: u32,
    pub panel: u32,
    pub raised: u32,
    pub hover: u32,
    pub selected: u32,
    pub border: u32,
    pub border_strong: u32,
    pub text: u32,
    pub muted: u32,
    pub faint: u32,
    pub accent: u32,
    pub accent_fg: u32,
    /// Keyboard focus rings and drop targets.
    pub focus: u32,
    /// "Waiting for you": pending approvals.
    pub waiting: u32,
    pub ok: u32,
    pub warn: u32,
    pub danger: u32,
    pub card: u32,
    pub well: u32,
    pub bubble: u32,
    /// Base of scrollbar thumbs and overlays: the color that contrasts with
    /// the background.
    pub contrast: u32,
}

pub(crate) const LIGHT: Palette = Palette {
    bg: PAPER,
    sidebar: PAPER,
    panel: PALE,
    raised: PAPER,
    hover: PALE,
    selected: 0xe4e5e0,
    border: HAIRLINE,
    border_strong: 0xbec1b8,
    text: INK,
    muted: ANNOTATION,
    faint: 0x878a82,
    accent: ELECTRIC,
    accent_fg: PAPER,
    focus: DETECTION,
    waiting: DETECTION,
    // The style has no green: finished work stays monochrome.
    ok: INK,
    // Signal Red is the style's only alert color.
    warn: SIGNAL,
    danger: SIGNAL,
    card: PAPER,
    well: PALE,
    bubble: PALE,
    contrast: INK,
};

/// The original dark palette. Changes from it: faint text and borders were
/// raised for contrast (faint text is now 4.5:1 on the window), the window,
/// sidebar and well are separated by one step each, and focus has its own
/// visible ring.
pub(crate) const DARK: Palette = Palette {
    bg: 0x141416,
    sidebar: 0x18181b,
    panel: 0x1f1f23,
    raised: 0x26262c,
    hover: 0x25252a,
    selected: 0x303038,
    border: 0x2c2c33,
    border_strong: 0x3e3e47,
    text: 0xededf0,
    muted: 0xa6a6af,
    faint: 0x81818b,
    accent: 0x4cc3ec,
    accent_fg: 0x05171e,
    focus: 0x4cc3ec,
    waiting: 0xf2a65a,
    ok: 0x5ad19a,
    warn: 0xf2a65a,
    danger: 0xf07272,
    card: 0x1f1f23,
    well: 0x161618,
    bubble: 0x2a2a30,
    contrast: 0xffffff,
};

static DARK_ON: AtomicBool = AtomicBool::new(false);

pub(crate) fn is_dark() -> bool {
    DARK_ON.load(Ordering::Relaxed)
}

pub(crate) fn pal() -> &'static Palette {
    if is_dark() { &DARK } else { &LIGHT }
}

/// The user's choice, stored in desktop.json as `theme`.
#[derive(Clone, Copy, PartialEq, Debug)]
pub(crate) enum Preference {
    Light,
    Dark,
    System,
}

impl Preference {
    pub(crate) const ALL: [Preference; 3] =
        [Preference::Light, Preference::Dark, Preference::System];

    /// Unknown or missing values fall back to the light style.
    pub(crate) fn from_stored(value: Option<&str>) -> Preference {
        match value {
            Some("dark") => Preference::Dark,
            Some("system") => Preference::System,
            _ => Preference::Light,
        }
    }

    pub(crate) fn stored(self) -> &'static str {
        match self {
            Preference::Light => "light",
            Preference::Dark => "dark",
            Preference::System => "system",
        }
    }

    pub(crate) fn label(self) -> &'static str {
        match self {
            Preference::Light => "浅色 · 量化线场",
            Preference::Dark => "深色",
            Preference::System => "跟随系统",
        }
    }

    pub(crate) fn dark(self, window: &Window) -> bool {
        match self {
            Preference::Light => false,
            Preference::Dark => true,
            Preference::System => matches!(
                window.appearance(),
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            ),
        }
    }
}

/// Switches the look. Reloads the component library's stock colors for the
/// mode (inputs, menus, code highlighting) before laying the palette over
/// them. Returns whether anything changed.
pub(crate) fn set(dark: bool, window: Option<&mut Window>, cx: &mut App) -> bool {
    let changed = DARK_ON.swap(dark, Ordering::Relaxed) != dark;
    let mode = if dark {
        ThemeMode::Dark
    } else {
        ThemeMode::Light
    };
    // `Theme::change` resets the font size; keep the zoomed one.
    let font_size = Theme::global(cx).font_size;
    Theme::change(mode, window, cx);
    Theme::global_mut(cx).font_size = font_size;
    crate::ui::apply_theme(cx);
    cx.refresh_windows();
    changed
}

// Radii. Light: cards 17, inputs 12, buttons and nav rows fully round. Dark:
// the original small radii, made consistent.
pub(crate) fn card_radius() -> Pixels {
    px(if is_dark() { 10. } else { 17. })
}

pub(crate) fn input_radius() -> Pixels {
    px(12.)
}

pub(crate) fn button_radius() -> Pixels {
    if is_dark() { px(6.) } else { px(999.) }
}

/// Rows of lists and menus that can hold more than one line.
pub(crate) fn row_radius() -> Pixels {
    px(if is_dark() { 6. } else { 8. })
}

pub(crate) trait Shape: Styled + Sized {
    fn r_card(self) -> Self {
        self.rounded(card_radius())
    }
    fn r_input(self) -> Self {
        self.rounded(input_radius())
    }
    /// Buttons, chips and single-line nav rows.
    fn r_button(self) -> Self {
        self.rounded(button_radius())
    }
    fn r_row(self) -> Self {
        self.rounded(row_radius())
    }
    /// Emphasis weight: the light style uses only 400 and 500.
    fn strong(self) -> Self {
        self.font_weight(if is_dark() {
            FontWeight::SEMIBOLD
        } else {
            FontWeight::MEDIUM
        })
    }
}

impl<T: Styled> Shape for T {}

/// The one elevation, for hovered cards and floating panels. Light: the
/// style's 8% ink shadow; resting surfaces carry none. Dark: a deeper shadow,
/// since a faint one disappears on a dark window.
pub(crate) fn lift() -> Vec<BoxShadow> {
    let (color, y, blur) = if is_dark() {
        (hsla(0., 0., 0., 0.45), 10., 28.)
    } else {
        (hsla(120. / 360., 0.03, 0.13, 0.08), 12., 32.)
    };
    vec![BoxShadow {
        color,
        offset: point(px(0.), px(y)),
        blur_radius: px(blur),
        spread_radius: px(0.),
        inset: false,
    }]
}

#[cfg(test)]
mod tests {
    use super::{DARK, LIGHT, Preference};

    fn luminance(c: u32) -> f64 {
        let ch = |shift: u32| {
            let v = f64::from((c >> shift) & 0xff) / 255.;
            if v <= 0.03928 {
                v / 12.92
            } else {
                ((v + 0.055) / 1.055).powf(2.4)
            }
        };
        0.2126 * ch(16) + 0.7152 * ch(8) + 0.0722 * ch(0)
    }

    fn contrast(a: u32, b: u32) -> f64 {
        let (x, y) = (luminance(a), luminance(b));
        (x.max(y) + 0.05) / (x.min(y) + 0.05)
    }

    #[test]
    fn text_is_readable_in_both_palettes() {
        for p in [&LIGHT, &DARK] {
            for surface in [p.bg, p.sidebar, p.card] {
                assert!(contrast(p.text, surface) >= 7., "text {:06x}", surface);
                assert!(contrast(p.muted, surface) >= 4.5, "muted {:06x}", surface);
            }
            assert!(contrast(p.faint, p.bg) >= 3., "faint");
            assert!(contrast(p.accent_fg, p.accent) >= 4.5, "accent");
        }
        assert!(contrast(DARK.faint, DARK.bg) >= 4.5);
    }

    #[test]
    fn preference_round_trips() {
        for p in Preference::ALL {
            assert_eq!(Preference::from_stored(Some(p.stored())), p);
        }
        assert_eq!(Preference::from_stored(None), Preference::Light);
        assert_eq!(Preference::from_stored(Some("x")), Preference::Light);
    }
}
