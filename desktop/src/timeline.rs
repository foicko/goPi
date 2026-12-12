//! 每个工作区维护独立的滚动锚点。只在可见行请求 Markdown 状态。
use crate::state::{Block, Item, SessionView, ToolStatus};
use gpui_kit::component::text::{TextView, TextViewState};
use gpui_kit::component::{Sizable, Size};
use gpui_kit::*;
use std::{cell::RefCell, collections::VecDeque, ops::Range};

struct CachedBlock {
    key: (i64, usize),
    state: Entity<TextViewState>,
    done: bool,
}
pub struct Timeline {
    pub list: ListState,
    pub rows: Vec<Range<usize>>,
    base: i64,
    cache: RefCell<VecDeque<CachedBlock>>,
}
impl Default for Timeline {
    fn default() -> Self {
        let list = ListState::new(0, ListAlignment::Top, px(380.));
        list.set_follow_mode(FollowMode::Tail);
        Self {
            list,
            rows: vec![],
            base: 0,
            cache: RefCell::default(),
        }
    }
}

// 仅折叠纯只读且已成功的步骤，失败、审批、文本回复和写操作始终留在主列表。
fn reads(view: &SessionView, i: usize) -> usize {
    let Item::Assistant {
        blocks,
        error_message: None,
        stop_reason,
        ..
    } = &view.items[i]
    else {
        return 0;
    };
    if matches!(stop_reason.as_deref(), Some("error" | "aborted")) {
        return 0;
    }
    let mut count = 0;
    for block in blocks {
        match block {
            Block::Tool { tool_call_id }
                if view.tools.get(tool_call_id).is_some_and(|t| {
                    t.status == ToolStatus::Success
                        && matches!(
                            t.name.as_str(),
                            "read" | "grep" | "find" | "ls" | "read_session_message"
                        )
                }) =>
            {
                count += 1
            }
            Block::Text { text, .. } if text.trim().is_empty() => {}
            Block::Thinking { done: true, .. } => {}
            _ => return 0,
        }
    }
    count
}
fn rows(view: &SessionView, range: Range<usize>) -> Vec<Range<usize>> {
    let mut result = Vec::new();
    let mut i = range.start;
    while i < range.end {
        let start = i;
        i += 1;
        if reads(view, start) > 0 {
            while i < range.end && reads(view, i) > 0 {
                i += 1;
            }
        }
        result.push(start..i);
    }
    result
}

impl Timeline {
    pub fn stable(&self, i: usize) -> i64 {
        self.base + i as i64
    }
    pub fn group_count(view: &SessionView, range: Range<usize>) -> usize {
        if range.len() == 1 {
            return reads(view, range.start);
        }
        range.map(|i| reads(view, i)).sum()
    }
    pub fn prepend(&mut self, view: &SessionView, added: usize) {
        if added == 0 {
            return;
        }
        self.base -= added as i64;
        for r in &mut self.rows {
            r.start += added;
            r.end += added;
        }
        let older = rows(view, 0..added);
        self.list.splice(0..0, older.len());
        self.rows.splice(0..0, older);
    }
    pub fn event(&mut self, view: &SessionView, ty: &str) {
        if ty == "session_loaded" {
            *self = Self::default();
            self.rows = rows(view, 0..view.items.len());
            self.list.reset(self.rows.len());
            self.list.set_follow_mode(FollowMode::Tail);
            return;
        }
        if ty == "message_end"
            && let Some(i) = view.items.len().checked_sub(1)
        {
            let key = self.stable(i);
            for block in self.cache.get_mut().iter_mut().filter(|b| b.key.0 == key) {
                block.done = false;
            }
        }
        let old = self.rows.len();
        let prev = self.rows.last().map_or(0, |r| r.end);
        if view.items.len() > prev {
            let new = rows(view, prev..view.items.len());
            self.list.splice(old..old, new.len());
            self.rows.extend(new);
        }
        if ty == "tool_execution_end" && self.rows.len() >= 2 {
            let last = self.rows.len() - 1;
            if reads(view, self.rows[last].start) > 0 && reads(view, self.rows[last - 1].start) > 0
            {
                let end = self.rows.pop().unwrap().end;
                self.rows[last - 1].end = end;
                self.list.splice(last..last + 1, 0);
            }
        }
        let n = self.rows.len();
        if n > 0 {
            self.list.remeasure_items(n.saturating_sub(2)..n);
        }
    }
    pub fn markdown(&self, i: usize, j: usize, text: &str, done: bool, cx: &mut App) -> AnyElement {
        let key = (self.stable(i), j);
        let mut cache = self.cache.borrow_mut();
        let block = if let Some(index) = cache.iter().position(|b| b.key == key) {
            let mut b = cache.remove(index).unwrap();
            if !b.done || !done {
                b.state.update(cx, |state, cx| state.set_text(text, cx));
                b.done = done;
            }
            b
        } else {
            CachedBlock {
                key,
                state: cx.new(|cx| TextViewState::markdown(text, cx)),
                done,
            }
        };
        let element = TextView::new(&block.state)
            .code_block_actions(move |code, _, _| {
                let offset = code.span.as_ref().map_or(0, |span| span.start);
                gpui_kit::component::clipboard::Clipboard::new(SharedString::from(format!(
                    "code-{}-{}-{offset}",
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
    use super::{ListOffset, SessionView, Timeline, px, rows};
    use serde_json::json;
    #[test]
    fn grouping_does_not_hide_errors_or_changes() {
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
        assert_eq!(rows(&view, 0..5), vec![0..2, 2..3, 3..4, 4..5]);
        assert_eq!(Timeline::group_count(&view, 0..2), 2);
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
        assert_eq!(timeline.list.item_count(), 1049);
        assert_eq!(timeline.list.logical_scroll_top().item_ix, 548);
    }
}
