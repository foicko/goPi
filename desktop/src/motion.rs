//! Small, shared motion primitives isolated in their own GPUI entities.
//!
//! Each animated indicator lives in a tiny dedicated `Render` entity cached on
//! `Indicators`, so animation frames only repaint that indicator instead of
//! re-rendering the root window, sidebar, thread, or composer. All animations
//! respect the platform's reduce-motion setting through `AnimationExt`, once
//! `main` has copied it into the app with `system_prefers_reduced`.

use std::cell::RefCell;
use std::collections::HashMap;
use std::time::Duration;

use gpui_kit::assets::IconName;
use gpui_kit::*;

use crate::scale::{DOT, icon_sm};

struct SpinnerView {
    id: SharedString,
    color: u32,
}

impl Render for SpinnerView {
    fn render(&mut self, _window: &mut Window, _cx: &mut Context<Self>) -> impl IntoElement {
        icon_sm(IconName::LoaderCircle)
            .text_color(rgb(self.color))
            .with_animation(
                self.id.clone(),
                Animation::new(Duration::from_millis(900)).repeat(),
                |icon, t| icon.transform(Transformation::rotate(percentage(t))),
            )
    }
}

#[derive(Clone, PartialEq, Eq)]
enum PulseKind {
    Dot(u32),
    Label(SharedString),
}

struct PulseView {
    id: SharedString,
    kind: PulseKind,
}

impl Render for PulseView {
    fn render(&mut self, _window: &mut Window, _cx: &mut Context<Self>) -> impl IntoElement {
        let content = match &self.kind {
            PulseKind::Dot(color) => div().flex_none().size(DOT).rounded_full().bg(rgb(*color)),
            PulseKind::Label(text) => div().flex_none().child(text.clone()),
        };
        content.with_animation(
            self.id.clone(),
            Animation::new(Duration::from_millis(1500))
                .repeat()
                .with_easing(pulsating_between(0.35, 1.)),
            |el, t| el.opacity(t),
        )
    }
}

/// Caches isolated spinner and pulse indicator entities by stable key so parent
/// re-renders reuse running animations without leaking entities.
#[derive(Default)]
pub(crate) struct Indicators {
    spinners: RefCell<HashMap<SharedString, (u32, Entity<SpinnerView>)>>,
    pulses: RefCell<HashMap<SharedString, (PulseKind, Entity<PulseView>)>>,
}

impl Indicators {
    /// A rotating loader icon in its own entity.
    pub(crate) fn spinner(
        &self,
        id: impl Into<SharedString>,
        color: u32,
        cx: &mut App,
    ) -> AnyElement {
        let id = id.into();
        let mut map = self.spinners.borrow_mut();
        if let Some((cached, entity)) = map.get_mut(&id) {
            if *cached != color {
                *cached = color;
                entity.update(cx, |view, cx| {
                    view.color = color;
                    cx.notify();
                });
            }
            return entity.clone().into_any_element();
        }
        let view_id = id.clone();
        let entity = cx.new(|_| SpinnerView { id: view_id, color });
        map.insert(id, (color, entity.clone()));
        entity.into_any_element()
    }

    /// A breathing status dot in its own entity.
    pub(crate) fn pulse_dot(
        &self,
        id: impl Into<SharedString>,
        color: u32,
        cx: &mut App,
    ) -> AnyElement {
        self.pulse(id.into(), PulseKind::Dot(color), cx)
    }

    /// A breathing text label in its own entity.
    pub(crate) fn pulse_label(
        &self,
        id: impl Into<SharedString>,
        label: impl Into<SharedString>,
        cx: &mut App,
    ) -> AnyElement {
        self.pulse(id.into(), PulseKind::Label(label.into()), cx)
    }

    pub(crate) fn forget_workspace(&self, id: u64) {
        let pulse_key = SharedString::from(format!("ws-pulse-{id}"));
        let spin_key = SharedString::from(format!("sessions-loading-{id}"));
        self.pulses.borrow_mut().remove(&pulse_key);
        self.spinners.borrow_mut().remove(&spin_key);
    }

    fn pulse(&self, id: SharedString, kind: PulseKind, cx: &mut App) -> AnyElement {
        let mut map = self.pulses.borrow_mut();
        if let Some((cached, entity)) = map.get_mut(&id) {
            if *cached != kind {
                *cached = kind.clone();
                entity.update(cx, |view, cx| {
                    view.kind = kind;
                    cx.notify();
                });
            }
            return entity.clone().into_any_element();
        }
        let view_id = id.clone();
        let entity = cx.new(|_| PulseView {
            id: view_id,
            kind: kind.clone(),
        });
        map.insert(id, (kind, entity.clone()));
        entity.into_any_element()
    }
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
