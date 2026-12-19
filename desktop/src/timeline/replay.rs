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
