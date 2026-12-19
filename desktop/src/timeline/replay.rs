use super::{SessionView, Timeline};
use serde_json::json;

// Exercise production reducers with synthetic RPC messages, without a model key.
#[test]
fn command_churn() {
    let mut view = SessionView::default();
    let mut timeline = Timeline::default();
    let mut contractions = 0;
    let started = std::time::Instant::now();
    for n in 0..50 {
        let id = format!("cmd-{n}");
        for event in [
            json!({"type":"message_start","message":{"role":"assistant"}}),
            json!({"type":"message_end","message":{"role":"assistant","content":[
                {"type":"thinking","thinking":"plan"},
                {"type":"toolCall","id":id,"name":"bash","arguments":{"command":"pwd"}}]}}),
            json!({"type":"tool_execution_start","toolCallId":id}),
            json!({"type":"tool_execution_update","toolCallId":id,"partialResult":{"content":[{"type":"text","text":"out"}]}}),
            json!({"type":"tool_execution_end","toolCallId":id,"isError":false}),
        ] {
            let before = timeline.rows.len();
            view.apply(&event, n);
            timeline.event(&view, event["type"].as_str().unwrap());
            contractions += usize::from(before > timeline.rows.len());
            assert_eq!(timeline.list.item_count(), timeline.rows.len());
        }
    }
    eprintln!(
        "50 commands: {contractions} contractions in {:?}",
        started.elapsed()
    );
    assert_eq!(contractions, 0);
    assert_eq!(timeline.rows.len(), 1);
}

#[test]
fn long_output_only_remeasures_expanded_commands_once_per_batch() {
    let mut v = SessionView::default();
    let mut t = Timeline::default();
    v.apply(&json!({"type":"session_loaded","messages":[{"role":"assistant","content":[{"type":"toolCall","name":"bash","id":"a","arguments":{}}]}]}),1);
    t.event(&v, "session_loaded");
    let e = json!({"type":"tool_execution_update","toolCallId":"a","partialResult":{"content":[{"type":"text","text":"line\n".repeat(10000)}]}});
    v.apply(&e, 2);
    assert!(t.delta(&v, &e, 1, &Default::default(), false));
    assert!(!t.flush_deltas());
    let open = std::collections::HashMap::from([("tool-1-a".into(), true)]);
    for _ in 0..100 {
        assert!(t.delta(&v, &e, 1, &open, false));
    }
    assert_eq!(t.pending_rows, vec![0]);
    assert!(t.flush_deltas());
    assert_eq!(v.tools["a"].partial_text.lines().count(), 10000);
    t.anchor_fold(0);
    assert!(!t.list.is_following_tail());
}

#[test]
fn elapsed_thinking_freezes_at_end() {
    let mut t = Timeline::default();
    let v = SessionView::default();
    for (at, kind) in [(100, "thinking_start"), (2350, "thinking_end")] {
        t.track_thinking(&v,&json!({"type":"message_update","assistantMessageEvent":{"type":kind,"contentIndex":2}}),at);
    }
    assert_eq!(t.thinking_ms(0, 2), Some(2250));
    t.track_thinking(&v, &json!({"type":"session_loaded"}), 3500);
    assert_eq!(t.thinking_ms(0, 2), None);
}

#[test]
fn alternating_groups_with_parallel_failures_match_replay() {
    let mut view = SessionView::default();
    let mut timeline = Timeline::default();
    for n in 0..30 {
        let a = format!("a{n}");
        let b = format!("b{n}");
        for ev in [
            json!({"type":"message_start","message":{"role":"assistant"}}),
            json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}),
            json!({"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"plan"}}),
            json!({"type":"message_end","message":{"role":"assistant","content":[
                {"type":"thinking","thinking":"plan"},
                {"type":"toolCall","id":a,"name":"read","arguments":{"path":"file"}},
                {"type":"toolCall","id":b,"name":"bash","arguments":{"command":"pwd"}}]}}),
            json!({"type":"tool_execution_start","toolCallId":a}),
            json!({"type":"tool_execution_start","toolCallId":b}),
            json!({"type":"tool_execution_end","toolCallId":b,"isError":true}),
            json!({"type":"tool_execution_end","toolCallId":a,"isError":false}),
            json!({"type":"message_start","message":{"role":"assistant"}}),
            json!({"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"progress"}]}}),
        ] {
            view.apply(&ev, n);
            if !timeline.delta(&view, &ev, 1, &Default::default(), false) {
                timeline.event(&view, ev["type"].as_str().unwrap());
            }
            let mut replay = Timeline::default();
            replay.event(&view, "session_loaded");
            assert_eq!(timeline.rows, replay.rows);
        }
    }
    assert_eq!(timeline.rows.len(), 90);
    for chunk in timeline.rows.chunks_exact(3) {
        assert!(chunk[0].activity);
        assert!(!chunk[1].activity && !chunk[2].activity);
    }
}

#[test]
fn disconnected_commands_escape_collapsed_groups() {
    let mut v = SessionView::default();
    let mut t = Timeline::default();
    for ev in [
        json!({"type":"agent_start"}),
        json!({"type":"message_start","message":{"role":"assistant"}}),
        json!({"type":"message_end","message":{"role":"assistant","content":[
            {"type":"thinking","thinking":"run"},
            {"type":"toolCall","name":"bash","id":"a","arguments":{}}]}}),
        json!({"type":"tool_execution_start","toolCallId":"a"}),
    ] {
        v.apply(&ev, 1);
        t.event(&v, ev["type"].as_str().unwrap());
    }
    assert_eq!(t.rows.len(), 1);
    v.disconnected(2);
    t.event(&v, "agent_settled");
    assert!(
        t.rows
            .iter()
            .any(|r| !r.activity && r.parts.iter().any(|(i, b)| *i == 0 && b.contains(&1)))
    );
}
