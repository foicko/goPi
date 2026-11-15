package coding

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
)

// queueUpdates 取出 rec 里所有 queue_update 的内容。
func queueUpdates(t *testing.T, rec *protocol.Recorder) []map[string][]string {
	t.Helper()
	var out []map[string][]string
	for _, e := range rec.Events() {
		if protocol.TypeOf(e) != protocol.QueueUpdate {
			continue
		}
		var m map[string]any
		json.Unmarshal(e, &m)
		q := map[string][]string{}
		for _, k := range []string{"steering", "followUp", "discarded"} {
			if arr, ok := m[k].([]any); ok {
				q[k] = []string{}
				for _, x := range arr {
					q[k] = append(q[k], x.(string))
				}
			}
		}
		out = append(out, q)
	}
	return out
}

// lastUserText 是一次请求的上下文里最后一条消息的文字（它必须是 user 消息）。
func lastUserText(t *testing.T, conv ai.Context) string {
	t.Helper()
	u, ok := conv.Messages[len(conv.Messages)-1].(*ai.UserMessage)
	if !ok {
		t.Fatalf("last message is %T, want user", conv.Messages[len(conv.Messages)-1])
	}
	return u.Content[0].(ai.TextContent).Text
}

// 运行中插话：模型回答第一个问题时用户插了一句，这一回合结束后它被送进对话，模型接着回答它。
func TestAgentSessionSteer(t *testing.T) {
	p := faux.New()
	var s *AgentSession
	p.Push(func(ai.Context) *ai.AssistantMessage {
		if err := s.Steer("actually, check the tests", nil); err != nil {
			t.Error(err)
		}
		return faux.Message(faux.Text("one"))
	}, func(conv ai.Context) *ai.AssistantMessage {
		if got := lastUserText(t, conv); got != "actually, check the tests" {
			t.Errorf("second request ends with %q", got)
		}
		return faux.Message(faux.Text("two"))
	})
	s = newTestSession(t, p, nil, ai.RetryPolicy{})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	q := queueUpdates(t, &rec)
	if len(q) != 2 || !slices.Equal(q[0]["steering"], []string{"actually, check the tests"}) || len(q[1]["steering"]) != 0 {
		t.Fatalf("queue updates = %v", q)
	}
	if n := count(rec.Types(), protocol.AgentStart); n != 1 {
		t.Fatalf("%d runs, want the steer delivered inside the same run", n)
	}
}

// 追加：模型本来要停下了，追加的消息让它再跑一轮。
func TestAgentSessionFollowUp(t *testing.T) {
	p := faux.New()
	var s *AgentSession
	p.Push(func(ai.Context) *ai.AssistantMessage {
		s.FollowUp("then summarize", nil)
		return faux.Message(faux.Text("one"))
	}, func(conv ai.Context) *ai.AssistantMessage {
		if got := lastUserText(t, conv); got != "then summarize" {
			t.Errorf("second request ends with %q", got)
		}
		return faux.Message(faux.Text("two"))
	})
	s = newTestSession(t, p, nil, ai.RetryPolicy{})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	q := queueUpdates(t, &rec)
	if len(q) != 2 || !slices.Equal(q[0]["followUp"], []string{"then summarize"}) {
		t.Fatalf("queue updates = %v", q)
	}
}

// 插话在循环最后一个检查点之后才到（这里在 agent_end 时插）：Run 返回前用 Continue 再跑一次把它送进去，
// 而不是留在队列里没人管。
func TestAgentSessionLateSteerStartsAnotherRun(t *testing.T) {
	p := faux.New()
	p.Push(func(ai.Context) *ai.AssistantMessage { return faux.Message(faux.Text("one")) },
		func(conv ai.Context) *ai.AssistantMessage {
			if got := lastUserText(t, conv); got != "late" {
				t.Errorf("second request ends with %q", got)
			}
			return faux.Message(faux.Text("two"))
		})
	s := newTestSession(t, p, nil, ai.RetryPolicy{})
	var once sync.Once
	s.Agent().Subscribe(func(ev agent.Event) {
		if _, ok := ev.(agent.AgentEnd); ok {
			once.Do(func() {
				if err := s.Steer("late", nil); err != nil {
					t.Error(err)
				}
			})
		}
	})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	if n := count(rec.Types(), protocol.AgentStart); n != 2 {
		t.Fatalf("%d runs, want 2: %v", n, rec.Types())
	}
	if len(p.Calls()) != 2 {
		t.Fatalf("%d model calls, want 2", len(p.Calls()))
	}
}

// 中断时还排着的消息被丢掉，queue_update 的 discarded 带着它们（前端放回输入框）；下一次运行不会收到它。
func TestAgentSessionAbortDiscardsQueue(t *testing.T) {
	p := faux.New()
	var s *AgentSession
	ctx, cancel := context.WithCancel(context.Background())
	p.Push(func(ai.Context) *ai.AssistantMessage {
		s.FollowUp("later", nil)
		cancel()
		return faux.Message(faux.Text("one"))
	}, func(conv ai.Context) *ai.AssistantMessage {
		if got := lastUserText(t, conv); got != "next" {
			t.Errorf("next run's request ends with %q, the discarded follow-up leaked", got)
		}
		return faux.Message(faux.Text("two"))
	})
	s = newTestSession(t, p, nil, ai.RetryPolicy{})
	var rec protocol.Recorder
	if err := s.Run(ctx, prompt("question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, true)
	q := queueUpdates(t, &rec)
	if last := q[len(q)-1]; !slices.Equal(last["discarded"], []string{"later"}) || len(last["followUp"]) != 0 {
		t.Fatalf("queue updates = %v", q)
	}
	if err := s.Run(context.Background(), prompt("next"), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
}

// 不在运行时，插话和追加返回 ErrNotRunning（运行时把它当作普通的 prompt）。
func TestAgentSessionQueueWhenIdle(t *testing.T) {
	s := newTestSession(t, faux.New(), nil, ai.RetryPolicy{})
	if err := s.Steer("x", nil); !errors.Is(err, protocol.ErrNotRunning) {
		t.Fatalf("Steer = %v", err)
	}
	if err := s.FollowUp("x", nil); !errors.Is(err, protocol.ErrNotRunning) {
		t.Fatalf("FollowUp = %v", err)
	}
}
