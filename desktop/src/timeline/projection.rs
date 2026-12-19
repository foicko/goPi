use super::{Block, Item, Range, SessionView, ToolStatus};
#[derive(Debug, PartialEq)]
pub struct Row {
    pub parts: Vec<(usize, Range<usize>)>,
    pub(super) activity: bool,
}

impl Row {
    pub fn summary(&self, view: &SessionView) -> Option<String> {
        if !self.activity || (self.parts.len() == 1 && self.parts[0].1.len() < 2) {
            return None;
        }
        let mut active = None;
        let mut steps = 0;
        let mut thinking = 0;
        let mut commands = 0;
        let mut tools = 0;
        let mut reads = 0;
        let mut files = std::collections::HashSet::new();
        for (i, range) in &self.parts {
            let Item::Assistant { blocks, .. } = &view.items[*i] else {
                continue;
            };
            for block in &blocks[range.clone()] {
                match block {
                    Block::Thinking { text, done } => {
                        if *done && text.trim().is_empty() {
                            continue;
                        }
                        if !done {
                            active = Some("正在思考".to_string());
                        }
                        thinking += 1;
                    }
                    Block::Tool { tool_call_id } => {
                        let t = view.tools.get(tool_call_id)?;
                        if matches!(t.status, ToolStatus::Running | ToolStatus::Pending) {
                            let target = t.args["command"]
                                .as_str()
                                .or_else(|| t.args["path"].as_str())
                                .unwrap_or(&t.name);
                            active = Some(format!(
                                "正在执行 {}",
                                target
                                    .lines()
                                    .next()
                                    .unwrap_or_default()
                                    .chars()
                                    .take(60)
                                    .collect::<String>()
                            ));
                        }
                        match t.name.as_str() {
                            "powershell" | "bash" => commands += 1,
                            "read" => reads += 1,
                            "edit" | "write" => {
                                if let Some(path) =
                                    t.args["path"].as_str().filter(|p| !p.is_empty())
                                {
                                    files.insert(path);
                                } else {
                                    tools += 1;
                                }
                            }
                            _ => tools += 1,
                        }
                    }
                    Block::Text { .. } => continue,
                }
                steps += 1;
            }
        }
        if steps < 2 {
            return None;
        }
        if let Some(label) = active {
            return Some(format!("{label} · {steps} 项操作"));
        }
        let mut labels = Vec::new();
        if thinking > 0 {
            labels.push(format!("思考 {thinking} 次"));
        }
        if commands > 0 {
            labels.push(format!("执行 {commands} 条命令"));
        }
        if reads > 0 {
            labels.push(format!("读取文件 {reads} 次"));
        }
        if tools > 0 {
            labels.push(format!("调用工具 {tools} 次"));
        }
        if !files.is_empty() {
            labels.push(format!("修改 {} 个文件", files.len()));
        }
        Some(labels.join(" · "))
    }

    pub fn duration_ms(&self, view: &SessionView) -> u64 {
        let mut total = 0;
        for (i, range) in &self.parts {
            let Item::Assistant { blocks, .. } = &view.items[*i] else {
                continue;
            };
            for block in &blocks[range.clone()] {
                if let Block::Tool { tool_call_id } = block
                    && let Some(ms) = view.tools.get(tool_call_id).and_then(|t| t.duration_ms)
                {
                    total += ms;
                }
            }
        }
        total
    }
}

pub(super) fn append_rows(result: &mut Vec<Row>, view: &SessionView, range: Range<usize>) {
    for i in range {
        let Item::Assistant {
            blocks,
            stop_reason,
            error_message,
            ..
        } = &view.items[i]
        else {
            result.push(Row {
                parts: vec![(i, 0..0)],
                activity: false,
            });
            continue;
        };
        if blocks.is_empty() && error_message.is_none() && stop_reason.is_none() {
            // An empty message_start is not a visible row.
            continue;
        }
        if blocks.is_empty()
            || error_message.is_some()
            || matches!(stop_reason.as_deref(), Some("error" | "aborted" | "length"))
        {
            result.push(Row {
                parts: vec![(i, 0..blocks.len())],
                activity: false,
            });
            continue;
        }
        let activity_block = |block: &Block| match block {
            Block::Thinking { .. } => true,
            Block::Tool { tool_call_id } => view.tools.get(tool_call_id).is_some_and(|t| {
                !matches!(t.status, ToolStatus::Waiting | ToolStatus::Error)
                    && t.background.is_none()
                    && !matches!(t.approval.as_deref(), Some("pending" | "deny" | "aborted"))
            }),
            Block::Text { text, done, .. } => *done && text.trim().is_empty(),
        };
        let mut start = 0;
        while start < blocks.len() {
            let activity = activity_block(&blocks[start]);
            let mut end = start + 1;
            while end < blocks.len() && activity_block(&blocks[end]) == activity {
                end += 1;
            }
            if activity && let Some(prev) = result.last_mut().filter(|r| r.activity) {
                prev.parts.push((i, start..end));
            } else {
                result.push(Row {
                    parts: vec![(i, start..end)],
                    activity,
                });
            }
            start = end;
        }
    }
}
