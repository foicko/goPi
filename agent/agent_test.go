package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
)

var testModel = ai.Model{ID: "faux-model", API: faux.API, Provider: "faux"}

func echoTool() *Tool {
	return &Tool{
		Tool: ai.Tool{
			Name:        "echo",
			Description: "Echo the text back.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
		},
		Label: "echo",
		Execute: func(ctx context.Context, id string, args json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error) {
			var p struct{ Text string }
			if err := json.Unmarshal(args, &p); err != nil {
				return ToolResult{}, err
			}
			return ToolResult{Content: []ai.Content{ai.TextContent{Text: p.Text}}, Details: map[string]any{"len": len(p.Text)}}, nil
		},
	}
}

func funcTool(name string, fn func(ctx context.Context, args json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error)) *Tool {
	return &Tool{
		Tool:  ai.Tool{Name: name, Description: name, Parameters: json.RawMessage(`{"type":"object"}`)},
		Label: name,
		Execute: func(ctx context.Context, id string, args json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error) {
			return fn(ctx, args, onUpdate)
		},
	}
}

func text(s string) ToolResult { return ToolResult{Content: []ai.Content{ai.TextContent{Text: s}}} }

func userMsg(s string) *ai.UserMessage {
	return &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: s}}}
}

func newAgent(p ai.Provider, tools ...*Tool) *Agent {
	return New(Options{SystemPrompt: "test", Model: testModel, Provider: p, Tools: tools})
}

func runChecked(t *testing.T, ctx context.Context, a *Agent, prompt string, approve protocol.ApproveFunc) *protocol.Recorder {
	t.Helper()
	var rec protocol.Recorder
	if err := a.Run(ctx, protocol.RunRequest{Prompt: userMsg(prompt)}, protocol.RunIO{Emit: rec.Emit, Approve: approve}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := rec.Err(); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := protocol.Check(rec.Events()); err != nil {
		t.Fatalf("contract violated: %v\nevents:\n%s", err, dump(rec.Events()))
	}
	return &rec
}

func dump(events []json.RawMessage) string {
	var b strings.Builder
	for i, e := range events {
		fmt.Fprintf(&b, "%3d %s\n", i, e)
	}
	return b.String()
}

func toolResults(t *testing.T, rec *protocol.Recorder) []*ai.ToolResultMessage {
	t.Helper()
	var out []*ai.ToolResultMessage
	for _, raw := range rec.Events() {
		if protocol.TypeOf(raw) != protocol.MessageEnd {
			continue
		}
		var ev struct{ Message json.RawMessage }
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatal(err)
		}
		m, err := ai.DecodeMessage(ev.Message)
		if err != nil {
			t.Fatal(err)
		}
		if tr, ok := m.(*ai.ToolResultMessage); ok {
			out = append(out, tr)
		}
	}
	return out
}

func resultText(m *ai.ToolResultMessage) string {
	var parts []string
	for _, c := range m.Content {
		if tc, ok := c.(ai.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "")
}

func assertNoOrphanToolCalls(t *testing.T, msgs []ai.Message) {
	t.Helper()
	results := map[string]bool{}
	for _, m := range msgs {
		if tr, ok := m.(*ai.ToolResultMessage); ok {
			results[tr.ToolCallID] = true
		}
	}
	for _, m := range msgs {
		am, ok := m.(*ai.AssistantMessage)
		if !ok || am.StopReason == ai.StopReasonError || am.StopReason == ai.StopReasonAborted {
			continue
		}
		for _, tc := range am.ToolCalls() {
			if !results[tc.ID] {
				t.Errorf("tool call %s (%s) has no toolResult", tc.ID, tc.Name)
			}
		}
	}
}

func TestTextOnly(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Thinking("想一想"), faux.Text("你好！"))))
	a := newAgent(p)
	rec := runChecked(t, context.Background(), a, "hi", nil)

	want := []string{"agent_start", "turn_start", "message_start", "message_end", "message_start"}
	if got := rec.Types()[:5]; !slices.Equal(got, want) {
		t.Errorf("first events = %v, want %v", got, want)
	}
	st := a.State()
	if len(st.Messages) != 2 || st.Messages[1].(*ai.AssistantMessage).Text() != "你好！" {
		t.Errorf("history = %+v", st.Messages)
	}
	if st.IsStreaming {
		t.Error("still streaming after Run returned")
	}
	if got := p.Calls()[0].SystemPrompt; got != "test" {
		t.Errorf("system prompt = %q", got)
	}
}

func TestToolCallsThenAnswer(t *testing.T) {
	c1 := faux.ToolCall("echo", map[string]any{"text": "one"})
	c2 := faux.ToolCall("echo", map[string]any{"text": "two"})
	p := faux.New(
		faux.Reply(faux.Message(faux.Text("我调两次"), c1, c2)),
		faux.Reply(faux.Message(faux.Text("完成"))),
	)
	a := newAgent(p, echoTool())
	rec := runChecked(t, context.Background(), a, "go", nil)

	rs := toolResults(t, rec)
	if len(rs) != 2 || resultText(rs[0]) != "one" || resultText(rs[1]) != "two" {
		t.Fatalf("tool results = %+v", rs)
	}
	if string(rs[0].Details) != `{"len":3}` {
		t.Errorf("details = %s", rs[0].Details)
	}
	second := p.Calls()[1].Messages
	if len(second) != 4 || second[2].(*ai.ToolResultMessage).ToolCallID != c1.ID || second[3].(*ai.ToolResultMessage).ToolCallID != c2.ID {
		t.Errorf("second request messages = %+v", second)
	}
	if got := len(a.State().Messages); got != 5 {
		t.Errorf("history has %d messages, want 5", got)
	}
}

func TestToolErrorsBecomeResults(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(
			faux.ToolCall("nope", nil),
			faux.ToolCall("echo", map[string]any{"text": 3}),
			faux.ToolCall("echo", map[string]any{}),
			faux.ToolCall("boom", nil),
			faux.ToolCall("panic", nil),
		)),
		faux.Reply(faux.Message(faux.Text("ok"))),
	)
	boom := funcTool("boom", func(context.Context, json.RawMessage, ToolUpdateFunc) (ToolResult, error) {
		return ToolResult{}, errors.New("disk on fire")
	})
	panicky := funcTool("panic", func(context.Context, json.RawMessage, ToolUpdateFunc) (ToolResult, error) {
		panic("oops")
	})
	a := newAgent(p, echoTool(), boom, panicky)
	rec := runChecked(t, context.Background(), a, "go", nil)

	rs := toolResults(t, rec)
	if len(rs) != 5 {
		t.Fatalf("got %d results", len(rs))
	}
	checks := []struct {
		isError bool
		substr  string
	}{
		{true, "Tool nope not found"},
		{false, "3"},
		{true, "Validation failed"},
		{true, "disk on fire"},
		{true, "panicked"},
	}
	for i, c := range checks {
		if rs[i].IsError != c.isError || !strings.Contains(resultText(rs[i]), c.substr) {
			t.Errorf("result %d = isError %v %q, want %v containing %q", i, rs[i].IsError, resultText(rs[i]), c.isError, c.substr)
		}
	}
}

func TestApprovalDenyAndAllow(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("echo", map[string]any{"text": "a"}), faux.ToolCall("echo", map[string]any{"text": "b"}))),
		faux.Reply(faux.Message(faux.Text("你拒绝了第二个"))),
	)
	a := newAgent(p, echoTool())
	var asked []string
	approve := func(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
		asked = append(asked, string(req.Args))
		if len(asked) == 2 {
			return protocol.DecisionDeny, nil
		}
		return protocol.DecisionOnce, nil
	}
	rec := runChecked(t, context.Background(), a, "go", approve)

	if len(asked) != 2 || asked[0] != `{"text":"a"}` {
		t.Errorf("approval requests = %v", asked)
	}
	rs := toolResults(t, rec)
	if rs[0].IsError || !rs[1].IsError || resultText(rs[1]) != DeniedReason {
		t.Errorf("results = %q (%v), %q (%v)", resultText(rs[0]), rs[0].IsError, resultText(rs[1]), rs[1].IsError)
	}
}

func TestAbortWhileWaitingForApproval(t *testing.T) {
	for _, mode := range []ToolExecutionMode{ToolExecutionSequential, ToolExecutionParallel} {
		t.Run(string(mode), func(t *testing.T) {
			p2 := faux.New(
				faux.Reply(faux.Message(faux.ToolCall("echo", map[string]any{"text": "a"}), faux.ToolCall("echo", map[string]any{"text": "b"}))),
				faux.Reply(faux.Message(faux.Text("不应该请求到这里"))),
			)
			a := New(Options{Model: testModel, Provider: p2, Tools: []*Tool{echoTool()}, ToolExecution: mode})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			approve := func(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
				calls++
				cancel()
				<-ctx.Done()
				return "", ctx.Err()
			}
			rec := runChecked(t, ctx, a, "go", approve)

			if calls != 1 {
				t.Errorf("approve called %d times, want 1 (the second call is aborted without asking)", calls)
			}
			rs := toolResults(t, rec)
			if len(rs) != 2 || resultText(rs[0]) != msgOperationAborted || resultText(rs[1]) != msgOperationAborted {
				t.Fatalf("results = %+v", rs)
			}
			if p2.Remaining() != 1 {
				t.Errorf("model was requested again after abort")
			}
			types := rec.Types()
			if types[len(types)-2] != "turn_end" || types[len(types)-1] != "agent_end" {
				t.Errorf("run should end right after the turn: %v", types)
			}
			assertNoOrphanToolCalls(t, a.State().Messages)
		})
	}
}

func TestAbortMidStream(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text(strings.Repeat("很长的回答", 50)))))
	p.Delay = 2 * time.Millisecond
	a := newAgent(p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := 0
	unsub := a.Subscribe(func(ev Event) {
		if _, ok := ev.(MessageUpdate); ok {
			updates++
			if updates == 3 {
				cancel()
			}
		}
	})
	defer unsub()
	runChecked(t, ctx, a, "go", nil)

	last := a.State().Messages[1].(*ai.AssistantMessage)
	if last.StopReason != ai.StopReasonAborted || last.Text() == "" {
		t.Errorf("assistant = %s %q, want aborted with partial text", last.StopReason, last.Text())
	}

	p.Delay = 0
	p.Push(faux.Reply(faux.Message(faux.Text("继续"))))
	runChecked(t, context.Background(), a, "again", nil)
	assertNoOrphanToolCalls(t, p.Calls()[1].Messages)
}

func TestAbortDuringToolExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	slow := funcTool("slow", func(ctx context.Context, _ json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error) {
		onUpdate(text("working"))
		close(started)
		<-ctx.Done()
		return ToolResult{}, errors.New("Command aborted")
	})
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("slow", nil), faux.ToolCall("echo", map[string]any{"text": "x"}))),
	)
	a := New(Options{Model: testModel, Provider: p, Tools: []*Tool{slow, echoTool()}, ToolExecution: ToolExecutionSequential})
	go func() { <-started; cancel() }()
	rec := runChecked(t, ctx, a, "go", nil)

	rs := toolResults(t, rec)
	if len(rs) != 2 || resultText(rs[0]) != "Command aborted" || resultText(rs[1]) != msgOperationAborted {
		t.Fatalf("results = %q, %q", resultText(rs[0]), resultText(rs[1]))
	}
	assertNoOrphanToolCalls(t, a.State().Messages)
}

func TestTruncatedToolCallsAreNotExecuted(t *testing.T) {
	executed := false
	tool := funcTool("write", func(context.Context, json.RawMessage, ToolUpdateFunc) (ToolResult, error) {
		executed = true
		return text("wrote"), nil
	})
	p := faux.New(
		faux.Reply(faux.Truncated(faux.ToolCall("write", map[string]any{"path": "a"}))),
		faux.Reply(faux.Message(faux.Text("我重新来"))),
	)
	a := newAgent(p, tool)
	rec := runChecked(t, context.Background(), a, "go", nil)
	if executed {
		t.Error("tool from a truncated message was executed")
	}
	rs := toolResults(t, rec)
	if len(rs) != 1 || !strings.Contains(resultText(rs[0]), "output token limit") {
		t.Errorf("results = %+v", rs)
	}
	if p.Remaining() != 0 {
		t.Error("loop should continue after a truncated message")
	}
}

func TestProviderError(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error("429 Too Many Requests", faux.ToolCall("echo", map[string]any{"text": "x"}))))
	a := newAgent(p, echoTool())
	rec := runChecked(t, context.Background(), a, "go", nil)
	if len(toolResults(t, rec)) != 0 {
		t.Error("tools ran after an error message")
	}
	if got := a.State().ErrorMessage; got != "429 Too Many Requests" {
		t.Errorf("ErrorMessage = %q", got)
	}
}

func TestTransformContextError(t *testing.T) {
	p := faux.New()
	a := New(Options{Model: testModel, Provider: p, TransformContext: func(context.Context, []ai.Message) ([]ai.Message, error) {
		return nil, errors.New("compaction failed")
	}})
	runChecked(t, context.Background(), a, "go", nil)
	if got := a.State().ErrorMessage; got != "compaction failed" {
		t.Errorf("ErrorMessage = %q", got)
	}
	if len(p.Calls()) != 0 {
		t.Error("provider called after TransformContext failed")
	}
}

func TestParallelKeepsOrder(t *testing.T) {
	secondDone := make(chan struct{})
	first := funcTool("first", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		<-secondDone
		time.Sleep(50 * time.Millisecond)
		return text("1"), nil
	})
	second := funcTool("second", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		defer close(secondDone)
		return text("2"), nil
	})
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("first", nil), faux.ToolCall("second", nil))),
		faux.Reply(faux.Message(faux.Text("done"))),
	)
	a := newAgent(p, first, second)
	rec := runChecked(t, context.Background(), a, "go", nil)

	var endOrder []string
	for _, raw := range rec.Events() {
		if protocol.TypeOf(raw) == protocol.ToolExecutionEnd {
			var e struct{ ToolName string }
			json.Unmarshal(raw, &e)
			endOrder = append(endOrder, e.ToolName)
		}
	}
	if !slices.Equal(endOrder, []string{"second", "first"}) {
		t.Errorf("end order = %v (tools should run concurrently)", endOrder)
	}
	rs := toolResults(t, rec)
	if resultText(rs[0]) != "1" || resultText(rs[1]) != "2" {
		t.Errorf("result order = %q, %q", resultText(rs[0]), resultText(rs[1]))
	}
}

func TestUpdatesNeverFollowEnd(t *testing.T) {
	var wg sync.WaitGroup
	leaky := funcTool("leaky", func(ctx context.Context, _ json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error) {
		onUpdate(text("a"))
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(5 * time.Millisecond)
			onUpdate(text("late"))
		}()
		return text("done"), nil
	})
	p := faux.New(faux.Reply(faux.Message(faux.ToolCall("leaky", nil))), faux.Reply(faux.Message(faux.Text("ok"))))
	a := newAgent(p, leaky)
	var mu sync.Mutex
	var late bool
	a.Subscribe(func(ev Event) {
		if u, ok := ev.(ToolExecutionUpdate); ok && resultTextOf(u.PartialResult) == "late" {
			mu.Lock()
			late = true
			mu.Unlock()
		}
	})
	runChecked(t, context.Background(), a, "go", nil)
	wg.Wait()
	if late {
		t.Error("an update arrived after tool_execution_end")
	}
}

func resultTextOf(r ToolResult) string {
	if len(r.Content) == 0 {
		return ""
	}
	tc, _ := r.Content[0].(ai.TextContent)
	return tc.Text
}

func TestSteeringAndFollowUp(t *testing.T) {
	var a *Agent
	tool := funcTool("work", func(context.Context, json.RawMessage, ToolUpdateFunc) (ToolResult, error) {
		a.Steer(userMsg("顺便看看 README"))
		a.FollowUp(userMsg("最后跑一下测试"))
		return text("done"), nil
	})
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("work", nil))),
		faux.Reply(faux.Message(faux.Text("README 看过了"))),
		faux.Reply(faux.Message(faux.Text("测试通过"))),
	)
	a = newAgent(p, tool)
	runChecked(t, context.Background(), a, "go", nil)

	if p.Remaining() != 0 {
		t.Fatalf("remaining steps: %d", p.Remaining())
	}
	calls := p.Calls()
	lastUser := func(c ai.Context) string {
		m := c.Messages[len(c.Messages)-1].(*ai.UserMessage)
		return m.Content[0].(ai.TextContent).Text
	}
	if got := lastUser(calls[1]); got != "顺便看看 README" {
		t.Errorf("second request ends with %q, want the steering message", got)
	}
	if got := lastUser(calls[2]); got != "最后跑一下测试" {
		t.Errorf("third request ends with %q, want the follow-up message", got)
	}
}

func TestClearOnlyFollowUpDuringTurnPreparation(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("done"))))
	a := newAgent(p)
	msg := userMsg("withdraw")
	a.FollowUp(msg)
	var rec protocol.Recorder
	prepared := false
	err := a.Run(context.Background(), protocol.RunRequest{Prompt: userMsg("question")}, protocol.RunIO{
		Emit: rec.Emit,
		PrepareNextTurn: func(context.Context, ai.Model, ai.ThinkingLevel) []ai.Message {
			prepared = true
			if removed := a.ClearAllQueues(); len(removed) != 1 || removed[0].Message != msg || !removed[0].FollowUp {
				t.Fatalf("removed = %+v", removed)
			}
			return nil
		},
	})
	if err != nil || !prepared || len(p.Calls()) != 1 || len(a.State().Messages) != 2 {
		t.Fatalf("unexpected turn after clear: %v, %v", err, rec.Types())
	}
	if err := protocol.Check(rec.Events()); err != nil {
		t.Fatal(err)
	}
}

func TestQueueModesPreserveOrder(t *testing.T) {
	a := New(Options{SteeringMode: QueueAll})
	first, second, third, fourth := userMsg("1"), userMsg("2"), userMsg("3"), userMsg("4")
	a.FollowUp(first)
	a.Steer(second)
	a.FollowUp(third)
	a.Steer(fourth)
	if !slices.Equal(a.drain(false), []ai.Message{second, fourth}) || !slices.Equal(a.drain(true), []ai.Message{first}) {
		t.Fatal("wrong batch or order")
	}
	if removed := a.ClearAllQueues(); len(removed) != 1 || removed[0].Message != third || a.HasQueuedMessages() {
		t.Fatalf("removed = %+v", removed)
	}
}

func TestAlreadyRunning(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	block := funcTool("block", func(context.Context, json.RawMessage, ToolUpdateFunc) (ToolResult, error) {
		close(entered)
		<-release
		return text("ok"), nil
	})
	p := faux.New(faux.Reply(faux.Message(faux.ToolCall("block", nil))), faux.Reply(faux.Message(faux.Text("ok"))))
	a := newAgent(p, block)
	done := make(chan error)
	go func() {
		done <- a.Run(context.Background(), protocol.RunRequest{Prompt: userMsg("1")}, protocol.RunIO{})
	}()
	<-entered
	var rec protocol.Recorder
	if err := a.Run(context.Background(), protocol.RunRequest{Prompt: userMsg("2")}, protocol.RunIO{Emit: rec.Emit}); !errors.Is(err, ErrAlreadyRunning) {
		t.Errorf("second Run = %v, want ErrAlreadyRunning", err)
	}
	if len(rec.Events()) != 0 {
		t.Error("a Run that could not start emitted events")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestContinue(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("接着说"))))
	a := New(Options{Model: testModel, Provider: p, Messages: []ai.Message{userMsg("hi")}})
	var rec protocol.Recorder
	if err := a.Continue(context.Background(), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	if err := protocol.Check(rec.Events()); err != nil {
		t.Fatal(err)
	}
	var rec2 protocol.Recorder
	if err := a.Continue(context.Background(), protocol.RunIO{Emit: rec2.Emit}); err == nil || len(rec2.Events()) != 0 {
		t.Errorf("Continue after assistant = %v with %d events", err, len(rec2.Events()))
	}
}

func TestContinueWhileBusyPreservesQueue(t *testing.T) {
	a := New(Options{})
	a.running = true
	a.state.Messages = []ai.Message{&ai.AssistantMessage{}}
	a.Steer(&ai.UserMessage{})
	a.FollowUp(&ai.UserMessage{})
	if err := a.Continue(t.Context(), protocol.RunIO{}); !errors.Is(err, ErrAlreadyRunning) || len(a.QueuedMessages()) != 2 {
		t.Fatal(err, a.QueuedMessages())
	}
}

func TestOnlyExplicitApprovalsPass(t *testing.T) {
	a := &Agent{}
	for _, d := range []protocol.Decision{"", protocol.DecisionAborted, protocol.DecisionDeny, protocol.DecisionOnce, protocol.DecisionAlways} {
		check := a.beforeToolCall(func(context.Context, protocol.ApprovalRequest) (protocol.Decision, error) { return d, nil })
		r, err := check(t.Context(), BeforeToolCallContext{})
		if err != nil || r.Block == (d == protocol.DecisionOnce || d == protocol.DecisionAlways) {
			t.Errorf("%q: %+v %v", d, r, err)
		}
	}
}

func TestDuplicatePendingCalls(t *testing.T) {
	a := &Agent{}
	a.state.PendingToolCalls = []string{"a", "a"}
	a.processEvent(ToolExecutionEnd{ToolCallID: "a"}, nil, &runRecord{})
	if len(a.State().PendingToolCalls) != 1 {
		t.Fatal(a.State().PendingToolCalls)
	}
}

func TestParallelSegmentAndSteeringShortCircuit(t *testing.T) {
	// Two parallel read tools before a sequential tool must still run concurrently,
	// and a steering message queued during the sequential tool must skip remaining calls.
	readBStarted := make(chan struct{})
	readA := funcTool("read_a", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		select {
		case <-readBStarted:
		case <-time.After(time.Second):
			return ToolResult{}, errors.New("read_a and read_b did not run in parallel")
		}
		return text("A"), nil
	})
	readB := funcTool("read_b", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		close(readBStarted)
		return text("B"), nil
	})
	var a *Agent
	seq2Ran := false
	seq1 := funcTool("seq1", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		a.Steer(userMsg("change direction"))
		return text("S1"), nil
	})
	seq1.ExecutionMode = ToolExecutionSequential
	seq2 := funcTool("seq2", func(ctx context.Context, _ json.RawMessage, _ ToolUpdateFunc) (ToolResult, error) {
		seq2Ran = true
		return text("S2"), nil
	})
	seq2.ExecutionMode = ToolExecutionSequential

	p := faux.New(
		faux.Reply(faux.Message(
			faux.ToolCall("read_a", nil),
			faux.ToolCall("read_b", nil),
			faux.ToolCall("seq1", nil),
			faux.ToolCall("seq2", nil),
		)),
		faux.Reply(faux.Message(faux.Text("redirected"))),
	)
	a = newAgent(p, readA, readB, seq1, seq2)
	rec := runChecked(t, context.Background(), a, "go", nil)
	if seq2Ran {
		t.Fatal("seq2 should have been skipped after steering")
	}
	rs := toolResults(t, rec)
	if len(rs) != 4 || rs[0].IsError || rs[1].IsError || rs[2].IsError || !rs[3].IsError || resultText(rs[3]) != msgSkippedSteering {
		t.Fatalf("unexpected tool results: %+v", rs)
	}
	assertNoOrphanToolCalls(t, a.State().Messages)
}
