package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// runEvents 取出某个 golden 场景第 n 次运行（从 0 起）的事件，不含 agent_settled。
func runEvents(t *testing.T, scenario string, n int) []json.RawMessage {
	t.Helper()
	var runs [][]json.RawMessage
	var cur []json.RawMessage
	for _, line := range bytes.Split(bytes.TrimSpace(render(scenarios[scenario])), []byte("\n")) {
		var env Envelope
		if err := json.Unmarshal(line, &env); err != nil {
			t.Fatal(err)
		}
		if TypeOf(env.Event) == AgentSettled {
			if cur != nil {
				runs = append(runs, cur)
			}
			cur = nil
			continue
		}
		cur = append(cur, env.Event)
	}
	return runs[n]
}

// 正向测试：所有 golden 场景里的每一次运行都必须通过 Check。
func TestCheckAcceptsGoldenRuns(t *testing.T) {
	for _, c := range []struct {
		name string
		n    int
	}{{"text", 0}, {"tools", 0}, {"approval", 0}, {"abort", 0}, {"abort", 1}, {"errors", 0}} {
		if err := Check(runEvents(t, c.name, c.n)); err != nil {
			t.Errorf("%s run %d: %v", c.name, c.n, err)
		}
	}
}

// 每个变异都模拟一个实现 agent 时容易犯的错误，Check 必须报出来。
// 变异测试（mutation testing）：拿一个合法的事件序列，故意改坏一处（删掉、调换、改字段），
// 确认 Check 能发现。只有正向测试的话，一个"什么都接受"的 Check 也能通过。
func TestCheckRejectsCommonMistakes(t *testing.T) {
	drop := func(pred func(i int, typ string, raw string) bool) func([]json.RawMessage) []json.RawMessage {
		return func(evs []json.RawMessage) []json.RawMessage {
			var out []json.RawMessage
			for i, e := range evs {
				if !pred(i, TypeOf(e), string(e)) {
					out = append(out, e)
				}
			}
			return out
		}
	}
	replace := func(old, new string) func([]json.RawMessage) []json.RawMessage {
		return func(evs []json.RawMessage) []json.RawMessage {
			out := make([]json.RawMessage, len(evs))
			for i, e := range evs {
				out[i] = json.RawMessage(strings.Replace(string(e), old, new, 1))
			}
			return out
		}
	}
	cases := []struct {
		name, scenario string
		run            int
		mutate         func([]json.RawMessage) []json.RawMessage
		want           string
	}{
		{"missing agent_end", "text", 0, drop(func(_ int, typ, _ string) bool { return typ == AgentEnd }), "missing agent_end"},
		{"no agent_start", "text", 0, drop(func(i int, _, _ string) bool { return i == 0 }), "first event must be agent_start"},
		{"missing turn_start", "text", 0, drop(func(_ int, typ, _ string) bool { return typ == TurnStart }), "inside a turn"},
		{"update outside message", "text", 0, drop(func(_ int, typ, raw string) bool {
			return typ == MessageStart && strings.Contains(raw, `"role":"assistant"`)
		}), "inside an assistant message"},
		{"block never ended", "text", 0, drop(func(_ int, _, raw string) bool { return strings.Contains(raw, `"text_end"`) }), "never ended"},
		{"wrong content index", "text", 0, replace(`"type":"text_start","contentIndex":1`, `"type":"text_start","contentIndex":2`), "want 1"},
		{"start/done leaked into message_update", "text", 0, replace(`"type":"text_start"`, `"type":"start"`), "not a block event"},
		// 中断后最容易漏掉的：工具调用没有对应的 toolResult。
		{"tool call without result", "abort", 0, drop(func(_ int, typ, raw string) bool {
			return (typ == MessageStart || typ == MessageEnd) && strings.Contains(raw, `"role":"toolResult"`)
		}), "has no toolResult"},
		{"result before tool end", "tools", 0, func(evs []json.RawMessage) []json.RawMessage {
			// 把第一个 tool_execution_end 挪到它的 toolResult 消息后面。
			for i, e := range evs {
				if TypeOf(e) == ToolExecutionEnd {
					out := append([]json.RawMessage{}, evs[:i]...)
					out = append(out, evs[i+1], evs[i+2], e)
					return append(out, evs[i+3:]...)
				}
			}
			return evs
		}, "before its tool_execution_end"},
		{"unknown tool call id", "tools", 0, replace(`"type":"tool_execution_start","args":{"path":"go.mod"},"toolCallId":"toolu_01"`, `"type":"tool_execution_start","args":{"path":"go.mod"},"toolCallId":"toolu_99"`), "not a tool call"},
		{"denied but not an error", "approval", 0, func(evs []json.RawMessage) []json.RawMessage {
			out := make([]json.RawMessage, len(evs))
			copy(out, evs)
			for i, e := range evs {
				if TypeOf(e) == ToolExecutionEnd && strings.Contains(string(e), "toolu_12") {
					out[i] = json.RawMessage(strings.Replace(string(e), `"isError":true`, `"isError":false`, 1))
				}
			}
			return out
		}, "isError false"},
		{"resolved without request", "approval", 0, drop(func(_ int, typ, _ string) bool { return typ == ToolApprovalRequest }), "without a pending request"},
		{"tool runs while approval pending", "approval", 0, drop(func(_ int, typ, _ string) bool { return typ == ToolApprovalResolved }), "waiting for approval"},
		{"turn_end toolResults incomplete", "tools", 0, func(evs []json.RawMessage) []json.RawMessage {
			out := make([]json.RawMessage, len(evs))
			copy(out, evs)
			for i, e := range evs {
				if TypeOf(e) == TurnEnd && strings.Contains(string(e), "toolu_02") {
					var m map[string]any
					json.Unmarshal(e, &m)
					m["toolResults"] = m["toolResults"].([]any)[:1]
					out[i], _ = json.Marshal(m)
				}
			}
			return out
		}, "toolResults"},
		{"agent_end message count", "text", 0, func(evs []json.RawMessage) []json.RawMessage {
			out := append([]json.RawMessage{}, evs[:len(evs)-1]...)
			return append(out, json.RawMessage(`{"type":"agent_end","messages":[]}`))
		}, "agent_end has 0 messages"},
		{"response_raw before message_end", "text", 0, func(evs []json.RawMessage) []json.RawMessage {
			i := slices.IndexFunc(evs, func(e json.RawMessage) bool { return TypeOf(e) == ResponseRaw })
			raw := evs[i]
			out := slices.Delete(slices.Clone(evs), i, i+1)
			return slices.Insert(out, i-1, raw)
		}, "still open"},
		{"unknown event", "text", 0, func(evs []json.RawMessage) []json.RawMessage {
			out := append([]json.RawMessage{}, evs[:2]...)
			out = append(out, json.RawMessage(`{"type":"turn_begin"}`))
			return append(out, evs[2:]...)
		}, "unknown event type"},
		{"tools after aborted message", "abort", 1, func(evs []json.RawMessage) []json.RawMessage {
			// 在被中断的 assistant 消息之后插入一个工具执行。
			for i, e := range evs {
				if TypeOf(e) == TurnEnd {
					out := append([]json.RawMessage{}, evs[:i]...)
					out = append(out, json.RawMessage(`{"type":"tool_execution_start","toolCallId":"x","toolName":"bash","args":{}}`))
					return append(out, evs[i:]...)
				}
			}
			return evs
		}, "no tools may run"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.mutate(runEvents(t, c.scenario, c.run)))
			if err == nil {
				t.Fatal("Check accepted an invalid sequence")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// 整条流的外层规则：id 连续、每次运行后有 agent_settled、两次运行之间不能有别的事件。
func TestCheckStreamEnvelopeRules(t *testing.T) {
	good := string(render(scenarios["text"]))
	lines := strings.Split(strings.TrimSpace(good), "\n")
	cases := map[string]struct{ stream, want string }{
		"gap in ids":        {strings.Join(append(lines[:3:3], lines[4:]...), "\n"), "id must follow"},
		"missing settled":   {strings.Join(lines[:len(lines)-1], "\n"), "inside a run"},
		"settled too early": {lines[0] + "\n" + strings.Replace(lines[len(lines)-1], fmt.Sprintf(`"id":%d`, len(lines)), `"id":2`, 1), "before agent_end"},
		"bare settled":      {`{"id":1,"at":1,"event":{"type":"agent_settled","aborted":false}}`, "needs errorMessage"},
		"event between runs": {good + fmt.Sprintf(`{"id":%d,"at":1763000001000,"event":{"type":"turn_start"}}`, len(lines)+1),
			"between runs"},
	}
	for name, c := range cases {
		err := CheckStream(strings.NewReader(c.stream))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want error mentioning %q", name, err, c.want)
		}
	}
}

// restream 把事件重新编号成一条合法的 Envelope 流，变异测试改完事件后用它，id 和时间戳不会先出错。
func restream(events []json.RawMessage) string {
	var b strings.Builder
	for i, e := range events {
		line, _ := json.Marshal(Envelope{ID: int64(i + 1), At: int64(1000 + i), Event: e})
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// streamEvents 取出某个 golden 场景的全部事件（不含 Envelope 外层）。
func streamEvents(t *testing.T, scenario string) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	for _, line := range bytes.Split(bytes.TrimSpace(render(scenarios[scenario])), []byte("\n")) {
		var env Envelope
		if err := json.Unmarshal(line, &env); err != nil {
			t.Fatal(err)
		}
		out = append(out, env.Event)
	}
	return out
}

// session_loaded、自动重试、压缩和队列的位置规则（24–30）。
func TestCheckStreamRetryAndSessionRules(t *testing.T) {
	index := func(evs []json.RawMessage, typ string, nth int) int {
		for i, e := range evs {
			if TypeOf(e) == typ {
				if nth == 0 {
					return i
				}
				nth--
			}
		}
		t.Fatalf("no %s #%d", typ, nth)
		return -1
	}
	without := func(evs []json.RawMessage, i int) []json.RawMessage {
		return append(append([]json.RawMessage(nil), evs[:i]...), evs[i+1:]...)
	}
	insert := func(evs []json.RawMessage, i int, e json.RawMessage) []json.RawMessage {
		out := append([]json.RawMessage(nil), evs[:i]...)
		return append(append(out, e), evs[i:]...)
	}
	retry := streamEvents(t, "retry")
	success := index(retry, AutoRetryEnd, 0)
	cases := map[string]struct {
		events []json.RawMessage
		want   string
	}{
		"success end missing": {without(retry, success), "auto_retry_end missing"},
		"success end late": {
			insert(without(retry, success), success+1, retry[success]), "directly follow"},
		"second retry start missing": {without(retry, index(retry, AutoRetryStart, 1)), "expected agent_settled"},
		"attempt skipped": {
			insert(without(retry, index(retry, AutoRetryStart, 1)), index(retry, AutoRetryStart, 1),
				json.RawMessage(`{"type":"auto_retry_start","attempt":3,"maxAttempts":3,"delayMs":8000,"errorMessage":"x"}`)),
			"attempt 3, want 2"},
		"retry after success": {
			insert(streamEvents(t, "text"), len(streamEvents(t, "text"))-1,
				json.RawMessage(`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"x"}`)),
			"stopReason error"},
		"session_loaded inside a run": {
			insert(streamEvents(t, "session")[1:], 2, streamEvents(t, "session")[0]), "between operations"},
	}
	comp := streamEvents(t, "compaction")
	compEnd := index(comp, CompactionEnd, 0)
	retryEnd := index(comp, CompactionEnd, 1)
	cases["compaction_end missing"] = struct {
		events []json.RawMessage
		want   string
	}{without(comp, compEnd), "compaction_end missing"}
	cases["willRetry without a retry run"] = struct {
		events []json.RawMessage
		want   string
	}{without(comp, retryEnd+1), "expected agent_start after compaction_end"}
	cases["compaction inside a run"] = struct {
		events []json.RawMessage
		want   string
	}{insert(comp, 2, json.RawMessage(`{"type":"compaction_start","reason":"threshold"}`)), "after agent_end or between runs"}
	queue := streamEvents(t, "queue")
	cases["second run without a queued message"] = struct {
		events []json.RawMessage
		want   string
	}{without(queue, index(queue, QueueUpdate, 4)), "expected agent_settled"}
	cases["queue_update without followUp"] = struct {
		events []json.RawMessage
		want   string
	}{insert(queue, 3, json.RawMessage(`{"type":"queue_update","steering":[]}`)), "missing steering or followUp"}
	if err := CheckStream(strings.NewReader(restream(queue))); err != nil {
		t.Fatalf("queue stream: %v", err)
	}
	if err := CheckStream(strings.NewReader(restream(comp))); err != nil {
		t.Fatalf("compaction stream: %v", err)
	}
	if err := CheckStream(strings.NewReader(restream(retry))); err != nil {
		t.Fatalf("restream broke the valid stream: %v", err)
	}
	for name, c := range cases {
		err := CheckStream(strings.NewReader(restream(c.events)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want error mentioning %q", name, err, c.want)
		}
	}
}

// Recorder 接受任何能序列化成 JSON 的值（map、结构体都行），序列化失败的记下来由 Err 报告。
func TestRecorder(t *testing.T) {
	var rec Recorder
	rec.Emit(map[string]any{"type": AgentStart})
	rec.Emit(struct {
		Type string `json:"type"`
	}{AgentEnd})
	rec.Emit(func() {}) // 不能序列化
	if got := strings.Join(rec.Types(), ","); got != "agent_start,agent_end" {
		t.Fatalf("types = %s", got)
	}
	if rec.Err() == nil {
		t.Fatal("expected marshal error")
	}
}
