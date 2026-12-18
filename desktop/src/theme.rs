//! The two looks of the desktop app and the switch between them.
//!
//! - Light: StyleKit's "Quantized Line Field" (量化线场, https://www.stylekit.top):
//!   paper canvas, ink text, hairlines, one colored field (Electric Blue),
//!   Detection Blue only as thin lines, serif headings, 17 / 12 / full radii.
//! - Dark: StyleKit's "macOS Vibrancy" (macOS 毛玻璃, https://www.stylekit.top):
//!   three dark grey layers (#1c1c1e, #2c2c2e, #3a3a3c), 80% translucent
//!   vibrancy sidebar over blurred window backdrop, 1 px 8–12% white hairlines,
//!   Apple system accent colors, Georgia serif headings, 10 / 6 / 6 / 14 radii.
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

// Fixed tokens of the macOS Vibrancy dark style.
pub(crate) const DEEPEST: u32 = 0x1c1c1e;
pub(crate) const MID: u32 = 0x2c2c2e;
pub(crate) const LIGHT_GREY: u32 = 0x3a3a3c;
pub(crate) const SYS_BLUE: u32 = 0x0a84ff;
/// System Blue with +8% lightness (hover) and -10% lightness (active).
pub(crate) const SYS_BLUE_HOVER: u32 = 0x3399ff;
pub(crate) const SYS_BLUE_ACTIVE: u32 = 0x006bd6;
pub(crate) const SYS_GREEN: u32 = 0x30d158;
pub(crate) const SYS_ORANGE: u32 = 0xff9f0a;
pub(crate) const SYS_RED: u32 = 0xff453a;

/// macOS Vibrancy dark palette. Solid fields hold the pre-composited values on
/// `DEEPEST`; translucent sidebar, hairlines and selection tints are exposed by
/// helper functions below so they blend cleanly over any surface or backdrop.
pub(crate) const DARK: Palette = Palette {
    bg: DEEPEST,
    sidebar: DEEPEST,
    panel: MID,
    raised: LIGHT_GREY,
    hover: 0x343436,
    selected: 0x192f47,
    border: 0x333335,
    border_strong: 0x39393c,
    text: 0xebebec,
    muted: 0xa1a1a6,
    faint: 0x8e8e93,
    accent: SYS_BLUE,
    accent_fg: 0xffffff,
    focus: SYS_BLUE,
    waiting: SYS_ORANGE,
    ok: SYS_GREEN,
    warn: SYS_ORANGE,
    danger: SYS_RED,
    card: MID,
    well: DEEPEST,
    bubble: MID,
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
            Preference::Dark => "深色 · macOS 毛玻璃",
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
    let background = window_background(dark);
    if let Some(w) = window.as_deref() {
        w.set_background_appearance(background);
    }
    Theme::change(mode, window, cx);
    Theme::global_mut(cx).font_size = font_size;
    crate::ui::apply_theme(cx);
    cx.refresh_windows();
    changed
}

/// Window backdrop material for the active theme. The dark style requests
/// system-level blur (Acrylic on Windows) so translucent surfaces show depth.
pub(crate) fn window_background(dark: bool) -> WindowBackgroundAppearance {
    if dark {
        WindowBackgroundAppearance::Blurred
    } else {
        WindowBackgroundAppearance::Opaque
    }
}

/// Color with an explicit alpha byte, for translucent layers and hairlines.
pub(crate) fn with_alpha(color: u32, alpha: u8) -> Rgba {
    rgba((color << 8) | alpha as u32)
}

/// Sidebar fill: 80% opaque `DEEPEST` over the blurred backdrop in dark mode,
/// solid paper in light mode.
pub(crate) fn sidebar_bg() -> Rgba {
    if is_dark() {
        with_alpha(DEEPEST, 0xcc)
    } else {
        rgb(pal().sidebar)
    }
}

/// Standard 1 px divider: 10% white in dark mode, solid hairline in light mode.
pub(crate) fn hairline() -> Rgba {
    if is_dark() {
        with_alpha(0xffffff, 0x1a)
    } else {
        rgb(pal().border)
    }
}

/// Subtle 1 px divider (between list rows): 8% white in dark mode.
pub(crate) fn hairline_subtle() -> Rgba {
    if is_dark() {
        with_alpha(0xffffff, 0x14)
    } else {
        rgb(pal().border)
    }
}

/// Sidebar hover fill: 8% white in dark mode.
pub(crate) fn sidebar_hover_bg() -> Rgba {
    if is_dark() {
        with_alpha(0xffffff, 0x14)
    } else {
        rgb(pal().hover)
    }
}

/// Selected row fill: 18% System Blue in dark mode.
pub(crate) fn selected_bg() -> Rgba {
    if is_dark() {
        with_alpha(SYS_BLUE, 0x2e)
    } else {
        rgb(pal().selected)
    }
}

/// Segmented control track fill: 6% white in dark mode.
pub(crate) fn segment_track_bg() -> Rgba {
    if is_dark() {
        with_alpha(0xffffff, 0x0f)
    } else {
        rgb(pal().bg)
    }
}

// Radii. Light: cards 17, inputs 12, buttons and nav rows fully round. Dark
// (macOS Vibrancy): cards 10, buttons/inputs 6, panels 14 (never above 14).
pub(crate) fn card_radius() -> Pixels {
    px(if is_dark() { 10. } else { 17. })
}

pub(crate) fn panel_radius() -> Pixels {
    px(if is_dark() { 14. } else { 17. })
}

pub(crate) fn input_radius() -> Pixels {
    px(if is_dark() { 6. } else { 12. })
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
    fn r_panel(self) -> Self {
        self.rounded(panel_radius())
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

/// Elevation for popovers and floating panels. Light: 8% ink shadow. Dark:
/// macOS Vibrancy popover shadow (`0 12px 32px rgba(0,0,0,0.55)`).
pub(crate) fn lift() -> Vec<BoxShadow> {
    let (color, y, blur) = if is_dark() {
        (hsla(0., 0., 0., 0.55), 12., 32.)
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

/// Elevation for floating panels (approval, question, popover menus) in dark
/// mode: `0 1px 0 rgba(255,255,255,0.08) inset, 0 20px 48px rgba(0,0,0,0.5)`.
pub(crate) fn panel_shadow() -> Vec<BoxShadow> {
    if !is_dark() {
        return lift();
    }
    vec![
        BoxShadow {
            color: hsla(0., 0., 1., 0.08),
            offset: point(px(0.), px(1.)),
            blur_radius: px(0.),
            spread_radius: px(0.),
            inset: true,
        },
        BoxShadow {
            color: hsla(0., 0., 0., 0.5),
            offset: point(px(0.), px(20.)),
            blur_radius: px(48.),
            spread_radius: px(0.),
            inset: false,
        },
    ]
}

/// Subtle top highlight on the active segment in dark mode.
pub(crate) fn segment_shadow() -> Vec<BoxShadow> {
    if !is_dark() {
        return Vec::new();
    }
    vec![BoxShadow {
        color: hsla(0., 0., 1., 0.06),
        offset: point(px(0.), px(1.)),
        blur_radius: px(0.),
        spread_radius: px(0.),
        inset: true,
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
        }
        assert!(contrast(LIGHT.accent_fg, LIGHT.accent) >= 4.5, "light accent");
        // #0a84ff with white text is the spec's exact macOS System Button pair
        // (3.65:1, passes WCAG AA 3:1 for UI components / bold 13-14px labels).
        assert!(contrast(DARK.accent_fg, DARK.accent) >= 3., "dark accent");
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
