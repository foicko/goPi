use std::collections::HashMap;

use serde_json::Value;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum ToolStatus {
    Pending,
    Waiting,
    Running,
    Success,
    Error,
}

#[derive(Clone, Debug)]
pub struct ToolView {
    pub id: String,
    pub name: String,
    pub args_text: String,
    pub args: Value,
    pub status: ToolStatus,
    pub approval: Option<String>,
    pub result_text: String,
    pub detail: Option<u64>,
    pub partial_text: String,
    pub duration_ms: Option<u64>,
    /// Process tool id while a shell command keeps running in the background.
    pub background: Option<String>,
}

/// A question the agent asked with the ask_user tool, waiting for an answer.
#[derive(Clone, Debug, PartialEq)]
pub struct Question {
    pub tool_call_id: String,
    pub question: String,
    pub options: Vec<(String, String)>,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Block {
    Text {
        text: String,
        done: bool,
        revision: u64,
    },
    Thinking {
        text: String,
        done: bool,
    },
    Tool {
        tool_call_id: String,
    },
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Tone {
    Warn,
    Ok,
    Error,
}

#[derive(Clone, Debug)]
pub enum Item {
    User {
        entry_id: Option<String>,
        timestamp: i64,
        text: String,
        detail: Option<u64>,
    },
    Assistant {
        timestamp: i64,
        blocks: Vec<Block>,
        stop_reason: Option<String>,
        error_message: Option<String>,
    },
    Notice {
        tone: Tone,
        text: String,
        detail: Option<String>,
        restore: Option<String>,
        retry: bool,
    },
    Duration {
        ms: u64,
        outcome: Option<&'static str>,
        wait_ms: Option<u64>,
        tokens: u64,
        usage: TokenDetails,
    },
    /// A compaction: earlier messages were replaced by a summary.
    Checkpoint {
        reason: Option<&'static str>,
        tokens_before: Option<u64>,
        summary: Option<String>,
        retry: bool,
    },
}

#[derive(Clone, Debug, PartialEq)]
pub struct RetryView {
    pub attempt: u64,
    pub max_attempts: u64,
    pub until: u64,
    pub error_message: String,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Settled {
    pub aborted: bool,
    pub error_message: Option<String>,
}

#[derive(Clone, Debug, Default)]
pub struct SessionView {
    pub history_id: u64,
    pub before: u64,
    pub items: Vec<Item>,
    pub tools: HashMap<String, ToolView>,
    pub running: bool,
    pub request_phase: Option<&'static str>,
    pub active_tools: usize,
    pub tool_count: usize,
    pub turn: u32,
    pub task_tokens: u64,
    pub task_usage: TokenDetails,
    pub task_started_at: Option<u64>,
    approval_wait_ms: u64,
    approval_since: Option<u64>,
    pending_approvals: Vec<String>,
    pub streaming: Option<&'static str>,
    pub last_settled: Option<Settled>,
    last_reply: Option<Settled>,
    pub retry: Option<RetryView>,
    pub compacting: Option<String>,
    pub queue_steering: Vec<String>,
    pub queue_follow_up: Vec<String>,
    pub question: Option<Question>,
}

fn s(v: &Value, k: &str) -> String {
    v.get(k)
        .and_then(Value::as_str)
        .unwrap_or_default()
        .to_string()
}

fn opt_s(v: &Value, k: &str) -> Option<String> {
    v.get(k)
        .and_then(Value::as_str)
        .filter(|x| !x.is_empty())
        .map(str::to_string)
}

fn u(v: &Value, k: &str) -> u64 {
    v.get(k).and_then(Value::as_u64).unwrap_or(0)
}

pub fn text_of(content: &Value) -> String {
    content
        .as_array()
        .map(|a| {
            a.iter()
                .filter(|c| c["type"] == "text")
                .map(|c| c["text"].as_str().unwrap_or(""))
                .collect()
        })
        .unwrap_or_default()
}

fn pretty(v: &Value) -> String {
    serde_json::to_string_pretty(v).unwrap_or_default()
}

fn seconds(ms: u64) -> String {
    if ms.is_multiple_of(1000) {
        format!("{}", ms / 1000)
    } else {
        format!("{:.1}", ms as f64 / 1000.0)
    }
}

impl SessionView {
    fn blocks_of(&mut self, m: &Value) -> Vec<Block> {
        let mut blocks = Vec::new();
        for c in m["content"].as_array().into_iter().flatten() {
            match c["type"].as_str() {
                Some("text") => blocks.push(Block::Text {
                    text: s(c, "text"),
                    done: true,
                    revision: 1,
                }),
                Some("thinking") => blocks.push(Block::Thinking {
                    text: s(c, "thinking"),
                    done: true,
                }),
                Some("toolCall") => {
                    let id = s(c, "id");
                    let t = self
                        .tools
                        .entry(id.clone())
                        .or_insert_with(|| ToolView::new(&id, &s(c, "name")));
                    t.set_args(&c["arguments"]);
                    blocks.push(Block::Tool { tool_call_id: id });
                }
                _ => {}
            }
        }
        blocks
    }

    fn load_messages(&mut self, messages: &Value, durations: &Value) {
        let mut pending: Option<(u64, u64, TokenDetails)> = None;
        let flush = |items: &mut Vec<Item>, p: &mut Option<(u64, u64, TokenDetails)>| {
            if let Some((ms, tokens, usage)) = p.take().filter(|(ms, ..)| *ms > 0) {
                items.push(Item::Duration {
                    ms,
                    outcome: None,
                    wait_ms: None,
                    tokens,
                    usage,
                });
            }
        };
        for m in messages.as_array().into_iter().flatten() {
            match m["role"].as_str() {
                Some("compaction") => {
                    self.items.push(Item::Checkpoint {
                        reason: None,
                        tokens_before: m["tokensBefore"].as_u64(),
                        summary: opt_s(m, "summary"),
                        retry: false,
                    });
                }
                Some("user") => {
                    let text = text_of(&m["content"]);
                    let ts = m["timestamp"].as_i64().unwrap_or(0);
                    if let Some(ms) = durations.get(ts.to_string()).and_then(Value::as_u64) {
                        flush(&mut self.items, &mut pending);
                        pending = Some((
                            ms,
                            m["taskTokens"].as_u64().unwrap_or_default(),
                            TokenDetails::read(&m["taskUsage"]),
                        ));
                    }
                    self.items.push(Item::User {
                        entry_id: opt_s(m, "entryId"),
                        timestamp: ts,
                        text,
                        detail: m["detailIndex"].as_u64(),
                    });
                }
                Some("assistant") => {
                    let blocks = self.blocks_of(m);
                    self.items.push(Item::Assistant {
                        timestamp: m["timestamp"].as_i64().unwrap_or_default(),
                        blocks,
                        stop_reason: opt_s(m, "stopReason"),
                        error_message: opt_s(m, "errorMessage"),
                    });
                }
                Some("toolResult") => {
                    if let Some(t) = self.tools.get_mut(m["toolCallId"].as_str().unwrap_or("")) {
                        t.status = if m["isError"].as_bool().unwrap_or(false) {
                            ToolStatus::Error
                        } else {
                            ToolStatus::Success
                        };
                        t.detail = m["detailIndex"].as_u64();
                        t.result_text = text_of(&m["content"]);
                    }
                }
                _ => {}
            }
        }
        flush(&mut self.items, &mut pending);
        for t in self.tools.values_mut() {
            if t.status == ToolStatus::Pending {
                t.status = ToolStatus::Error;
            }
        }
    }

    pub fn prepend(&mut self, page: &Value) {
        if u(page, "historyId") != self.history_id || u(page, "before") >= self.before {
            return;
        }
        let mut older = Self::default();
        older.load_messages(&page["messages"], &page["taskDurations"]);
        older.items.append(&mut self.items);
        self.items = older.items;
        for (id, tool) in older.tools {
            self.tools.entry(id).or_insert(tool);
        }
        self.before = u(page, "before");
    }

    fn last_assistant(&mut self) -> Option<&mut Vec<Block>> {
        match self.items.last_mut() {
            Some(Item::Assistant { blocks, .. }) => Some(blocks),
            _ => None,
        }
    }

    fn set_block(&mut self, i: usize, b: Block) {
        if let Some(blocks) = self.last_assistant() {
            if blocks.len() <= i {
                blocks.resize(
                    i + 1,
                    Block::Text {
                        text: String::new(),
                        done: true,
                        revision: 0,
                    },
                );
            }
            blocks[i] = b;
        }
    }

    fn apply_block_event(&mut self, ev: &Value) {
        let i = u(ev, "contentIndex") as usize;
        let ty = ev["type"].as_str().unwrap_or("");
        match ty {
            "text_start" => {
                self.set_block(
                    i,
                    Block::Text {
                        text: String::new(),
                        done: false,
                        revision: 1,
                    },
                );
                self.streaming = Some("text");
            }
            "thinking_start" => {
                self.set_block(
                    i,
                    Block::Thinking {
                        text: String::new(),
                        done: false,
                    },
                );
                self.streaming = Some("thinking");
            }
            "text_delta" => {
                let delta = ev.get("delta").and_then(Value::as_str).unwrap_or("");
                if !delta.is_empty()
                    && let Some(Block::Text { text, revision, .. }) =
                        self.last_assistant().and_then(|b| b.get_mut(i))
                {
                    text.push_str(delta);
                    *revision += 1;
                }
            }
            "thinking_delta" => {
                let delta = ev.get("delta").and_then(Value::as_str).unwrap_or("");
                if !delta.is_empty()
                    && let Some(Block::Thinking { text, .. }) =
                        self.last_assistant().and_then(|b| b.get_mut(i))
                {
                    text.push_str(delta);
                }
            }
            "text_end" => {
                let content = ev
                    .get("content")
                    .and_then(Value::as_str)
                    .filter(|x| !x.is_empty());
                if let Some(Block::Text {
                    text,
                    done,
                    revision,
                }) = self.last_assistant().and_then(|b| b.get_mut(i))
                {
                    if let Some(c) = content
                        && text != c
                    {
                        text.clear();
                        text.push_str(c);
                        *revision += 1;
                    }
                    *done = true;
                }
            }
            "thinking_end" => {
                let content = ev
                    .get("content")
                    .and_then(Value::as_str)
                    .filter(|x| !x.is_empty());
                if let Some(Block::Thinking { text, done }) =
                    self.last_assistant().and_then(|b| b.get_mut(i))
                {
                    if let Some(c) = content
                        && text != c
                    {
                        text.clear();
                        text.push_str(c);
                    }
                    *done = true;
                }
            }
            "toolcall_start" => {
                let tc = &ev["toolCall"];
                let id = opt_s(tc, "id").unwrap_or_else(|| format!("call-{i}"));
                let name = opt_s(tc, "name").unwrap_or_else(|| "?".into());
                self.set_block(
                    i,
                    Block::Tool {
                        tool_call_id: id.clone(),
                    },
                );
                self.streaming = Some("tool");
                self.tools.insert(id.clone(), ToolView::new(&id, &name));
            }
            "toolcall_delta" => {
                let delta = ev.get("delta").and_then(Value::as_str).unwrap_or("");
                if delta.is_empty() {
                    return;
                }
                let id = match self.items.last() {
                    Some(Item::Assistant { blocks, .. }) => match blocks.get(i) {
                        Some(Block::Tool { tool_call_id }) => tool_call_id.as_str(),
                        _ => return,
                    },
                    _ => return,
                };
                if let Some(t) = self.tools.get_mut(id) {
                    t.args_text.push_str(delta);
                }
            }
            "toolcall_end" => {
                let tc = &ev["toolCall"];
                if let Some(t) = self.tools.get_mut(tc["id"].as_str().unwrap_or("")) {
                    t.set_args(&tc["arguments"]);
                }
            }
            _ => {}
        }
    }

    pub fn disconnected(&mut self, at: u64) {
        for t in self.tools.values_mut() {
            if matches!(
                t.status,
                ToolStatus::Waiting | ToolStatus::Running | ToolStatus::Pending
            ) {
                t.status = ToolStatus::Error;
                t.approval = Some("aborted".into());
                t.result_text = "后端连接已断开".into();
            }
        }
        self.queue_follow_up.clear();
        self.queue_steering.clear();
        self.apply(
            &serde_json::json!({"type":"agent_settled","aborted":true}),
            at,
        );
    }
    pub fn pending_tool(&self) -> Option<&ToolView> {
        self.pending_approvals
            .first()
            .and_then(|id| self.tools.get(id))
    }

    pub fn approval_pending(&self) -> bool {
        self.approval_since.is_some()
    }
    fn end_approval_wait(&mut self, at: u64) {
        if let Some(since) = self.approval_since.take() {
            self.approval_wait_ms += at.saturating_sub(since);
        }
    }

    fn push_notice(&mut self, tone: Tone, text: String) {
        self.items.push(Item::Notice {
            tone,
            text,
            detail: None,
            restore: None,
            retry: false,
        });
    }

    pub fn apply(&mut self, ev: &Value, at: u64) {
        match ev["type"].as_str().unwrap_or("") {
            "session_loaded" => {
                *self = SessionView::default();
                self.history_id = u(ev, "historyId");
                self.before = u(ev, "before");
                self.load_messages(&ev["messages"], &ev["taskDurations"]);
            }
            "agent_start" => {
                self.running = true;
                self.turn = 0;
                if self.task_started_at.is_none() {
                    self.task_tokens = 0;
                    self.task_usage = TokenDetails::default();
                    self.tool_count = 0;
                    self.active_tools = 0;
                }
                self.task_started_at.get_or_insert(at);
                self.last_settled = None;
                self.retry = None;
            }
            "turn_start" => {
                self.turn += 1;
                self.request_phase = None;
            }
            "request_phase" if self.running => {
                self.request_phase = match ev["phase"].as_str() {
                    Some("connecting") => Some("连接模型服务"),
                    Some("waiting") => Some("等待首个 Token"),
                    _ => None,
                }
            }

            "message_start" => {
                let m = &ev["message"];
                match m["role"].as_str() {
                    Some("user") => self.items.push(Item::User {
                        entry_id: None,
                        timestamp: m["timestamp"].as_i64().unwrap_or_default(),
                        detail: None,
                        text: text_of(&m["content"]),
                    }),
                    Some("assistant") => self.items.push(Item::Assistant {
                        timestamp: m["timestamp"].as_i64().unwrap_or_default(),
                        blocks: Vec::new(),
                        stop_reason: None,
                        error_message: None,
                    }),
                    _ => {}
                }
            }
            "message_update" => self.apply_block_event(&ev["assistantMessageEvent"]),
            "message_end" => {
                self.request_phase = None;
                let m = &ev["message"];
                if m["role"] == "user"
                    && let Some(Item::User { entry_id, .. }) = self.items.last_mut()
                {
                    *entry_id = opt_s(ev, "entryId");
                }
                if m["role"] == "assistant" {
                    self.last_reply = Some(Settled {
                        aborted: m["stopReason"] == "aborted",
                        error_message: (m["stopReason"] == "error").then(|| {
                            opt_s(m, "errorMessage").unwrap_or_else(|| "模型请求失败".into())
                        }),
                    });
                    let usage = &m["usage"];
                    let details = TokenDetails::read(usage);
                    self.task_tokens += usage["totalTokens"]
                        .as_u64()
                        .filter(|n| *n > 0)
                        .unwrap_or_else(|| details.sum());
                    self.task_usage.add(details);
                    let mut final_blocks = self.blocks_of(m);
                    if let Some(Item::Assistant {
                        timestamp,
                        blocks,
                        stop_reason,
                        error_message,
                        ..
                    }) = self.items.last_mut()
                    {
                        if let Some(ts) = m["timestamp"].as_i64().filter(|ts| *ts > 0) {
                            *timestamp = ts;
                        }
                        // Keep markdown block revisions unchanged when final text matches streamed text.
                        for (j, block) in final_blocks.iter_mut().enumerate() {
                            if let (
                                Block::Text { text, revision, .. },
                                Some(Block::Text {
                                    text: prev_text,
                                    revision: prev_rev,
                                    ..
                                }),
                            ) = (block, blocks.get(j))
                            {
                                *revision = if text == prev_text {
                                    *prev_rev
                                } else {
                                    prev_rev + 1
                                };
                            }
                        }
                        *blocks = final_blocks;
                        *stop_reason = opt_s(m, "stopReason");
                        *error_message = opt_s(m, "errorMessage");
                    }
                    self.streaming = None;
                }
            }
            "tool_execution_start" => {
                self.active_tools += 1;
                self.tool_count += 1;
                if let Some(t) = self.tools.get_mut(ev["toolCallId"].as_str().unwrap_or("")) {
                    t.status = ToolStatus::Running;
                    t.set_args(&ev["args"]);
                }
            }
            "tool_approval_request" => {
                let id = s(ev, "toolCallId");
                if id.is_empty() {
                    return;
                }
                self.approval_since.get_or_insert(at);
                if !self.pending_approvals.contains(&id) {
                    self.pending_approvals.push(id.clone());
                }
                let t = self
                    .tools
                    .entry(id.clone())
                    .or_insert_with(|| ToolView::new(&id, &s(ev, "toolName")));
                if let Some(args) = ev.get("args") {
                    t.set_args(args);
                }
                t.status = ToolStatus::Waiting;
                t.approval = Some("pending".into());
            }
            "user_question" => {
                let id = s(ev, "toolCallId");
                if id.is_empty() {
                    return;
                }
                // Waiting for an answer counts like waiting for an approval.
                self.approval_since.get_or_insert(at);
                let options = ev["options"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(|o| {
                        let label = o["label"].as_str()?.trim();
                        (!label.is_empty()).then(|| (label.to_string(), s(o, "description")))
                    })
                    .collect();
                self.question = Some(Question {
                    tool_call_id: id.clone(),
                    question: s(ev, "question"),
                    options,
                });
                if let Some(t) = self.tools.get_mut(&id) {
                    t.status = ToolStatus::Waiting;
                }
            }
            "user_question_resolved" => {
                if self
                    .question
                    .as_ref()
                    .is_some_and(|q| ev["toolCallId"] == q.tool_call_id.as_str())
                {
                    self.question = None;
                }
                if self.pending_approvals.is_empty() && self.question.is_none() {
                    self.end_approval_wait(at);
                }
                if ev["aborted"] != true
                    && let Some(t) = self.tools.get_mut(ev["toolCallId"].as_str().unwrap_or(""))
                {
                    t.status = ToolStatus::Running;
                }
            }
            "tool_approval_resolved" => {
                self.pending_approvals.retain(|id| ev["toolCallId"] != *id);
                if self.pending_approvals.is_empty() {
                    self.end_approval_wait(at);
                }
                let decision = s(ev, "decision");
                if let Some(t) = self.tools.get_mut(ev["toolCallId"].as_str().unwrap_or("")) {
                    if decision == "once" || decision == "always" {
                        t.status = ToolStatus::Running;
                    }
                    t.approval = Some(decision);
                }
            }
            "tool_execution_update" => {
                if let Some(t) = self.tools.get_mut(ev["toolCallId"].as_str().unwrap_or("")) {
                    t.partial_text = text_of(&ev["partialResult"]["content"]);
                }
            }
            "tool_execution_end" => {
                self.active_tools = self.active_tools.saturating_sub(1);
                if let Some(t) = self.tools.get_mut(ev["toolCallId"].as_str().unwrap_or("")) {
                    t.status = if ev["isError"].as_bool().unwrap_or(false) {
                        ToolStatus::Error
                    } else {
                        ToolStatus::Success
                    };
                    t.result_text = text_of(&ev["result"]["content"]);
                    t.duration_ms = ev["durationMs"].as_u64();
                    t.partial_text.clear();
                    t.background = opt_s(&ev["result"]["details"], "background");
                }
            }
            "agent_end" => self.streaming = None,
            "agent_settled" => {
                self.pending_approvals.clear();
                self.question = None;
                self.end_approval_wait(at);
                let wait = std::mem::take(&mut self.approval_wait_ms);
                let reply = self.last_reply.take();
                let aborted = ev["aborted"] == true || reply.as_ref().is_some_and(|r| r.aborted);
                let error_message = opt_s(ev, "errorMessage").or_else(|| {
                    if aborted {
                        None
                    } else {
                        reply.and_then(|r| r.error_message)
                    }
                });
                self.running = false;
                self.request_phase = None;
                self.active_tools = 0;
                self.streaming = None;
                self.retry = None;
                self.compacting = None;
                self.last_settled = Some(Settled {
                    aborted,
                    error_message: error_message.clone(),
                });
                if let Some(start) = self.task_started_at.take() {
                    let outcome = if aborted {
                        Some("aborted")
                    } else if error_message.is_some() {
                        Some("error")
                    } else {
                        None
                    };
                    self.items.push(Item::Duration {
                        ms: at.saturating_sub(start),
                        outcome,
                        wait_ms: (wait >= 1000).then_some(wait),
                        tokens: self.task_tokens,
                        usage: self.task_usage,
                    });
                }
            }
            "compaction_start" => {
                self.running = true;
                self.compacting = Some(s(ev, "reason"));
                self.last_settled = None;
            }
            "compaction_end" => {
                let reason = s(ev, "reason");
                let why = match reason.as_str() {
                    "overflow" => "上下文超长",
                    "threshold" => "上下文快满了",
                    _ => "手动",
                };
                self.compacting = None;
                self.request_phase = None;
                let result = &ev["result"];
                if result.is_object() {
                    self.items.push(Item::Checkpoint {
                        reason: Some(why),
                        tokens_before: result["tokensBefore"].as_u64(),
                        summary: opt_s(result, "summary"),
                        retry: ev["willRetry"].as_bool().unwrap_or(false),
                    });
                } else if ev["aborted"].as_bool().unwrap_or(false) {
                    self.push_notice(Tone::Error, "压缩被中断".into());
                } else {
                    self.push_notice(Tone::Error, format!("压缩失败：{}", s(ev, "errorMessage")));
                }
            }
            "auto_retry_start" => {
                let (attempt, max, delay) =
                    (u(ev, "attempt"), u(ev, "maxAttempts"), u(ev, "delayMs"));
                self.items.push(Item::Notice {
                    tone: Tone::Warn,
                    text: format!(
                        "请求失败，{} 秒后自动重试（第 {attempt}/{max} 次）",
                        seconds(delay)
                    ),
                    detail: None,
                    restore: None,
                    retry: true,
                });
                self.retry = Some(RetryView {
                    attempt,
                    max_attempts: max,
                    until: at + delay,
                    error_message: s(ev, "errorMessage"),
                });
            }
            "auto_retry_end" => {
                let attempt = u(ev, "attempt");
                self.retry = None;
                if ev["success"].as_bool().unwrap_or(false) {
                    let last_retry = self.items.iter_mut().rev().find_map(|i| match i {
                        Item::Notice {
                            retry: true,
                            tone,
                            text,
                            ..
                        } => Some((tone, text)),
                        _ => None,
                    });
                    if let Some((tone, text)) = last_retry {
                        *tone = Tone::Ok;
                        *text = format!("请求失败，已自动重试，第 {attempt} 次成功");
                    } else {
                        self.push_notice(Tone::Ok, format!("第 {attempt} 次重试成功"));
                    }
                } else {
                    let fin = s(ev, "finalError");
                    let text = if fin == "Retry cancelled" {
                        self.last_reply = Some(Settled {
                            aborted: true,
                            error_message: None,
                        });
                        "已取消重试".to_string()
                    } else {
                        format!("重试 {attempt} 次后仍然失败：{fin}")
                    };
                    self.push_notice(Tone::Error, text);
                }
            }
            "queue_update" => {
                let list = |k: &str| -> Vec<String> {
                    ev[k]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .filter_map(|x| x.as_str().map(str::to_string))
                        .collect()
                };
                self.queue_steering = list("steering");
                self.queue_follow_up = list("followUp");
                let discarded = list("discarded");
                if !discarded.is_empty() {
                    self.items.push(Item::Notice {
                        tone: Tone::Warn,
                        text: format!("{} 条消息没有送出（运行被中断或出错）", discarded.len()),
                        detail: None,
                        restore: Some(discarded.join("\n\n")),
                        retry: false,
                    });
                }
            }
            _ => {}
        }
    }
}

impl ToolView {
    fn new(id: &str, name: &str) -> Self {
        ToolView {
            id: id.to_string(),
            name: name.to_string(),
            args_text: String::new(),
            args: Value::Null,
            status: ToolStatus::Pending,
            approval: None,
            result_text: String::new(),
            detail: None,
            partial_text: String::new(),
            duration_ms: None,
            background: None,
        }
    }

    fn set_args(&mut self, args: &Value) {
        if self.args == *args && !self.args_text.is_empty() {
            return;
        }
        self.args = args.clone();
        self.args_text = pretty(&self.args);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn replay(name: &str) -> SessionView {
        replay_until(name, |_| false)
    }

    fn replay_until(name: &str, stop: impl Fn(&Value) -> bool) -> SessionView {
        let path = format!(
            "{}/../protocol/testdata/{name}.jsonl",
            env!("CARGO_MANIFEST_DIR")
        );
        let text = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
        let mut v = SessionView::default();
        for line in text.lines().filter(|l| !l.trim().is_empty()) {
            let env: Value = serde_json::from_str(line).unwrap();
            if stop(&env["event"]) {
                break;
            }
            v.apply(&env["event"], env["at"].as_u64().unwrap());
        }
        v
    }

    fn kinds(v: &SessionView) -> Vec<&'static str> {
        v.items
            .iter()
            .map(|i| match i {
                Item::User { .. } => "user",
                Item::Assistant { .. } => "assistant",
                Item::Notice { .. } => "notice",
                Item::Duration { .. } => "duration",
                Item::Checkpoint { .. } => "checkpoint",
            })
            .collect()
    }

    fn assistants(v: &SessionView) -> Vec<(&Vec<Block>, &Option<String>, &Option<String>)> {
        v.items
            .iter()
            .filter_map(|i| match i {
                Item::Assistant {
                    blocks,
                    stop_reason,
                    error_message,
                    ..
                } => Some((blocks, stop_reason, error_message)),
                _ => None,
            })
            .collect()
    }

    fn tool_by_name<'a>(v: &'a SessionView, name: &str) -> &'a ToolView {
        v.tools.values().find(|t| t.name == name).unwrap()
    }

    #[test]
    fn text_thinking_then_answer() {
        let v = replay("text");
        assert_eq!(kinds(&v), ["user", "assistant", "duration"]);
        let (blocks, _, _) = assistants(&v)[0];
        assert!(matches!(
            blocks[..],
            [
                Block::Thinking { done: true, .. },
                Block::Text { done: true, .. }
            ]
        ));
        assert!(!v.running);
    }

    #[test]
    fn tools_two_calls_then_answer() {
        let v = replay("tools");
        let (blocks, _, _) = assistants(&v)[0];
        assert_eq!(
            blocks
                .iter()
                .filter(|b| matches!(b, Block::Tool { .. }))
                .count(),
            2
        );
        for t in v.tools.values() {
            assert_eq!(t.status, ToolStatus::Success);
            assert!(t.partial_text.is_empty());
        }
        assert_eq!(v.turn, 2);
    }

    #[test]
    fn approval_once_then_denied() {
        let v = replay("approval");
        let bash = tool_by_name(&v, "bash");
        assert_eq!(bash.approval.as_deref(), Some("once"));
        assert_eq!(bash.status, ToolStatus::Success);
        let write = tool_by_name(&v, "write");
        assert_eq!(write.approval.as_deref(), Some("deny"));
        assert_eq!(write.status, ToolStatus::Error);
        assert!(write.result_text.contains("denied"));
    }

    #[test]
    fn abort_waiting_for_approval_and_mid_stream() {
        let v = replay("abort");
        assert!(v.last_settled.as_ref().unwrap().aborted);
        assert_eq!(
            v.tools.values().next().unwrap().approval.as_deref(),
            Some("aborted")
        );
        assert_eq!(assistants(&v).last().unwrap().1.as_deref(), Some("aborted"));
        assert!(!v.running);
    }

    #[test]
    fn settlement_uses_final_reply_and_allows_successful_retry() {
        let failed = replay_until("errors", |ev| {
            ev["type"] == "agent_settled" && ev["errorMessage"].is_string()
        });
        assert!(
            failed
                .last_settled
                .unwrap()
                .error_message
                .unwrap()
                .contains("429")
        );
        assert!(matches!(
            failed.items.last(),
            Some(Item::Duration {
                outcome: Some("error"),
                ..
            })
        ));
        let retried = replay_until("retry", |ev| {
            ev["type"] == "agent_settled" && ev["aborted"] == true
        });
        assert!(
            retried
                .items
                .iter()
                .any(|item| matches!(item, Item::Duration { outcome: None, .. }))
        );
    }

    #[test]
    fn cancelled_retry_is_not_a_success_or_a_model_error() {
        let mut v = SessionView::default();
        for (i,ev) in [
            serde_json::json!({"type":"agent_start"}),
            serde_json::json!({"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"overloaded"}}),
            serde_json::json!({"type":"auto_retry_end","success":false,"finalError":"Retry cancelled"}),
            serde_json::json!({"type":"agent_settled","aborted":false})
        ].iter().enumerate() {v.apply(ev,i as u64);}
        assert_eq!(
            v.last_settled,
            Some(Settled {
                aborted: true,
                error_message: None
            })
        );
    }

    #[test]
    fn errors_are_kept_on_the_reply_and_the_run() {
        let v = replay("errors");
        let stops: Vec<_> = assistants(&v)
            .iter()
            .map(|a| a.1.clone().unwrap_or_default())
            .collect();
        assert_eq!(stops, ["length", "error"]);
        assert!(assistants(&v)[1].2.as_deref().unwrap().contains("429"));
        assert!(
            v.last_settled
                .as_ref()
                .unwrap()
                .error_message
                .as_deref()
                .unwrap()
                .contains("API key")
        );
    }

    #[test]
    fn restored_session_then_continues() {
        let v = replay("session");
        assert_eq!(
            kinds(&v),
            [
                "user",
                "assistant",
                "assistant",
                "user",
                "assistant",
                "duration"
            ]
        );
        let read = tool_by_name(&v, "read");
        assert_eq!(read.status, ToolStatus::Success);
        assert!(read.result_text.contains("module gopi"));
        assert!(!v.running);
    }

    #[test]
    fn retry_notices_and_outcome() {
        let v = replay("retry");
        let notices: Vec<String> = v
            .items
            .iter()
            .filter_map(|i| match i {
                Item::Notice { tone, text, .. } => Some(format!("{tone:?}:{text}")),
                _ => None,
            })
            .collect();
        assert_eq!(
            notices,
            [
                "Warn:请求失败，2 秒后自动重试（第 1/3 次）",
                "Ok:请求失败，已自动重试，第 2 次成功",
                "Warn:请求失败，2 秒后自动重试（第 1/3 次）",
                "Error:已取消重试",
            ]
        );
        assert!(v.retry.is_none());
        assert!(v.last_settled.as_ref().unwrap().aborted);
    }

    #[test]
    fn history_renders_typed_compactions_without_interpreting_user_text() {
        let mut view = SessionView::default();
        let event = serde_json::json!({
            "type": "session_loaded",
            "messages": [
                {"role":"user","content":[{"type":"text","text":"<summary>typed by user</summary>"}]},
                {"role":"compaction","summary":"checkpoint"}
            ]
        });
        view.apply(&event, 0);
        assert!(
            matches!(&view.items[0], Item::User { text, .. } if text == "<summary>typed by user</summary>")
        );
        assert!(
            matches!(&view.items[1], Item::Checkpoint { summary: Some(text), .. } if text == "checkpoint")
        );
    }

    #[test]
    fn compaction_notices_then_branch_resets() {
        let before = replay_until("compaction", |e| e["type"] == "session_loaded");
        let marks: Vec<String> = before
            .items
            .iter()
            .filter_map(|i| match i {
                Item::Notice { tone, .. } => Some(format!("{tone:?}")),
                Item::Checkpoint { reason, .. } => {
                    Some(format!("checkpoint:{}", reason.unwrap_or("-")))
                }
                _ => None,
            })
            .collect();
        assert_eq!(marks.len(), 3);
        assert!(marks[..2].iter().all(|m| m.starts_with("checkpoint:")));
        assert_eq!(marks[2], "Error");
        assert!(before.compacting.is_none());
        let v = replay("compaction");
        assert_eq!(
            kinds(&v),
            ["user", "assistant", "user", "assistant", "duration"]
        );
    }

    #[test]
    fn queue_messages_and_discarded_restore() {
        let v = replay("queue");
        let users: Vec<&str> = v
            .items
            .iter()
            .filter_map(|i| {
                if let Item::User { text, .. } = i {
                    Some(text.as_str())
                } else {
                    None
                }
            })
            .collect();
        assert_eq!(
            users,
            [
                "看看 agent 目录有什么",
                "顺便看看测试",
                "最后总结一下",
                "go.mod 里是什么模块？",
                "还有 Go 版本",
                "解释一下 runLoop"
            ]
        );
        assert!(v.queue_steering.is_empty() && v.queue_follow_up.is_empty());
        match &v.items[v.items.len() - 2..] {
            [
                Item::Notice {
                    restore: Some(r), ..
                },
                Item::Duration {
                    outcome: Some("aborted"),
                    ..
                },
            ] => assert_eq!(r, "再画个图"),
            other => panic!("unexpected tail: {other:?}"),
        }
    }
}

#[cfg(test)]
mod pagination_tests {
    use super::*;
    use serde_json::json;
    #[test]
    fn disconnect_clears_transient_state() {
        let mut v = SessionView::default();
        v.apply(&json!({"type":"agent_start"}), 1);
        v.apply(
            &json!({"type":"tool_approval_request","toolCallId":"t","toolName":"write"}),
            2,
        );
        v.apply(&json!({"type":"compaction_start","reason":"manual"}), 3);
        v.streaming = Some("text");
        v.active_tools = 1;
        v.disconnected(4);
        assert!(!v.running && !v.approval_pending());
        assert!(v.pending_tool().is_none() && v.compacting.is_none() && v.streaming.is_none());
        assert_eq!(v.active_tools, 0);
        assert_eq!(v.tools["t"].status, ToolStatus::Error);
    }
    #[test]
    fn pending_tool_stays_available_after_new_messages() {
        let mut v = SessionView::default();
        v.apply(&json!({"type":"session_loaded","messages":[{"role":"assistant","content":[{"type":"toolCall","id":"call","name":"read","arguments":{"path":"a.txt"}}]}]}),0);
        v.apply(
            &json!({"type":"tool_approval_request","toolCallId":"call"}),
            1,
        );
        v.apply(
            &json!({"type":"message_start","message":{"role":"assistant"}}),
            2,
        );
        v.apply(&json!({"type":"tool_approval_request","toolCallId":"next","toolName":"write","args":{"path":"b.txt"}}),2);
        assert_eq!(v.pending_tool().unwrap().name, "read");
        v.apply(
            &json!({"type":"tool_approval_resolved","toolCallId":"call","decision":"deny"}),
            3,
        );
        assert_eq!(v.pending_tool().unwrap().args["path"], "b.txt");
        assert!(v.approval_pending());
        v.apply(&json!({"type":"agent_settled","aborted":true}), 4);
        assert!(v.pending_tool().is_none());
        assert!(!v.approval_pending());
    }
    #[test]
    fn usage_survives_retry_and_resets_between_tasks() {
        let mut v = SessionView::default();
        for usage in [
            json!({"totalTokens":12}),
            json!({"input":1,"output":3,"reasoning":2,"cacheRead":4}),
        ] {
            v.apply(&json!({"type":"agent_start"}), 1);
            v.apply(
                &json!({"type":"message_end","message":{"role":"assistant","usage":usage}}),
                2,
            );
        }
        v.apply(&json!({"type":"agent_settled"}), 3);
        assert!(matches!(
            v.items.last(),
            Some(Item::Duration { tokens: 20, .. })
        ));
        v.apply(&json!({"type":"agent_start"}), 4);
        v.apply(&json!({"type":"agent_settled"}), 5);
        assert!(matches!(
            v.items.last(),
            Some(Item::Duration { tokens: 0, .. })
        ));
        v.apply(&json!({"type":"session_loaded","messages":[{"role":"user","timestamp":1,"taskTokens":20}],"taskDurations":{"1":2}}),6);
        assert!(matches!(
            v.items.last(),
            Some(Item::Duration { tokens: 20, .. })
        ));
    }

    #[test]
    fn edits_can_distinguish_same_time_messages() {
        let mut view = SessionView::default();
        view.apply(&json!({"type":"session_loaded","messages":[{"role":"user","entryId":"first","timestamp":1}]}),0);
        let message = json!({"role":"user","timestamp":1});
        view.apply(&json!({"type":"message_start","message":message}), 1);
        view.apply(
            &json!({"type":"message_end","message":message,"entryId":"second"}),
            2,
        );
        let ids: Vec<_> = view
            .items
            .iter()
            .filter_map(|item| match item {
                Item::User { entry_id, .. } => entry_id.as_deref(),
                _ => None,
            })
            .collect();
        assert_eq!(ids, ["first", "second"]);
    }

    #[test]
    fn prepend_preserves_stream_and_rejects_stale_pages() {
        let mut view = SessionView::default();
        view.apply(&json!({"type":"session_loaded","historyId":2,"before":3,"messages":[{"role":"user","content":[{"type":"text","text":"new"}],"detailIndex":3}]}),0);
        view.apply(&json!({"type":"agent_start"}), 1);
        let mut page = json!({"historyId":1,"before":0,"messages":[{"role":"user","content":[{"type":"text","text":"old"}]},{"role":"assistant","content":[{"type":"toolCall","id":"t","name":"read","arguments":{}}]},{"role":"toolResult","toolCallId":"t","detailIndex":2}]});
        view.prepend(&page);
        assert_eq!(view.items.len(), 1);
        page["historyId"] = json!(2);
        view.prepend(&page);
        view.prepend(&page);
        assert_eq!(view.items.len(), 3);
        assert_eq!(view.before, 0);
        assert!(view.running);
        assert_eq!(view.tools["t"].detail, Some(2));
        assert!(matches!(
            &view.items[2],
            Item::User {
                detail: Some(3),
                ..
            }
        ));
    }

    #[test]
    fn text_revision_only_changes_when_content_changes() {
        let mut view = SessionView::default();
        view.apply(
            &json!({"type":"message_start","message":{"role":"assistant"}}),
            1,
        );
        view.apply(
            &json!({"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":0}}),
            2,
        );
        view.apply(
            &json!({"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"hi"}}),
            3,
        );
        let rev_after_delta = match &view.items[0] {
            Item::Assistant { blocks, .. } => match &blocks[0] {
                Block::Text { revision, .. } => *revision,
                _ => panic!("expected text block"),
            },
            _ => panic!("expected assistant"),
        };
        // Empty delta and matching text_end/message_end keep revision stable.
        view.apply(
            &json!({"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":""}}),
            4,
        );
        view.apply(
            &json!({"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"hi"}}),
            5,
        );
        view.apply(
            &json!({"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}),
            6,
        );
        let rev_after_end = match &view.items[0] {
            Item::Assistant { blocks, .. } => match &blocks[0] {
                Block::Text { revision, .. } => *revision,
                _ => panic!("expected text block"),
            },
            _ => panic!("expected assistant"),
        };
        assert_eq!(rev_after_delta, rev_after_end);
    }

    #[test]
    fn question_waits_then_resolves() {
        let mut v = SessionView::default();
        v.apply(&json!({"type":"agent_start"}), 0);
        v.apply(&json!({"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"q","name":"ask_user","arguments":{"question":"Which?"}}]}}), 1);
        v.apply(&json!({"type":"tool_execution_start","toolCallId":"q","toolName":"ask_user","args":{"question":"Which?"}}), 2);
        v.apply(&json!({"type":"user_question","toolCallId":"q","toolName":"ask_user","question":"Which?","options":[{"label":"A","description":"first"},{"label":"  "},{"label":"B"}]}), 3);
        let q = v.question.clone().expect("question");
        assert_eq!(
            q.options,
            [
                ("A".to_string(), "first".to_string()),
                ("B".to_string(), String::new())
            ]
        );
        assert!(v.approval_pending());
        assert_eq!(v.tools["q"].status, ToolStatus::Waiting);
        v.apply(&json!({"type":"user_question_resolved","toolCallId":"q","toolName":"ask_user","answer":"A"}), 5);
        assert!(v.question.is_none() && !v.approval_pending());
        assert_eq!(v.tools["q"].status, ToolStatus::Running);
        v.apply(&json!({"type":"user_question","toolCallId":"q","toolName":"ask_user","question":"Again?","options":[]}), 6);
        v.apply(&json!({"type":"agent_settled","aborted":true}), 7);
        assert!(v.question.is_none());
    }

    #[test]
    fn background_command_and_cache_rate() {
        let mut v = SessionView::default();
        v.apply(&json!({"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"b","name":"bash","arguments":{"command":"make"}}]}}), 0);
        v.apply(&json!({"type":"tool_execution_end","toolCallId":"b","toolName":"bash","isError":false,"result":{"content":[{"type":"text","text":"x"}],"details":{"background":"bg1"}}}), 1);
        assert_eq!(v.tools["b"].background.as_deref(), Some("bg1"));
        let none = TokenDetails::default();
        assert_eq!(none.cache_rate(), None);
        let u = TokenDetails {
            input: 100,
            output: 5,
            cache_read: 300,
            cache_write: 100,
        };
        assert_eq!(u.cache_rate(), Some(0.6));
    }
}

#[derive(Default, Clone, Copy, Debug, PartialEq)]
pub struct TokenDetails {
    pub input: u64,
    pub output: u64,
    pub cache_read: u64,
    pub cache_write: u64,
}
impl TokenDetails {
    pub fn read(v: &Value) -> Self {
        Self {
            input: u(v, "input"),
            output: u(v, "output"),
            cache_read: u(v, "cacheRead"),
            cache_write: u(v, "cacheWrite"),
        }
    }
    fn add(&mut self, other: Self) {
        self.input += other.input;
        self.output += other.output;
        self.cache_read += other.cache_read;
        self.cache_write += other.cache_write;
    }
    /// Share of input served from the prompt cache, when the provider reports caching.
    pub fn cache_rate(&self) -> Option<f64> {
        let input = self.input + self.cache_read + self.cache_write;
        (self.cache_read + self.cache_write > 0 && input > 0)
            .then(|| self.cache_read as f64 / input as f64)
    }

    pub fn sum(&self) -> u64 {
        self.input + self.output + self.cache_read + self.cache_write
    }
}
