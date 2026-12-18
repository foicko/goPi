//! Small, shared motion primitives.
//!
//! The whole window is one view, so every animation frame re-renders all of it.
//! Looping animations are therefore capped well below the display rate and are
//! only rendered while something is actually in progress. All of them respect
//! the platform's reduce-motion setting through `AnimationExt`, once `main`
//! has copied it into the app with `system_prefers_reduced`.

use std::time::Duration;

use gpui_kit::assets::IconName;
use gpui_kit::*;

use crate::scale::icon_sm;

const LOOP_FPS: f32 = 30.;

/// Fades an element in while it rises a few pixels into place. Used for
/// popovers and panels that appear on demand; the element id decides when the
/// animation replays, so give each distinct panel its own id.
pub(crate) fn rise(id: impl Into<ElementId>, el: Div) -> AnimationElement<Div> {
    el.relative().with_animation(
        id,
        Animation::new(Duration::from_millis(170)).with_easing(ease_out_quint()),
        |el, t| el.opacity(t).top(px(6. * (1. - t))),
    )
}

/// Fades an element in without moving it.
pub(crate) fn fade(id: impl Into<ElementId>, el: Div) -> AnimationElement<Div> {
    el.with_animation(
        id,
        Animation::new(Duration::from_millis(220)).with_easing(ease_out_quint()),
        |el, t| el.opacity(t),
    )
}

/// A slow breathing pulse for "work in progress" dots and labels.
pub(crate) fn pulse(id: impl Into<ElementId>, el: Div) -> AnimationElement<Div> {
    el.with_animation(
        id,
        Animation::new(Duration::from_millis(1500))
            .repeat()
            .with_max_fps(LOOP_FPS)
            .with_easing(pulsating_between(0.35, 1.)),
        |el, t| el.opacity(t),
    )
}

/// A rotating loader icon.
pub(crate) fn spinner(id: impl Into<ElementId>, color: u32) -> impl IntoElement {
    icon_sm(IconName::LoaderCircle)
        .text_color(rgb(color))
        .with_animation(
            id,
            Animation::new(Duration::from_millis(900))
                .repeat()
                .with_max_fps(LOOP_FPS),
            |icon, t| icon.transform(Transformation::rotate(percentage(t))),
        )
}

/// Whether the user turned animations off in the system settings (Windows:
/// Settings > Accessibility > Visual effects > Animation effects).
#[cfg(windows)]
pub(crate) fn system_prefers_reduced() -> bool {
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        SPI_GETCLIENTAREAANIMATION, SystemParametersInfoW,
    };
    let mut enabled: i32 = 1;
    // SAFETY: SPI_GETCLIENTAREAANIMATION writes one BOOL through the pointer.
    let ok = unsafe {
        SystemParametersInfoW(
            SPI_GETCLIENTAREAANIMATION,
            0,
            (&mut enabled as *mut i32).cast(),
            0,
        )
    };
    ok != 0 && enabled == 0
}

#[cfg(not(windows))]
pub(crate) fn system_prefers_reduced() -> bool {
    false
}
