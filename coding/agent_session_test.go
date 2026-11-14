package coding

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
	"gopi/session"
	"gopi/tools/env"
	"gopi/tools/shell"
)

const overloaded = "HTTP 529 overloaded_error: Overloaded"

func newTestSession(t *testing.T, p *faux.Provider, sm *session.Manager, retry ai.RetryPolicy) *AgentSession {
	t.Helper()
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	s, err := NewSession(Options{
		Model:         ai.Model{ID: "m", API: faux.API, Provider: "faux"},
		Provider:      p,
		Env:           env.NewMemory("/proj", nil),
		Shell:         &sh,
		ThinkingLevel: ai.ThinkingLow,
	}, sm, retry)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func prompt(text string) protocol.RunRequest {
	return protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}}}
}

// checkRun 像运行时那样在最后补上 agent_settled，再用 CheckStream 检查整条流（重试事件的规则在流这一层）。
func checkRun(t *testing.T, rec *protocol.Recorder, aborted bool) {
	t.Helper()
	var buf bytes.Buffer
	events := append(rec.Events(), json.RawMessage(`{"type":"agent_settled","aborted":`+map[bool]string{true: "true", false: "false"}[aborted]+`}`))
	for i, e := range events {
		line, _ := json.Marshal(protocol.Envelope{ID: int64(i + 1), At: int64(i), Event: e})
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := protocol.CheckStream(&buf); err != nil {
		t.Fatalf("%v\nevents: %v", err, rec.Types())
	}
}

func count(types []string, typ string) int {
	n := 0
	for _, x := range types {
		if x == typ {
			n++
		}
	}
	return n
}

// 消息在 message_end 时写进文件；重新打开文件创建的 AgentSession 带着完整的历史继续对话。
func TestAgentSessionPersistsAndRestores(t *testing.T) {
	dir := t.TempDir()
	sm, err := session.Create("/proj", dir)
	if err != nil {
		t.Fatal(err)
	}
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("write", map[string]any{"path": "a.txt", "content": "x"}))),
		faux.Reply(faux.Message(faux.Text("written"))),
	)
	s := newTestSession(t, p, sm, ai.RetryPolicy{})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("write a.txt"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)

	var types []string
	for _, e := range sm.Entries() {
		types = append(types, e.Type)
	}
	// 第一次运行前记下模型和思考强度，然后是 user → assistant(toolCall) → toolResult → assistant。
	if got := strings.Join(types, ","); got != "model_change,thinking_level_change,message,message,message,message" {
		t.Fatalf("entries = %s", got)
	}

	reopened, err := session.Open(sm.File())
	if err != nil {
		t.Fatal(err)
	}
	p2 := faux.New(faux.Reply(faux.Message(faux.Text("I remember"))))
	s2 := newTestSession(t, p2, reopened, ai.RetryPolicy{})
	if err := s2.Run(context.Background(), prompt("what did you do?"), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	if n := len(p2.Calls()[0].Messages); n != 5 {
		t.Fatalf("restored context has %d messages, want 5 (4 restored + new prompt)", n)
	}
	// 模型、思考强度没变：不重复记录。
	if n := len(reopened.Entries()); n != 8 {
		t.Errorf("want 8 entries after the second run, got %d", n)
	}
}

// 两次 529 之后成功：auto_retry_start 两次（attempt 1、2），成功的回复一结束就发 auto_retry_end {success: true}。
// 失败的回复不留在 agent 的历史里，但会话文件里都有。
func TestAgentSessionRetriesTransientErrors(t *testing.T) {
	sm := session.InMemory("/proj")
	p := faux.New(
		faux.Reply(faux.Error(overloaded)),
		faux.Reply(faux.Error(overloaded)),
		faux.Reply(faux.Message(faux.Text("ok"))),
	)
	s := newTestSession(t, p, sm, ai.RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: time.Millisecond})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("hi"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	types := rec.Types()
	if count(types, protocol.AutoRetryStart) != 2 || count(types, protocol.AutoRetryEnd) != 1 || count(types, protocol.AgentStart) != 3 {
		t.Fatalf("events = %v", types)
	}
	events := rec.Events()
	for i, typ := range types {
		if typ == protocol.AutoRetryEnd && !strings.Contains(string(events[i]), `"success":true,"attempt":2`) {
			t.Errorf("auto_retry_end = %s", events[i])
		}
	}
	if msgs := s.Agent().State().Messages; len(msgs) != 2 {
		t.Errorf("agent history has %d messages, want 2 (prompt + successful reply)", len(msgs))
	}
	if n := len(sm.BuildSessionContext().Messages); n != 4 {
		t.Errorf("session has %d messages, want 4 (prompt, two failures, reply)", n)
	}
	// 第三次请求的上下文里只有用户消息，没有前两次失败的回复。
	if n := len(p.Calls()[2].Messages); n != 1 {
		t.Errorf("retry request has %d messages, want 1", n)
	}
}

// 次数用完：最后发 auto_retry_end {success: false}，带着最后一次的错误。
func TestAgentSessionRetryExhausted(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error(overloaded)), faux.Reply(faux.Error(overloaded)))
	s := newTestSession(t, p, nil, ai.RetryPolicy{Enabled: true, MaxRetries: 1, BaseDelay: time.Millisecond})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("hi"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	events := rec.Events()
	last := string(events[len(events)-1])
	if !strings.Contains(last, `"type":"auto_retry_end","success":false,"attempt":1,"finalError":"HTTP 529`) {
		t.Fatalf("last event = %s", last)
	}
}

// 不是临时性的错误（例如 key 不对）：不重试。
func TestAgentSessionDoesNotRetryPermanentErrors(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error("HTTP 401 authentication_error: invalid x-api-key")))
	s := newTestSession(t, p, nil, ai.DefaultRetryPolicy)
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("hi"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	if n := count(rec.Types(), protocol.AutoRetryStart); n != 0 {
		t.Fatalf("retried a permanent error: %v", rec.Types())
	}
}

// 等待重试时被中断：马上返回，发 auto_retry_end {finalError: "Retry cancelled"}。
func TestAgentSessionAbortDuringRetryWait(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error(overloaded)))
	s := newTestSession(t, p, nil, ai.RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	var rec protocol.Recorder
	emit := func(ev any) {
		rec.Emit(ev)
		if _, ok := ev.(protocol.AutoRetryStartEvent); ok {
			cancel()
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, prompt("hi"), protocol.RunIO{Emit: emit}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	checkRun(t, &rec, true)
	events := rec.Events()
	if last := string(events[len(events)-1]); !strings.Contains(last, `"finalError":"Retry cancelled"`) {
		t.Fatalf("last event = %s", last)
	}
}
