//! 时间和文件名仅用于展示，不改变会话身份。
use time::{OffsetDateTime, UtcOffset};

fn local(ms: i64) -> Option<OffsetDateTime> {
    if ms <= 0 {
        return None;
    }
    let at = OffsetDateTime::from_unix_timestamp_nanos(ms as i128 * 1_000_000).ok()?;
    Some(at.to_offset(UtcOffset::local_offset_at(at).unwrap_or(UtcOffset::UTC)))
}

pub fn clock(ms: i64) -> String {
    local(ms)
        .map(|t| format!("{:02}:{:02}", t.hour(), t.minute()))
        .unwrap_or_default()
}

pub fn modified(ms: i64) -> String {
    let Some(at) = local(ms) else {
        return String::new();
    };
    let now = OffsetDateTime::now_local().unwrap_or_else(|_| OffsetDateTime::now_utc());
    relative(at, now)
}

fn relative(at: OffsetDateTime, now: OffsetDateTime) -> String {
    let days = (now.date() - at.date()).whole_days();
    match days {
        0 if (now - at).whole_seconds() < 60 => "刚刚".into(),
        0 => format!("{:02}:{:02}", at.hour(), at.minute()),
        1 => "昨天".into(),
        _ if now.year() == at.year() => format!("{:02}/{:02}", at.month() as u8, at.day()),
        _ => format!(
            "{:02}/{:02}/{:02}",
            at.year() % 100,
            at.month() as u8,
            at.day()
        ),
    }
}

pub fn export_name(title: &str) -> String {
    let raw: String = title
        .trim()
        .chars()
        .take(72)
        .map(|c| {
            if c.is_control() || r#"<>:"/\|?*"#.contains(c) {
                '_'
            } else {
                c
            }
        })
        .collect();
    let mut stem = raw.trim_matches([' ', '.']);
    if stem.to_ascii_lowercase().ends_with(".md") {
        stem = stem[..stem.len() - 3].trim_end_matches([' ', '.']);
    }
    if stem.is_empty() {
        return "goPi.md".into();
    }
    let base = stem
        .split('.')
        .next()
        .unwrap_or_default()
        .trim_end()
        .to_ascii_uppercase();
    let reserved = matches!(base.as_str(), "CON" | "PRN" | "AUX" | "NUL")
        || ["COM", "LPT"].iter().any(|prefix| {
            base.strip_prefix(prefix)
                .is_some_and(|n| n.len() == 1 && n.as_bytes()[0].is_ascii_digit())
        });
    format!("{}{stem}.md", if reserved { "_" } else { "" })
}

#[cfg(test)]
mod tests {
    use super::{OffsetDateTime, export_name, relative};
    #[test]
    fn safe_names() {
        assert_eq!(export_name(".."), "goPi.md");
        assert_eq!(export_name("NUL.md"), "_NUL.md");
        assert_eq!(export_name(" 代码/调试:测试.MD "), "代码_调试_测试.md");
    }
    #[test]
    fn midnight_is_yesterday() {
        let now = OffsetDateTime::from_unix_timestamp(86400).unwrap();
        assert_eq!(relative(now - time::Duration::SECOND, now), "昨天");
        assert_eq!(relative(now, now), "刚刚");
    }
}

// GPUI 已把系统缩放换算成逻辑像素。仅在横向和纵向空间都够时增加尺寸，
// 避免高 DPI 小窗口或横向分屏出现二次放大。
#[derive(Clone, Copy, Debug, PartialEq)]
pub(crate) struct Metrics {
    pub extra: f32,
    pub sidebar: f32,
    pub rail: f32,
    pub column: f32,
}

impl Metrics {
    pub fn for_window(window: &gpui_kit::Window) -> Self {
        let size = window.viewport_size();
        Self::new(size.width.into(), size.height.into())
    }

    fn new(width: f32, height: f32) -> Self {
        let extra = [(1400., 780.), (1660., 900.), (2040., 1080.), (2520., 1360.)]
            .into_iter()
            .filter(|&(w, h)| width >= w && height >= h)
            .count() as f32;
        Self {
            extra,
            sidebar: 260. + extra * 20.,
            rail: 44. + extra * 2.,
            column: 860. + extra * 68.,
        }
    }
    pub fn left(self, collapsed: bool) -> f32 {
        if collapsed { self.rail } else { self.sidebar }
    }
}

#[cfg(test)]
mod layout_tests {
    use super::Metrics;
    #[test]
    fn logical_size_controls_density() {
        let standard = Metrics::new(1280., 820.);
        assert_eq!(standard, Metrics::new(3840. / 3., 2160. / 3.));
        assert_eq!(standard, Metrics::new(2200., 650.));
        assert_eq!(standard, Metrics::new(780., 580.));
        let mut previous = standard;
        for (width, height) in [
            (1440., 810.),
            (1920., 1080.),
            (2160., 1200.),
            (2560., 1440.),
        ] {
            let m = Metrics::new(width, height);
            assert!(m.column > previous.column && m.sidebar > previous.sidebar);
            assert!(m.left(false) + m.column < width);
            assert!(m.left(true) < m.left(false));
            previous = m;
        }
        assert_eq!(previous, Metrics::new(3840., 2160.));
    }
}
