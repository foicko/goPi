use crate::state::{Block, Item, SessionView, ToolStatus};
use gpui_kit::component::text::{TextView, TextViewState};
use gpui_kit::component::{Sizable, Size};
use gpui_kit::*;
use std::{
    cell::{Cell, RefCell},
    collections::VecDeque,
    ops::Range,
    rc::Rc,
};

struct CachedBlock {
    session: u64,
    key: (i64, usize),
    state: Entity<TextViewState>,
    revision: u64,
    text_hash: u64,
    text_len: usize,
}
pub struct Timeline {
    pub list: ListState,
    pub rows: Vec<Row>,
    base: i64,
    session_key: u64,
    pending_rows: Vec<usize>,
    thinking: std::collections::HashMap<(i64, usize), (u64, Option<u64>)>,
    cache: RefCell<VecDeque<CachedBlock>>,
    scroll_edges: Rc<Cell<(bool, bool)>>,
}
impl Default for Timeline {
    fn default() -> Self {
        let list = ListState::new(0, ListAlignment::Top, px(380.));
        list.set_follow_mode(FollowMode::Tail);
        Self {
            list,
            rows: vec![],
            base: 0,
            session_key: 0,
            pending_rows: vec![],
            thinking: Default::default(),
            cache: RefCell::default(),
            scroll_edges: Rc::new(Cell::new((true, true))),
        }
    }
}

fn fnv1a(s: &str) -> u64 {
    s.bytes().fold(0xcbf29ce484222325u64, |hash, b| {
        (hash ^ u64::from(b)).wrapping_mul(0x100000001b3)
    })
}

mod projection;
use projection::{Row, append_rows};

impl Timeline {
    pub fn bind_scroll(&self, owner: WeakEntity<crate::app::DesktopApp>) {
        let edges = self.scroll_edges.clone();
        // GPUI holds a mutable borrow on ListState while invoking scroll_handler,
        // so read scroll state exclusively from `ev` and defer entity notifications.
        self.list.set_scroll_handler(move |ev, _, cx| {
            let next = (ev.visible_range.start <= 2, ev.is_following_tail);
            if edges.replace(next) != next {
                let owner = owner.clone();
                cx.defer(move |cx| {
                    let _ = owner.update(cx, |app, cx| app.notify(crate::app::Dirty::THREAD, cx));
                });
            }
        });
    }
    pub fn stable(&self, i: usize) -> i64 {
        self.base + i as i64
    }
    pub fn row_for_detail(&self, view: &SessionView, index: u64) -> Option<usize> {
        self.rows.iter().position(|row| {
            row.parts.iter().any(|(i, range)| match &view.items[*i] {
                Item::User { detail, .. } => *detail == Some(index),
                Item::Assistant { blocks, .. } => blocks[range.clone()].iter().any(|b| {
                    matches!(
                        b,
                        Block::Tool { tool_call_id }
                            if view.tools.get(tool_call_id).is_some_and(|t| t.detail == Some(index))
                    )
                }),
                _ => false,
            })
        })
    }
    pub fn prepend(&mut self, view: &SessionView, added: usize) {
        if added == 0 {
            return;
        }
        self.base -= added as i64;
        for row in &mut self.rows {
            for (i, _) in &mut row.parts {
                *i += added;
            }
        }
        let mut older = Vec::new();
        append_rows(&mut older, view, 0..added);
        if older.last().is_some_and(|r| r.activity)
            && let Some(first) = self.rows.first_mut().filter(|r| r.activity)
        {
            let mut merged = older.pop().unwrap();
            merged.parts.append(&mut first.parts);
            *first = merged;
            self.list.remeasure_items(0..1);
        }
        self.list.splice(0..0, older.len());
        self.rows.splice(0..0, older);
    }
    pub fn track_thinking(&mut self, view: &SessionView, ev: &serde_json::Value, now: u64) {
        let e = &ev["assistantMessageEvent"];
        let key = (
            self.stable(view.items.len().saturating_sub(1)),
            e["contentIndex"].as_u64().unwrap_or(0) as usize,
        );
        match ev["type"].as_str() {
            Some("session_loaded") => self.thinking.clear(),
            Some("message_update") if e["type"] == "thinking_start" => {
                self.thinking.insert(key, (now, None));
            }
            Some("message_update") if e["type"] == "thinking_end" => {
                if let Some((_, end)) = self.thinking.get_mut(&key) {
                    *end = Some(now);
                }
            }
            Some("message_end" | "agent_settled") => {
                for (_, end) in self.thinking.values_mut() {
                    end.get_or_insert(now);
                }
            }
            _ => {}
        }
    }
    pub fn thinking_ms(&self, i: usize, j: usize) -> Option<u64> {
        self.thinking.get(&(self.stable(i), j)).map(|(start, end)| {
            end.unwrap_or_else(crate::app::now_ms)
                .saturating_sub(*start)
        })
    }
    pub fn anchor_fold(&self, row: usize) {
        let top = self.list.logical_scroll_top();
        self.list.pause_following_tail();
        self.list.remeasure_items(row..row + 1);
        self.list.scroll_to(top);
    }
    // Content-only events never change the projection. Defer measuring until the batch ends.
    pub fn delta(
        &mut self,
        view: &SessionView,
        ev: &serde_json::Value,
        id: u64,
        folds: &std::collections::HashMap<String, bool>,
        auto_thinking: bool,
    ) -> bool {
        let event = &ev["assistantMessageEvent"];
        let last = view.items.len().saturating_sub(1);
        let j = event["contentIndex"].as_u64().unwrap_or(0) as usize;
        let args_delta = ev["type"] == "message_update" && event["type"] == "toolcall_delta";
        let (row, detail) = if ev["type"] == "tool_execution_update" || args_delta {
            let tool = if args_delta {
                let Some(Item::Assistant { blocks, .. }) = view.items.last() else {
                    return false;
                };
                let Some(Block::Tool { tool_call_id }) = blocks.get(j) else {
                    return false;
                };
                tool_call_id.as_str()
            } else {
                ev["toolCallId"].as_str().unwrap_or_default()
            };
            if !folds
                .get(&format!("tool-{id}-{tool}"))
                .copied()
                .unwrap_or(false)
            {
                return true;
            }
            let index = self.rows.iter().rposition(|r| {
                r.parts.iter().rev().any(|(i, range)| {
                    let Item::Assistant { blocks, .. } = &view.items[*i] else {
                        return false;
                    };
                    blocks[range.clone()]
                        .iter()
                        .any(|b| matches!(b,Block::Tool{tool_call_id} if tool_call_id==tool))
                })
            });
            (index, true)
        } else if ev["type"] == "message_update"
            && matches!(
                event["type"].as_str(),
                Some("text_delta" | "thinking_delta")
            )
        {
            let thinking = event["type"] == "thinking_delta";
            if thinking
                && !folds
                    .get(&format!("th-{id}-{}-{j}", self.stable(last)))
                    .copied()
                    .unwrap_or(auto_thinking)
            {
                return true;
            }
            (
                self.rows.iter().rposition(|r| {
                    r.parts
                        .iter()
                        .any(|(i, range)| *i == last && range.contains(&j))
                }),
                thinking,
            )
        } else {
            return false;
        };
        let Some(ix) = row else { return false };
        let r = &self.rows[ix];
        if detail && r.summary(view).is_some() {
            let (i, range) = &r.parts[0];
            if !folds
                .get(&format!(
                    "activity-{id}-{}-{}",
                    self.stable(*i),
                    range.start
                ))
                .copied()
                .unwrap_or(true)
            {
                return true;
            }
        }
        if !self.pending_rows.contains(&ix) {
            self.pending_rows.push(ix)
        }
        true
    }
    pub fn flush_deltas(&mut self) -> bool {
        let dirty = !self.pending_rows.is_empty();
        for ix in self.pending_rows.drain(..) {
            if ix < self.rows.len() {
                self.list.remeasure_items(ix..ix + 1);
            }
        }
        dirty
    }
    pub fn event(&mut self, view: &SessionView, ty: &str) {
        if ty == "session_loaded" {
            self.rows.clear();
            self.base = 0;
            self.session_key = if view.session_id.is_empty() {
                view.history_id
            } else {
                fnv1a(&view.session_id)
            };
            self.scroll_edges.set((true, true));
            append_rows(&mut self.rows, view, 0..view.items.len());
            self.list.reset(self.rows.len());
            self.list.set_follow_mode(FollowMode::Tail);
            return;
        }
        let old = self.rows.len();
        let mut start = self
            .rows
            .last()
            .map_or(0, |r| r.parts.last().unwrap().0 + 1);
        if start > 0
            && (start == view.items.len() || ty == "agent_settled")
            && matches!(
                ty,
                "message_update"
                    | "agent_settled"
                    | "message_end"
                    | "tool_execution_end"
                    | "tool_execution_start"
                    | "tool_approval_request"
                    | "tool_approval_resolved"
            )
        {
            start -= 1;
            while let Some(row) = self.rows.last_mut() {
                if row.parts.last().unwrap().0 != start {
                    break;
                }
                row.parts.pop();
                if !row.parts.is_empty() {
                    break;
                }
                self.rows.pop();
            }
        }
        let mut dirty = self.rows.len().saturating_sub(1);
        if ty == "tool_execution_update" && start > 0 {
            while dirty > 0
                && self.rows[dirty - 1]
                    .parts
                    .last()
                    .is_some_and(|(i, _)| *i == start - 1)
            {
                dirty -= 1;
            }
        }
        append_rows(&mut self.rows, view, start..view.items.len());
        let n = self.rows.len();
        if old != n {
            self.list.splice(old.min(n)..old, n.saturating_sub(old));
        }
        if dirty < n {
            self.list.remeasure_items(dirty..n);
        }
    }
    /// Drops cached Markdown so code blocks are highlighted again with the
    /// current theme.
    pub fn forget_markdown(&self) {
        self.cache.borrow_mut().clear();
        self.list.remeasure();
    }
    pub fn markdown(
        &self,
        i: usize,
        j: usize,
        text: &str,
        revision: u64,
        cx: &mut App,
    ) -> AnyElement {
        let session = self.session_key;
        let key = (self.stable(i), j);
        let text_hash = fnv1a(text);
        let text_len = text.len();
        let mut cache = self.cache.borrow_mut();
        let block = if let Some(index) = cache
            .iter()
            .position(|b| b.session == session && b.key == key)
        {
            let mut b = cache.remove(index).unwrap();
            if b.revision != revision || b.text_len != text_len || b.text_hash != text_hash {
                b.state.update(cx, |state, cx| state.set_text(text, cx));
                b.revision = revision;
                b.text_hash = text_hash;
                b.text_len = text_len;
            }
            b
        } else {
            CachedBlock {
                session,
                key,
                state: cx.new(|cx| TextViewState::markdown(text, cx)),
                revision,
                text_hash,
                text_len,
            }
        };
        let element = TextView::new(&block.state)
            .code_block_actions(move |code, _, _| {
                let offset = code.span.as_ref().map_or(0, |span| span.start);
                gpui_kit::component::clipboard::Clipboard::new(SharedString::from(format!(
                    "code-{session}-{}-{}-{offset}",
                    key.0, key.1
                )))
                .with_size(Size::Small)
                .value(code.code())
            })
            .into_any_element();
        cache.push_front(block);
        cache.truncate(96);
        element
    }
}

#[cfg(test)]
mod tests {
    use super::{ListOffset, SessionView, Timeline, px};
    use serde_json::json;
    #[test]
    fn grouping_keeps_errors_visible() {
        let mut view = SessionView::default();
        let mut messages = vec![];
        for (id, name, failed) in [
            ("a", "read", false),
            ("b", "grep", false),
            ("c", "read", true),
            ("d", "write", false),
            ("e", "ls", false),
        ] {
            messages.push(json!({"role":"assistant","content":[{"type":"toolCall","name":name,"id":id,"arguments":{}}]}));
            messages.push(json!({"role":"toolResult","toolCallId":id,"isError":failed}));
        }
        view.apply(&json!({"type":"session_loaded","messages":messages}), 0);
        let mut timeline = Timeline::default();
        timeline.event(&view, "session_loaded");
        assert_eq!(timeline.rows.len(), 3);
        assert_eq!(
            timeline.rows[0].summary(&view).unwrap(),
            "读取文件 1 次 · 调用工具 1 次"
        );
        assert_eq!(timeline.rows[1].parts, vec![(2, 0..1)]);
        assert!(!timeline.rows[1].activity);
        assert_eq!(timeline.rows[2].parts.len(), 2);
    }
    #[test]
    fn text_splits_activity_and_repeated_edits_count_one_file() {
        let mut view = SessionView::default();
        view.apply(&json!({"type":"session_loaded","messages":[
            {"role":"assistant","content":[
                {"type":"thinking","thinking":"plan"},
                {"type":"text","text":" "},
                {"type":"toolCall","id":"a","name":"powershell","arguments":{}},
                {"type":"text","text":"progress"},
                {"type":"toolCall","id":"b","name":"write","arguments":{"path":"x"}},
                {"type":"toolCall","id":"c","name":"edit","arguments":{"path":"x"}}]},
            {"role":"toolResult","toolCallId":"a"},
            {"role":"toolResult","toolCallId":"b"},
            {"role":"toolResult","toolCallId":"c"},
            {"role":"assistant","content":[{"type":"thinking","thinking":"verify"},{"type":"text","text":"done"}]}
        ]}), 0);
        let mut timeline = Timeline::default();
        timeline.event(&view, "session_loaded");
        let rows = &timeline.rows;
        assert_eq!(rows.len(), 4);
        assert_eq!(rows[0].summary(&view).unwrap(), "思考 1 次 · 执行 1 条命令");
        assert_eq!(rows[1].parts, vec![(0, 3..4)]);
        assert_eq!(rows[2].summary(&view).unwrap(), "思考 1 次 · 修改 1 个文件");
        assert_eq!(rows[3].parts, vec![(1, 1..2)]);
    }

    #[test]
    fn live_group_includes_running_commands_and_matches_replay() {
        let mut view = SessionView::default();
        let mut timeline = Timeline::default();
        for ev in [
            json!({"type":"message_start","message":{"role":"assistant"}}),
            json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}),
            json!({"type":"message_end","message":{"role":"assistant","content":[
                {"type":"thinking","thinking":"plan"},{"type":"toolCall","id":"a","name":"bash","arguments":{}}]}}),
            json!({"type":"tool_approval_request","toolCallId":"a"}),
            json!({"type":"tool_approval_resolved","toolCallId":"a","decision":"once"}),
            json!({"type":"tool_execution_start","toolCallId":"a"}),
            json!({"type":"tool_execution_end","toolCallId":"a","isError":false}),
            json!({"type":"message_start","message":{"role":"assistant"}}),
            json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}),
            json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_end","contentIndex":0,"content":"ok"}}),
            json!({"type":"message_end","message":{"role":"assistant","stopReason":"aborted","content":[{"type":"thinking","thinking":"ok"}]}}),
        ] {
            view.apply(&ev, 1);
            let ty = ev["type"].as_str().unwrap();
            timeline.event(&view, ty);
            let mut replay = Timeline::default();
            replay.event(&view, "session_loaded");
            assert_eq!(timeline.rows, replay.rows);
            assert_eq!(timeline.list.item_count(), timeline.rows.len());
            if ty == "tool_approval_request" {
                assert!(!timeline.rows.last().unwrap().activity);
                assert_eq!(timeline.rows.len(), 2);
            }
            if ty == "tool_execution_start" {
                assert_eq!(timeline.rows.len(), 1);
            }
            if ty == "tool_execution_end" {
                assert_eq!(timeline.rows.len(), 1);
                assert_eq!(
                    timeline.rows[0].summary(&view).unwrap(),
                    "思考 1 次 · 执行 1 条命令"
                );
            }
        }
        assert_eq!(timeline.rows.len(), 2);
        assert!(!timeline.rows[1].activity);
    }

    #[test]
    fn prepend_merges_adjacent_activity() {
        let mut timeline = Timeline::default();
        let mut view = SessionView::default();
        let msg = json!({"role":"assistant","content":[{"type":"thinking","thinking":"test"}]});
        view.apply(
            &json!({"type":"session_loaded","historyId":1,"before":1,"messages":[msg]}),
            0,
        );
        timeline.event(&view, "session_loaded");
        view.prepend(&json!({"historyId":1,"before":0,"messages":[msg]}));
        timeline.prepend(&view, 1);
        assert_eq!(timeline.list.item_count(), 1);
        assert_eq!(timeline.rows[0].summary(&view).unwrap(), "思考 2 次");
    }

    #[test]
    fn prepend_keeps_the_reading_anchor_and_stable_keys() {
        let mut timeline = Timeline::default();
        let mut view = SessionView::default();
        let message =
            json!({"role":"user","timestamp":1,"content":[{"type":"text","text":"hello"}]});
        view.apply(&json!({"type":"session_loaded","historyId":11,"before":48,"messages":vec![message.clone();1000]}),0);
        timeline.event(&view, "session_loaded");
        timeline.list.pause_following_tail();
        timeline.list.scroll_to(ListOffset {
            item_ix: 500,
            offset_in_item: px(4.),
        });
        let key = timeline.stable(500);
        view.prepend(&json!({"historyId":11,"before":0,"messages":vec![message;48]}));
        timeline.prepend(&view, 48);
        assert_eq!(timeline.list.item_count(), 1048);
        assert_eq!(timeline.stable(548), key);
        assert_eq!(timeline.list.logical_scroll_top().item_ix, 548);
        assert!(!timeline.list.is_following_tail());
        view.apply(
            &json!({"type":"message_start","message":{"role":"assistant"}}),
            100,
        );
        timeline.event(&view, "message_start");
        assert_eq!(timeline.list.item_count(), 1048); // empty start has no layout
        view.apply(&json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}),101);
        timeline.event(&view, "message_update");
        assert_eq!(timeline.list.item_count(), 1049);
        assert_eq!(timeline.list.logical_scroll_top().item_ix, 548);
    }

    #[test]
    fn row_for_detail_tracks_row_after_prepend() {
        let mut timeline = Timeline::default();
        let mut view = SessionView::default();
        view.apply(
            &json!({
                "type": "session_loaded",
                "historyId": 7,
                "before": 2,
                "messages": [
                    {"role": "user", "timestamp": 2, "detailIndex": 5, "content": [{"type": "text", "text": "pic"}]},
                    {"role": "assistant", "content": [{"type": "toolCall", "id": "t1", "name": "read", "arguments": {}}]},
                    {"role": "toolResult", "toolCallId": "t1", "detailIndex": 6}
                ]
            }),
            0,
        );
        timeline.event(&view, "session_loaded");
        assert_eq!(timeline.row_for_detail(&view, 5), Some(0));
        assert_eq!(timeline.row_for_detail(&view, 6), Some(1));
        view.prepend(&json!({
            "historyId": 7,
            "before": 0,
            "messages": [
                {"role": "user", "timestamp": 1, "content": [{"type": "text", "text": "older 1"}]},
                {"role": "user", "timestamp": 1, "content": [{"type": "text", "text": "older 2"}]}
            ]
        }));
        timeline.prepend(&view, 2);
        assert_eq!(timeline.row_for_detail(&view, 5), Some(2));
        assert_eq!(timeline.row_for_detail(&view, 6), Some(3));
        assert_eq!(timeline.row_for_detail(&view, 99), None);
    }

    #[test]
    fn summary_skips_blank_thinking_and_sums_tool_duration() {
        let mut view = SessionView::default();
        view.apply(
            &json!({
                "type": "session_loaded",
                "messages": [
                    {"role": "assistant", "content": [
                        {"type": "thinking", "thinking": "   "},
                        {"type": "thinking", "thinking": "plan"},
                        {"type": "toolCall", "id": "a", "name": "bash", "arguments": {"command": "echo 1"}},
                        {"type": "toolCall", "id": "b", "name": "bash", "arguments": {"command": "echo 2"}}
                    ]},
                    {"role": "toolResult", "toolCallId": "a"},
                    {"role": "toolResult", "toolCallId": "b"}
                ]
            }),
            0,
        );
        view.tools.get_mut("a").unwrap().duration_ms = Some(1200);
        view.tools.get_mut("b").unwrap().duration_ms = Some(800);
        let mut timeline = Timeline::default();
        timeline.event(&view, "session_loaded");
        assert_eq!(timeline.rows.len(), 1);
        assert_eq!(
            timeline.rows[0].summary(&view).unwrap(),
            "思考 1 次 · 执行 2 条命令"
        );
        assert_eq!(timeline.rows[0].duration_ms(&view), 2000);
    }
}

#[cfg(test)]
mod replay;
