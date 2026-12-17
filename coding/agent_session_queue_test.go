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

func lastUserText(t *testing.T, conv ai.Context) string {
	t.Helper()
	u, ok := conv.Messages[len(conv.Messages)-1].(*ai.UserMessage)
	if !ok {
		t.Fatalf("last message is %T, want user", conv.Messages[len(conv.Messages)-1])
	}
	return u.Content[0].(ai.TextContent).Text
}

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

func TestAgentSessionQueueWhenIdle(t *testing.T) {
	s := newTestSession(t, faux.New(), nil, ai.RetryPolicy{})
	if err := s.Steer("x", nil); !errors.Is(err, protocol.ErrNotRunning) {
		t.Fatalf("Steer = %v", err)
	}
	if err := s.FollowUp("x", nil); !errors.Is(err, protocol.ErrNotRunning) {
		t.Fatalf("FollowUp = %v", err)
	}
}

func TestDiscardReturnsOriginalImage(t *testing.T) {
	s := newTestSession(t, faux.New(), nil, ai.RetryPolicy{})
	var returned []protocol.ReturnedPrompt
	s.openQueue(protocol.RunIO{Emit: func(ev any) {
		if q, ok := ev.(protocol.QueueUpdateEvent); ok {
			returned = append(returned, q.Returned...)
		}
	}})
	if err := s.FollowUp("screenshot", []ai.ImageContent{{Data: "YWJj", MimeType: "image/png"}}); err != nil {
		t.Fatal(err)
	}
	s.closeQueue(t.Context(), true)
	if len(returned) != 1 || returned[0].Text != "screenshot" || len(returned[0].Images) != 1 || returned[0].Images[0].Data != "YWJj" {
		t.Fatalf("lost draft: %+v", returned)
	}
}
