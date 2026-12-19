use super::*;

pub(super) fn action(t: &ToolView) -> String {
    let verb = match t.name.as_str() {
        "read" => "读取",
        "edit" => "修改",
        "write" => "写入",
        "grep" | "search" => "搜索",
        "find" | "glob" => "查找",
        "ls" => "列出",
        "bash" | "powershell" => "运行",
        "ask_user" => "提问",
        "process" => "管理进程",
        _ => return t.name.clone(),
    };
    match t.status {
        ToolStatus::Running => format!("正在{verb}"),
        ToolStatus::Success => format!("已{verb}"),
        _ => verb.to_string(),
    }
}
pub(super) fn outcome(t: &ToolView) -> Option<String> {
    if !matches!(t.name.as_str(), "powershell" | "bash") || t.background.is_some() {
        return None;
    }
    if t.status == ToolStatus::Success {
        return Some("退出码 0".into());
    }
    if t.status != ToolStatus::Error {
        return None;
    }
    let last = t.result_text.lines().last()?.trim();
    if last.starts_with("Command timed out") {
        return Some("已超时".into());
    }
    if last == "Command aborted" {
        return Some("已取消".into());
    }
    let code = last
        .strip_prefix("Command exited with code ")?
        .parse::<i32>()
        .ok()?;
    Some(format!("退出码 {code}"))
}

// Parse SGR foreground spans only. Terminal controls never reach the OS.
fn ansi(text: &str) -> (String, Vec<(std::ops::Range<usize>, HighlightStyle)>) {
    let mut plain = String::new();
    let mut spans = vec![];
    let mut color = None;
    let mut start = 0;
    let mut chars = text.chars().peekable();
    while let Some(c) = chars.next() {
        if c != '\x1b' {
            plain.push(c);
            continue;
        }
        if chars.next_if_eq(&'[').is_none() {
            continue;
        }
        let mut params = String::new();
        for ch in chars.by_ref() {
            if ('@'..='~').contains(&ch) {
                if ch == 'm' {
                    if let Some(rgb_value) = color
                        && start < plain.len()
                    {
                        spans.push((
                            start..plain.len(),
                            HighlightStyle {
                                color: Some(rgb(rgb_value).into()),
                                ..Default::default()
                            },
                        ));
                    }
                    start = plain.len();
                    for code in params.split(';') {
                        let code = code.parse::<usize>().unwrap_or(0);
                        match code {
                            0 | 39 => color = None,
                            30..=37 | 90..=97 => {
                                color = Some(
                                    [
                                        0x808080, 0xe05c5c, 0x39a96b, 0xcc962a, 0x548be5, 0xb074ce,
                                        0x329dad, 0x999999,
                                    ][code % 10],
                                )
                            }
                            _ => {}
                        }
                    }
                }
                break;
            }
            params.push(ch);
        }
    }
    if let Some(value) = color
        && start < plain.len()
    {
        spans.push((
            start..plain.len(),
            HighlightStyle {
                color: Some(rgb(value).into()),
                ..Default::default()
            },
        ));
    }
    (plain, spans)
}
pub(super) fn output(id: String, text: &str, failed: bool) -> AnyElement {
    let (plain, spans) = ansi(text);
    div()
        .id(SharedString::from(id))
        .max_h(rems(16.))
        .overflow_y_scroll()
        .mono()
        .text_label()
        .text_color(rgb(if failed { pal().danger } else { pal().text }))
        .child(StyledText::new(plain).with_highlights(spans))
        .into_any_element()
}
#[cfg(test)]
mod tests {
    #[test]
    fn sgr_uses_utf8_boundaries() {
        let (s, r) = super::ansi("甲\x1b[31m错\x1b[0m ok");
        assert_eq!(s, "甲错 ok");
        assert_eq!(&s[r[0].0.clone()], "错");
    }
}
