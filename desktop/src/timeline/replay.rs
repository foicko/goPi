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
