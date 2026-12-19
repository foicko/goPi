package anthropic

import (
	"context"
	"os"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/sse"
)

func runTranslator(t *testing.T, file string) (*ai.AssistantMessage, []ai.Event) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &ai.AssistantMessage{Content: []ai.Content{}}
	var events []ai.Event
	tr := newTranslator(out, func(ev ai.Event) bool { events = append(events, ev); return true })
	if err := tr.translate(context.Background(), f); err != nil {
		t.Fatalf("translate: %v", err)
	}
	if err := tr.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	return out, events
}

func compress(events []ai.Event) string {
	var parts []string
	for _, ev := range events {
		s := string(ev.Type)
		if len(parts) == 0 || parts[len(parts)-1] != s {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

func TestTranslateRecordedText(t *testing.T) {
	out, events := runTranslator(t, "testdata/text.sse")

	if got, want := compress(events), "thinking_start thinking_delta thinking_end text_start text_delta text_end"; got != want {
		t.Fatalf("events:\n got  %s\n want %s", got, want)
	}
	if len(out.Content) != 2 {
		t.Fatalf("content = %#v", out.Content)
	}
	th := out.Content[0].(ai.ThinkingContent)
	if !strings.HasPrefix(th.Thinking, "我们需要回答中文") || th.ThinkingSignature != "064421c8-1c35-4001-88ce-c40e88f0e6a4" {
		t.Fatalf("thinking = %+v", th)
	}
	if got := out.Text(); got != "Go 是一种由 Google 开发的、语法简洁、原生支持并发和垃圾回收的静态类型编译型编程语言，常用于后端服务、云原生和网络编程。" {
		t.Fatalf("text = %q", got)
	}
	for _, ev := range events {
		if ev.Type == ai.EventTextEnd && ev.Content != out.Text() {
			t.Fatalf("text_end content = %q", ev.Content)
		}
		if ev.Type == ai.EventThinkingEnd && ev.Content != th.Thinking {
			t.Fatalf("thinking_end content mismatch")
		}
	}
	want := ai.Usage{Input: 36, Output: 105, Reasoning: 69, TotalTokens: 141}
	if out.Usage != want {
		t.Fatalf("usage = %+v, want %+v", out.Usage, want)
	}
	if out.StopReason != ai.StopReasonStop || out.ResponseID != "064421c8-1c35-4001-88ce-c40e88f0e6a4" {
		t.Fatalf("stop=%s id=%s", out.StopReason, out.ResponseID)
	}
}

func TestTranslateRecordedToolCalls(t *testing.T) {
	out, events := runTranslator(t, "testdata/tool.sse")

	want := "thinking_start thinking_delta thinking_end " +
		"toolcall_start toolcall_delta toolcall_end toolcall_start toolcall_delta toolcall_end"
	if got := compress(events); got != want {
		t.Fatalf("events:\n got  %s\n want %s", got, want)
	}
	calls := out.ToolCalls()
	if len(calls) != 2 {
		t.Fatalf("tool calls = %#v", calls)
	}
	expect := []struct{ id, args string }{
		{"call_00_bTfthKL1TYenvft28ZD96044", `{"path": "go.mod"}`},
		{"call_01_82siMLfqO81Gnj1cblbX6746", `{"path": "README.md"}`},
	}
	for i, e := range expect {
		if calls[i].ID != e.id || calls[i].Name != "read_file" || string(calls[i].Arguments) != e.args || calls[i].ArgumentsError != "" {
			t.Errorf("call %d = %+v", i, calls[i])
		}
	}
	var starts, ends int
	for _, ev := range events {
		switch ev.Type {
		case ai.EventToolCallStart:
			if ev.ToolCall == nil || ev.ToolCall.Name != "read_file" || ev.ToolCall.ID == "" {
				t.Fatalf("toolcall_start = %+v", ev)
			}
			starts++
		case ai.EventToolCallEnd:
			if ev.ToolCall == nil || string(ev.ToolCall.Arguments) != expect[ends].args {
				t.Fatalf("toolcall_end = %+v", ev.ToolCall)
			}
			ends++
		}
	}
	if starts != 2 || ends != 2 {
		t.Fatalf("starts=%d ends=%d", starts, ends)
	}
	if out.StopReason != ai.StopReasonToolUse {
		t.Fatalf("stop = %s", out.StopReason)
	}
	if want := (ai.Usage{Input: 298, Output: 114, Reasoning: 46, TotalTokens: 412}); out.Usage != want {
		t.Fatalf("usage = %+v", out.Usage)
	}
}

func TestParseArguments(t *testing.T) {
	cases := []struct {
		in, args string
		hasErr   bool
	}{
		{``, `{}`, false},
		{`  `, `{}`, false},
		{`{"path": "go.mod"}`, `{"path": "go.mod"}`, false},
		{`{"pa`, `{}`, true},
		{`["a"]`, `{}`, true},
		{`null`, `{}`, true},
	}
	for _, c := range cases {
		args, errMsg := ai.ParseToolArguments(c.in)
		if string(args) != c.args || (errMsg != "") != c.hasErr {
			t.Errorf("ai.ParseToolArguments(%q) = %s, %q", c.in, args, errMsg)
		}
	}
}

func TestMapStopReason(t *testing.T) {
	cases := map[string]ai.StopReason{
		"end_turn": ai.StopReasonStop, "max_tokens": ai.StopReasonLength, "tool_use": ai.StopReasonToolUse,
		"refusal": ai.StopReasonError, "pause_turn": ai.StopReasonStop, "stop_sequence": ai.StopReasonStop,
	}
	for in, want := range cases {
		if got, _, err := mapStopReason(in); err != nil || got != want {
			t.Errorf("%s -> %s, %v", in, got, err)
		}
	}
	if _, _, err := mapStopReason("something_new"); err == nil {
		t.Error("unknown stop reason should be an error")
	}
}

func TestFallbackToDataTypeWithoutSSEEventHeader(t *testing.T) {
	out := &ai.AssistantMessage{}
	tr := newTranslator(out, func(ai.Event) bool { return true })
	for _, data := range []string{
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	} {
		if err := tr.handle(sse.Event{Data: data}); err != nil {
			t.Fatalf("handle(%s): %v", data, err)
		}
	}
	if err := tr.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if out.Text() != "hi" || out.StopReason != ai.StopReasonStop {
		t.Fatalf("out = %+v", out)
	}
}
