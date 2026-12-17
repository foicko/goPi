package faux

import (
	"context"
	"strings"
	"testing"
	"time"

	"gopi/ai"
)

var model = ai.Model{ID: "faux-model", API: API, Provider: "faux"}

func userCtx(text string) ai.Context {
	return ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}}}}
}

func types(t *testing.T, s *ai.EventStream) []string {
	t.Helper()
	var out []string
	for ev := range s.All() {
		if n := len(out); n > 0 && out[n-1] == string(ev.Type) {
			continue
		}
		out = append(out, string(ev.Type))
	}
	return out
}

func TestScriptedTwoTurns(t *testing.T) {
	p := New(
		Reply(Message(Thinking("想一想"), Text("我来读一下文件，然后告诉你结果。"), ToolCallWithID("c1", "read", map[string]any{"path": "go.mod"}))),
		Reply(Message(Text("模块名是 gopi"))),
	)

	s := p.Stream(context.Background(), model, userCtx("hi"), ai.StreamOptions{})
	got := strings.Join(types(t, s), " ")
	want := "start thinking_start thinking_delta thinking_end text_start text_delta text_end toolcall_start toolcall_delta toolcall_end done"
	if got != want {
		t.Fatalf("events:\n got  %s\n want %s", got, want)
	}
	m := s.Result()
	if m.StopReason != ai.StopReasonToolUse || m.Provider != "faux" || m.Model != "faux-model" || m.API != API {
		t.Fatalf("message = %+v", m)
	}
	tc := m.ToolCalls()[0]
	if tc.ID != "c1" || string(tc.Arguments) != `{"path":"go.mod"}` {
		t.Fatalf("tool call = %+v", tc)
	}
	if m.Usage.Input == 0 || m.Usage.Output == 0 {
		t.Fatalf("usage should be estimated: %+v", m.Usage)
	}

	second := p.Stream(context.Background(), model, userCtx("again"), ai.StreamOptions{}).Result()
	if second.Text() != "模块名是 gopi" || second.StopReason != ai.StopReasonStop {
		t.Fatalf("second = %+v", second)
	}
	if p.Remaining() != 0 || len(p.Calls()) != 2 {
		t.Fatalf("remaining=%d calls=%d", p.Remaining(), len(p.Calls()))
	}
}

func TestScriptExhaustedReturnsError(t *testing.T) {
	m := New().Stream(context.Background(), model, userCtx("hi"), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || !strings.Contains(m.ErrorMessage, "no more scripted responses") {
		t.Fatalf("got %+v", m)
	}
}

func TestDynamicStepSeesContext(t *testing.T) {
	p := New(func(conv ai.Context) *ai.AssistantMessage {
		last := conv.Messages[len(conv.Messages)-1].(*ai.UserMessage)
		return Message(Text("echo: " + last.Content[0].(ai.TextContent).Text))
	})
	if got := p.Stream(context.Background(), model, userCtx("ping"), ai.StreamOptions{}).Result().Text(); got != "echo: ping" {
		t.Fatalf("got %q", got)
	}
}

func TestCallsAreSnapshots(t *testing.T) {
	p := New(Reply(Message(Text("ok"))))
	conv := userCtx("hi")
	p.Stream(context.Background(), model, conv, ai.StreamOptions{}).Result()
	conv.Messages = append(conv.Messages, &ai.UserMessage{})
	if n := len(p.Calls()[0].Messages); n != 1 {
		t.Fatalf("recorded context changed: %d messages", n)
	}
}

func TestAbortKeepsPartial(t *testing.T) {
	p := New(Reply(Message(Text(strings.Repeat("字", 200)))))
	p.ChunkSize = 4
	p.Delay = 2 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := p.Stream(ctx, model, userCtx("hi"), ai.StreamOptions{})
	n := 0
	for ev := range s.All() {
		if ev.Type == ai.EventTextDelta {
			n++
			if n == 3 {
				cancel()
			}
		}
	}
	m := s.Result()
	if m.StopReason != ai.StopReasonAborted {
		t.Fatalf("stop = %s", m.StopReason)
	}
	text := m.Text()
	if text == "" || len([]rune(text)) >= 200 {
		t.Fatalf("partial text has %d runes", len([]rune(text)))
	}
}

func TestErrorAndTruncatedSteps(t *testing.T) {
	p := New(Reply(Error("HTTP 500", Text("half"))), Reply(Truncated(ToolCall("write", `{"path":"a"}`))))
	m := p.Stream(context.Background(), model, userCtx("x"), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || m.ErrorMessage != "HTTP 500" || m.Text() != "half" {
		t.Fatalf("error step = %+v", m)
	}
	m = p.Stream(context.Background(), model, userCtx("x"), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonLength {
		t.Fatalf("truncated step = %+v", m)
	}
}

func TestOnRequestHook(t *testing.T) {
	var body string
	New(Reply(Message(Text("ok")))).Stream(context.Background(), model, userCtx("hello"), ai.StreamOptions{
		OnRequest: func(b []byte) { body = string(b) },
	}).Result()
	if !strings.Contains(body, `"hello"`) {
		t.Fatalf("OnRequest body = %s", body)
	}
}

func TestRegistryDispatch(t *testing.T) {
	r := ai.Registry{API: New(Reply(Message(Text("via registry"))))}
	if got := r.Stream(context.Background(), model, userCtx("x"), ai.StreamOptions{}).Result().Text(); got != "via registry" {
		t.Fatalf("got %q", got)
	}
	m := r.Stream(context.Background(), ai.Model{API: "unknown"}, userCtx("x"), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || !strings.Contains(m.ErrorMessage, "unknown") {
		t.Fatalf("unknown api = %+v", m)
	}
}
