package coding

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

func TestCompactionBetweenToolTurns(t *testing.T) {
	for _, tc := range []struct {
		name       string
		resultSize int
		terminate  bool
		fail       bool
		cancel     bool
		queue      bool
		clear      bool
	}{
		{name: "reuses prefix and preserves queued messages", resultSize: 10000, queue: true},
		{name: "clear steering during compaction", resultSize: 10000, clear: true},
		{name: "under threshold", resultSize: 10},
		{name: "tool ends the run", resultSize: 10000, terminate: true},
		{name: "summary fails and old context continues", resultSize: 10000, fail: true},
		{name: "user aborts during compaction", resultSize: 10000, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := faux.New(faux.Reply(faux.Message(faux.ToolCallWithID("call-1", "report", nil))))
			sm := session.InMemory("/proj")
			if _, err := sm.AppendMessage(&ai.UserMessage{Content: []ai.Content{faux.Text("an earlier completed question")}}); err != nil {
				t.Fatal(err)
			}
			if _, err := sm.AppendMessage(faux.Message(faux.Text("an earlier answer"))); err != nil {
				t.Fatal(err)
			}
			s := newTestSession(t, p, sm, ai.RetryPolicy{})
			model := s.Agent().State().Model
			model.API, model.ContextWindow = ai.APIAnthropicMessages, 20_000
			s.Agent().SetModel(model)
			s.Agent().SetSystemPrompt("synthetic system prompt")
			s.Agent().SetTools([]*agent.Tool{{
				Tool: ai.Tool{Name: "report", Parameters: json.RawMessage(`{"type":"object"}`)},
				Execute: func(context.Context, string, json.RawMessage, agent.ToolUpdateFunc) (agent.ToolResult, error) {
					return agent.ToolResult{
						Content: []ai.Content{faux.Text(strings.Repeat("x", tc.resultSize))}, Terminate: tc.terminate,
					}, nil
				},
			}})
			s.SetCompactionSettings(compaction.Settings{Enabled: true, ReserveTokens: 18_000, KeepRecentTokens: 5})
			shouldCompact := tc.resultSize > 10 && !tc.terminate
			if shouldCompact && !tc.cancel {
				p.Push(func(conv ai.Context) *ai.AssistantMessage {
					first := p.Calls()[0]
					if conv.SystemPrompt != first.SystemPrompt || !reflect.DeepEqual(conv.Tools, first.Tools) ||
						len(conv.Messages) != len(first.Messages)+1 || !reflect.DeepEqual(conv.Messages[:len(first.Messages)], first.Messages) {
						t.Fatal("summary did not preserve the original request")
					}
					if tc.fail {
						return faux.Error("summary failed")
					}
					return faux.Message(faux.Text("checkpoint"))
				})
			}
			if !tc.terminate && !tc.cancel {
				p.Push(faux.Reply(faux.Message(faux.Text("continued"))))
			}
			if tc.queue {
				p.Push(faux.Reply(faux.Message(faux.Text("followed up"))))
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var rec protocol.Recorder
			err := s.Run(ctx, prompt("initial question"), protocol.RunIO{Emit: func(event any) {
				rec.Emit(event)
				switch event.(type) {
				case agent.TurnEnd:
					if (tc.queue || tc.clear) && count(rec.Types(), protocol.TurnEnd) == 1 {
						if err := s.Steer("steer before compaction", nil); err != nil {
							t.Fatal(err)
						}
					}
				case protocol.CompactionStartEvent:
					if tc.cancel {
						cancel()
					}
					if tc.clear {
						steering, follow := s.ClearQueue()
						if len(steering) != 1 || steering[0] != "steer before compaction" || len(follow) != 0 {
							t.Fatalf("cleared %v / %v", steering, follow)
						}
					}
					if tc.queue {
						if err := s.FollowUp("follow up during compaction", nil); err != nil {
							t.Fatal(err)
						}
					}
				case protocol.CompactionEndEvent:
					// Isolate this checkpoint from the existing post-run check.
					s.SetAutoCompactionEnabled(false)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			checkRun(t, &rec, tc.cancel)
			got := types(&rec)
			if !shouldCompact {
				if strings.Contains(got, protocol.CompactionStart) {
					t.Fatalf("unexpected compaction: %s", got)
				}
				return
			}
			if tc.cancel {
				if !strings.HasSuffix(got, "turn_end,compaction_start,compaction_end,agent_end") || sm.LatestCompaction() != nil ||
					count(rec.Types(), protocol.TurnStart) != 1 {
					t.Fatalf("cancelled compaction did not end the run: %s", got)
				}
				return
			}
			events := strings.ReplaceAll(got, ",queue_update", "")
			if !strings.Contains(events, "tool_execution_end,message_start,message_end,turn_end,compaction_start,compaction_end,turn_start") {
				t.Fatalf("unexpected compaction position: %s", got)
			}
			calls := p.Calls()
			next := calls[2].Messages
			_, summarized := session.SummaryOf(next[0])
			if summarized == tc.fail || (sm.LatestCompaction() != nil) == tc.fail {
				t.Fatal("compaction did not install the expected history")
			}
			resultIndex := len(next) - 1
			if tc.queue {
				resultIndex--
			}
			if result, ok := next[resultIndex].(*ai.ToolResultMessage); !ok || result.ToolCallID != "call-1" {
				t.Fatal("continuation lost the completed tool result")
			}
			if u, ok := next[resultIndex-2].(*ai.UserMessage); !ok || u.Content[0] != faux.Text("initial question") {
				t.Fatal("continuation lost the original user request")
			}
			if tc.queue {
				steer := next[len(next)-1].(*ai.UserMessage)
				follow := calls[3].Messages[len(calls[3].Messages)-1].(*ai.UserMessage)
				if steer.Content[0] != faux.Text("steer before compaction") || follow.Content[0] != faux.Text("follow up during compaction") {
					t.Fatal("queued messages did not continue in order")
				}
			}
			if !reflect.DeepEqual(s.Agent().State().Messages, sm.BuildSessionContext().Messages) {
				t.Fatal("the loop and stored session disagree after continuing")
			}
		})
	}
}
