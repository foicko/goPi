//! The quantized line field: goPi's π mark rebuilt from vertical lines.
//!
//! The card is cut into a grid. Every cell samples a brightness from the mark
//! and a slow ambient wave, quantizes it to one of four levels and draws it as
//! a vertical segment 1, 2, 3 or 4 px wide. Widths never take values in
//! between, and runs of equal cells in a column merge into one quad.
//!
//! Motion has two parts, both skipped under the platform's reduce-motion
//! setting (`AnimationExt` then renders one static frame):
//! - a slow drift of the ambient wave, capped at a low frame rate because each
//!   frame re-renders the whole window;
//! - a decaying spring that pushes the mark sideways by up to 8 px when the
//!   pointer enters the card.

use std::time::Duration;

use gpui_kit::*;

use crate::theme::{ELECTRIC, INK, NIGHT, PALE, PAPER};

/// Line field cards belong to the light style and keep its 17 px card radius.
pub(crate) const RADIUS: Pixels = px(17.);

/// Column pitch and row height of the sampling grid, in px. The pitch leaves a
/// gap of at least 3 px next to the widest (4 px) line.
const PITCH: f32 = 7.;
const ROW: f32 = 7.;
const DRIFT: Duration = Duration::from_secs(18);
const DRIFT_FPS: f32 = 15.;
const SPRING: Duration = Duration::from_millis(900);
/// Peak displacement of the hover spring.
const SPRING_PX: f32 = 8.;

/// The three card backgrounds the style allows. A screen uses each at most
/// once.
#[derive(Clone, Copy, PartialEq)]
pub(crate) enum Surface {
    Pale,
    Electric,
    #[allow(dead_code)]
    Night,
}

impl Surface {
    pub(crate) fn bg(self) -> u32 {
        match self {
            Surface::Pale => PALE,
            Surface::Electric => ELECTRIC,
            Surface::Night => NIGHT,
        }
    }

    /// Lines take the card's contrast color: ink on light, paper on dark.
    pub(crate) fn ink(self) -> u32 {
        match self {
            Surface::Pale => INK,
            Surface::Electric | Surface::Night => PAPER,
        }
    }
}

/// A line field filling its parent. `pulse` counts pointer entries: each new
/// value replays the spring once.
pub(crate) fn field(id: impl Into<SharedString>, surface: Surface, pulse: usize) -> Div {
    let id: SharedString = id.into();
    let drift_id = SharedString::from(format!("{id}-drift"));
    div()
        .absolute()
        .inset_0()
        .child(div().size_full().with_animation(
            SharedString::from(format!("{id}-spring-{pulse}")),
            Animation::new(SPRING),
            move |el, t| {
                // A first render (pulse 0) must not kick.
                let push = if pulse == 0 { 0. } else { spring(t) };
                el.child(drift(drift_id.clone(), surface, push))
            },
        ))
}

fn drift(id: SharedString, surface: Surface, push: f32) -> impl IntoElement {
    div().size_full().with_animation(
        id,
        Animation::new(DRIFT).repeat().with_max_fps(DRIFT_FPS),
        move |el, phase| {
            el.child(
                canvas(
                    |_, _, _| (),
                    move |bounds, _, window, _| paint(bounds, surface, phase, push, window),
                )
                .size_full(),
            )
        },
    )
}

/// Displacement of a decaying spring that was hit at t = 0, normalized so its
/// first swing peaks at `SPRING_PX`.
fn spring(t: f32) -> f32 {
    // x(t) = A·e^(-4t)·sin(2.5πt) peaks at t ≈ 0.14, where it is 0.509·A.
    let a = SPRING_PX / 0.509;
    a * (-4. * t).exp() * (2.5 * std::f32::consts::PI * t).sin()
}

fn paint(bounds: Bounds<Pixels>, surface: Surface, phase: f32, push: f32, window: &mut Window) {
    let w = f32::from(bounds.size.width);
    let h = f32::from(bounds.size.height);
    if w < PITCH * 2. || h < ROW * 2. {
        return;
    }
    let ink = rgb(surface.ink());
    let mark = Mark::fit(w, h, push.round());
    let cols = (w / PITCH).floor() as usize;
    let rows = (h / ROW).ceil() as usize;
    // Center the columns so both edges keep the same margin.
    let x0 = ((w - cols as f32 * PITCH) / 2.).round();
    let r = f32::from(RADIUS);
    for c in 0..cols {
        let cx = x0 + (c as f32 + 0.5) * PITCH;
        let (top, bottom) = column_span(cx, w, h, r);
        let mut run: Option<(u8, f32)> = None;
        for row in 0..=rows {
            let y = row as f32 * ROW;
            let level = (row < rows).then(|| {
                let b = mark.brightness(cx, y + ROW / 2.).max(ambient(
                    cx / w,
                    (y + ROW / 2.) / h,
                    phase,
                ));
                quantize(b)
            });
            match (run, level) {
                (Some((l, _)), Some(n)) if l == n => {}
                _ => {
                    if let Some((l, start)) = run {
                        segment(bounds, cx, l, start.max(top), y.min(bottom), ink, window);
                    }
                    run = level.map(|l| (l, y));
                }
            }
        }
    }
}

/// Four levels only: brightness in [0, 1] maps to a width of 1, 2, 3 or 4 px.
fn quantize(b: f32) -> u8 {
    ((b.clamp(0., 0.999) * 4.).floor() as u8) + 1
}

fn segment(
    bounds: Bounds<Pixels>,
    cx: f32,
    width: u8,
    y0: f32,
    y1: f32,
    color: Rgba,
    window: &mut Window,
) {
    if y1 <= y0 {
        return;
    }
    let lw = width as f32;
    // Integer x and width keep every line on whole device-independent pixels.
    let x = (cx - lw / 2.).round();
    window.paint_quad(fill(
        Bounds::new(
            point(bounds.origin.x + px(x), bounds.origin.y + px(y0.round())),
            size(px(lw), px((y1 - y0).round())),
        ),
        color,
    ));
}

/// The vertical span a column may use inside the card's rounded corners, so
/// lines never poke past the curve that clips the card itself.
fn column_span(x: f32, w: f32, h: f32, r: f32) -> (f32, f32) {
    let d = if x < r {
        r - x
    } else if x > w - r {
        x - (w - r)
    } else {
        return (0., h);
    };
    let inset = r - (r * r - d.min(r).powi(2)).sqrt();
    (inset, h - inset)
}

/// A low, slowly moving wave so the field around the mark is not flat. It is
/// mostly the thinnest level and only crests into the second, so the mark
/// (drawn in the two widest levels) keeps its contrast.
fn ambient(u: f32, v: f32, phase: f32) -> f32 {
    use std::f32::consts::TAU;
    let wave = (TAU * (v * 1.1 + u * 0.4 - phase)).sin() * 0.5 + 0.5;
    0.05 + 0.25 * wave.powi(3)
}

/// The π mark as a union of boxes in card pixels.
struct Mark {
    boxes: [(f32, f32, f32, f32); 4],
    /// Distance over which brightness falls from the mark's edge to nothing.
    soft: f32,
}

impl Mark {
    fn fit(w: f32, h: f32, push: f32) -> Mark {
        let s = (w * 0.72).min(h * 0.6);
        let ox = (w - s) / 2. + push;
        let oy = h * 0.44 - s / 2.;
        let b = |x0: f32, y0: f32, x1: f32, y1: f32| {
            (ox + x0 * s, oy + y0 * s, ox + x1 * s, oy + y1 * s)
        };
        Mark {
            boxes: [
                b(0.04, 0.1, 0.96, 0.28),  // bar
                b(0.2, 0.2, 0.38, 0.92),   // left leg
                b(0.58, 0.2, 0.76, 0.78),  // right leg
                b(0.62, 0.74, 0.96, 0.92), // foot
            ],
            soft: PITCH * 2.,
        }
    }

    fn brightness(&self, x: f32, y: f32) -> f32 {
        let d = self
            .boxes
            .iter()
            .map(|&(x0, y0, x1, y1)| {
                let dx = (x0 - x).max(x - x1).max(0.);
                let dy = (y0 - y).max(y - y1).max(0.);
                (dx * dx + dy * dy).sqrt()
            })
            .fold(f32::MAX, f32::min);
        // Inside is the widest level; the edge steps down through 3 and 2.
        (1. - d / self.soft).max(0.).powf(0.8)
    }
}

#[cfg(test)]
mod tests {
    use super::{Mark, SPRING_PX, ambient, column_span, quantize, spring};

    #[test]
    fn quantizes_to_four_widths() {
        assert_eq!(quantize(-1.), 1);
        assert_eq!(quantize(0.), 1);
        assert_eq!(quantize(0.3), 2);
        assert_eq!(quantize(0.6), 3);
        assert_eq!(quantize(1.), 4);
        assert_eq!(quantize(7.), 4);
    }

    #[test]
    fn spring_peaks_at_eight_and_settles() {
        let peak = (0..=1000)
            .map(|i| spring(i as f32 / 1000.))
            .fold(0f32, f32::max);
        assert!((peak - SPRING_PX).abs() < 0.2, "peak {peak}");
        assert!(spring(1.).abs() < 0.3);
        assert_eq!(spring(0.), 0.);
    }

    #[test]
    fn ambient_stays_in_thin_levels() {
        for i in 0..50 {
            for j in 0..50 {
                let b = ambient(i as f32 / 50., j as f32 / 50., 0.3);
                assert!(quantize(b) <= 2, "{b}");
            }
        }
    }

    #[test]
    fn mark_core_is_widest() {
        let m = Mark::fit(322., 460., 0.);
        let (x0, y0, x1, y1) = m.boxes[0];
        assert_eq!(quantize(m.brightness((x0 + x1) / 2., (y0 + y1) / 2.)), 4);
        assert_eq!(m.brightness(1., 1.), 0.);
    }

    #[test]
    fn corners_shrink_column_span() {
        assert_eq!(column_span(100., 300., 400., 17.), (0., 400.));
        let (top, bottom) = column_span(1., 300., 400., 17.);
        assert!(top > 8. && (400. - bottom - top).abs() < 0.01);
    }
}
