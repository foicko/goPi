package coding

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
	"gopi/tools/env"
	"gopi/tools/shell"
)

func scripted(replies ...*ai.AssistantMessage) *faux.Provider {
	p := faux.New()
	i := 0
	for range 10 {
		p.Push(func(conv ai.Context) *ai.AssistantMessage {
			if conv.SystemPrompt == compaction.SummarizationSystemPrompt {
				return faux.Message(faux.Text("## Goal\nsummary"))
			}
			i++
			return replies[i-1]
		})
	}
	return p
}

func compactingSession(t *testing.T, p *faux.Provider) (*AgentSession, *session.Manager) {
	t.Helper()
	sm := session.InMemory("/proj")
	s := newTestSession(t, p, sm, ai.RetryPolicy{})
	m := s.Agent().State().Model
	m.ContextWindow = 600
	s.Agent().SetModel(m)
	s.SetCompactionSettings(compaction.Settings{Enabled: true, ReserveTokens: 200, KeepRecentTokens: 5})
	return s, sm
}

func types(rec *protocol.Recorder) string { return strings.Join(rec.Types(), ",") }

func TestAgentSessionCompactsOverThreshold(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")))
	s, sm := compactingSession(t, p)
	if err := s.Run(context.Background(), prompt(strings.Repeat("a", 2000)), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("second question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	if !strings.HasSuffix(types(&rec), "agent_end,compaction_start,compaction_end") {
		t.Fatalf("events = %s", types(&rec))
	}
	msgs := s.Agent().State().Messages
	if len(msgs) != 3 {
		t.Fatalf("history after compaction has %d messages, want summary + 2 kept", len(msgs))
	}
	if sum, ok := session.SummaryOf(msgs[0]); !ok || !strings.HasPrefix(sum, "## Goal\nsummary") {
		t.Fatalf("first message = %+v", msgs[0])
	}
	if sm.LatestCompaction() == nil {
		t.Fatal("no compaction entry in the session")
	}
}

func TestAgentSessionOverflowCompactsAndRetries(t *testing.T) {
	for _, msg := range []string{
		"HTTP 400 invalid_request_error: prompt is too long: 213462 tokens > 200000 maximum",
		"HTTP 400 invalid_request_error: Input exceeds the model context window. Compact the history and try again.",
		"OpenAI Responses HTTP 413: request too large (1000000 bytes)",
	} {
		t.Run(msg, func(t *testing.T) { testOverflowRecovery(t, msg) })
	}
}

func testOverflowRecovery(t *testing.T, msg string) {
	overflow := faux.Error(msg)
	p := scripted(faux.Message(faux.Text("one")), overflow, faux.Message(faux.Text("after compaction")))
	s, _ := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{Enabled: true, ReserveTokens: 0, KeepRecentTokens: 5})
	m := s.Agent().State().Model
	m.ContextWindow = 100_000
	s.Agent().SetModel(m)
	if err := s.Run(context.Background(), prompt(strings.Repeat("a", 2000)), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("second question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	if !strings.Contains(types(&rec), "agent_end,compaction_start,compaction_end,agent_start") {
		t.Fatalf("events = %s", types(&rec))
	}
	if ev := rec.Events(); !strings.Contains(string(ev[len(ev)-1]), "after compaction") {
		last := s.Agent().State().Messages
		t.Fatalf("the retried run did not answer: %s\nevents: %s\nlast message: %+v", ev[len(ev)-1], types(&rec), last[len(last)-1])
	}
	calls := p.Calls()
	last := calls[len(calls)-1]
	if _, ok := session.SummaryOf(last.Messages[0]); !ok {
		t.Fatalf("retry request does not start with the summary")
	}
	if u, ok := last.Messages[len(last.Messages)-1].(*ai.UserMessage); !ok || u.Content[0].(ai.TextContent).Text != "second question" {
		t.Fatalf("retry request does not end with the user's question: %+v", last.Messages)
	}
	for _, m := range last.Messages {
		if a, ok := m.(*ai.AssistantMessage); ok && a.StopReason == ai.StopReasonError {
			t.Fatalf("the failed reply was sent again")
		}
	}
}

func TestAgentSessionManualCompact(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")))
	s, _ := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{Enabled: false, KeepRecentTokens: 5})
	var rec protocol.Recorder
	if err := s.Compact(context.Background(), "", protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	if ev := rec.Events(); !strings.Contains(string(ev[1]), "Nothing to compact") {
		t.Fatalf("events = %s", ev)
	}
	s.Run(context.Background(), prompt("first question"), protocol.RunIO{})
	s.Run(context.Background(), prompt("second question"), protocol.RunIO{})
	var rec2 protocol.Recorder
	if err := s.Compact(context.Background(), "keep the file names", protocol.RunIO{Emit: rec2.Emit}); err != nil {
		t.Fatal(err)
	}
	if ev := rec2.Events(); len(ev) != 2 || !strings.Contains(string(ev[1]), `"summary":"## Goal`) {
		t.Fatalf("events = %s", ev)
	}
	calls := p.Calls()
	req := calls[len(calls)-1]
	if text := req.Messages[0].(*ai.UserMessage).Content[0].(ai.TextContent).Text; !strings.Contains(text, "Additional focus: keep the file names") {
		t.Fatalf("summarization prompt = %s", text)
	}
}

func TestCompactionPreservesEvidenceAcrossThreeCheckpoints(t *testing.T) {
	ctx := context.Background()
	sm, err := session.Create("/proj", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := env.NewMemory("/proj", map[string]string{
		"ok.txt": "original", "failed.txt": "original", "denied.txt": "original",
	})
	files.ExecFunc = func(context.Context, shell.Request) (shell.Result, error) {
		return shell.Result{
			Output:   "日志开头\n" + strings.Repeat("甲", 1500) + "省略中段" + strings.Repeat("乙", 1500) + "\n关键诊断 E-73",
			ExitCode: 17,
		}, nil
	}
	edit := func(id, path, oldText string) ai.ToolCall {
		return faux.ToolCallWithID(id, "edit", map[string]any{
			"path": path, "edits": []map[string]string{{"oldText": oldText, "newText": "changed"}},
		})
	}
	longReply := faux.Message(faux.Text(strings.Repeat("assistant work ", 80)))
	ordinary := []faux.Step{
		faux.Reply(faux.Message(
			edit("edit-ok", "ok.txt", "original"),
			edit("edit-failed", "failed.txt", "missing"),
			edit("edit-denied", "denied.txt", "original"),
			faux.ToolCallWithID("report", "bash", map[string]any{"command": "report"}),
		)),
		faux.Reply(longReply),
	}
	p := faux.New()
	opts := Options{
		Model: ai.Model{ID: "m", API: faux.API, Provider: "faux"}, Provider: p, Cwd: "/proj",
		Env: files, Shell: &shell.Shell{Kind: shell.Bash, Path: "bash"},
	}
	original := "请先检查配置。\n  保留原缩进。"
	steer := "纠正：只排查，不部署。\n  保留这行。"
	standalone := []string{"再纠正：端口是 5123。", "补充：先验证失败场景。"}
	var wantUsers []string
	var lastCheckpoint string
	type source struct{ id, text string }
	sources := make([]source, 3)
	citation := func(i int) string { return "[msg:" + sources[i].id + "]" }
	for range 20 {
		p.Push(func(conv ai.Context) *ai.AssistantMessage {
			if conv.SystemPrompt == compaction.SummarizationSystemPrompt {
				input := conv.Messages[0].(*ai.UserMessage).Content[0].(ai.TextContent).Text
				switch {
				case strings.HasPrefix(input, "# Conversation"):
					if strings.Contains(input, "Original message ID: "+sources[1].id) {
						return faux.Message(faux.Text("## Key Decisions\n- 只排查 " + citation(1)))
					}
					return faux.Message(faux.Text("## Progress\n- 接续当前验证。"))
				case lastCheckpoint == "":
					for _, i := range []int{0, 2} {
						if !strings.Contains(input, "Original message ID: "+sources[i].id) {
							t.Fatalf("missing original ID %s in first summary request", sources[i].id)
						}
					}
					return faux.Message(faux.Text("## Next Steps\n- 检查配置 " + citation(0) +
						"\n## Blocked\n- 命令退出码 17 " + citation(2) + "\n- 无依据 [msg:unknown-id]"))
				default:
					for i := range sources {
						if !strings.Contains(input, citation(i)) {
							t.Fatalf("previous checkpoint lost citation %s", citation(i))
						}
					}
					return faux.Message(faux.Text("## Next Steps\n- 检查配置 " + citation(0) +
						"\n## Key Decisions\n- 只排查 " + citation(1) +
						"\n## Blocked\n- 命令退出码 17 " + citation(2)))
				}
			}
			if len(ordinary) == 0 {
				t.Fatal("unexpected model request")
			}
			next := ordinary[0]
			ordinary = ordinary[1:]
			return next(conv)
		})
	}
	runLookup := func(s *AgentSession, text string) error {
		var calls []ai.Content
		start := len(p.Calls())
		for i, source := range sources {
			calls = append(calls, faux.ToolCallWithID(fmt.Sprintf("lookup-%d-%d", start, i), sessionMessageTool, map[string]string{"id": source.id}))
		}
		ordinary = append(ordinary,
			func(conv ai.Context) *ai.AssistantMessage {
				checkpoint, ok := session.SummaryOf(conv.Messages[0])
				if !ok || !strings.Contains(checkpoint, citation(2)) {
					t.Fatal("lookup request did not receive the cited checkpoint")
				}
				return faux.Message(calls...)
			},
			func(conv ai.Context) *ai.AssistantMessage {
				for i, m := range conv.Messages[len(conv.Messages)-len(sources):] {
					result, ok := m.(*ai.ToolResultMessage)
					if !ok || result.IsError {
						t.Fatalf("lookup failed for %s: %+v", sources[i].id, m)
					}
					header, original, ok := strings.Cut(result.Content[0].(ai.TextContent).Text, "\n\n")
					if !ok || !strings.Contains(header, sources[i].id) || original != sources[i].text {
						t.Fatalf("lookup did not return exact text for %s", sources[i].id)
					}
				}
				return longReply
			})
		return s.Run(ctx, prompt(text), protocol.RunIO{})
	}
	for round := range 3 {
		s, err := NewSession(opts, sm, ai.RetryPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		s.SetCompactionSettings(compaction.Settings{KeepRecentTokens: 64})
		if round == 0 {
			steered := false
			err = s.Run(ctx, prompt(original), protocol.RunIO{
				Approve: func(_ context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
					if req.ToolCallID == "edit-denied" {
						return protocol.DecisionDeny, nil
					}
					return protocol.DecisionOnce, nil
				},
				Emit: func(ev any) {
					if end, ok := ev.(agent.TurnEnd); ok && len(end.ToolResults) > 0 && !steered {
						steered = true
						if err := s.Steer(steer, nil); err != nil {
							t.Fatal(err)
						}
					}
				},
			})
			wantUsers = append(wantUsers, original, steer)
		} else {
			correction := standalone[round-1]
			err = runLookup(s, correction)
			wantUsers = append(wantUsers, correction)
		}
		if err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			for _, e := range sm.GetBranch("") {
				switch m := e.Message.(type) {
				case *ai.UserMessage:
					switch text := m.Content[0].(ai.TextContent).Text; text {
					case original:
						sources[0] = source{e.ID, text}
					case steer:
						sources[1] = source{e.ID, text}
					}
				case *ai.ToolResultMessage:
					if m.ToolCallID == "report" {
						sources[2] = source{e.ID, m.Content[0].(ai.TextContent).Text}
					}
				}
			}
			if !strings.Contains(sources[2].text, "省略中段") {
				t.Fatal("original output lost its middle")
			}
		}
		var completed protocol.CompactionEndEvent
		firstSummaryCall := len(p.Calls())
		if err := s.Compact(ctx, "", protocol.RunIO{Emit: func(ev any) {
			if end, ok := ev.(protocol.CompactionEndEvent); ok {
				completed = end
			}
		}}); err != nil {
			t.Fatal(err)
		}
		if completed.Result == nil || completed.ErrorMessage != "" {
			t.Fatalf("checkpoint %d failed: %+v", round+1, completed)
		}
		if round == 0 {
			summaryInput := p.Calls()[firstSummaryCall].Messages[0].(*ai.UserMessage).Content[0].(ai.TextContent).Text
			for _, marker := range []string{"日志开头", "关键诊断 E-73", "Command exited with code 17", `id="report", name="bash", isError=true`} {
				if !strings.Contains(summaryInput, marker) {
					t.Fatalf("summary input lost %q", marker)
				}
			}
			if strings.Contains(summaryInput, "省略中段") {
				t.Fatal("summary input kept the middle of the tool output")
			}
		}

		sm, err = session.Open(sm.File())
		if err != nil {
			t.Fatal(err)
		}
		checkpoint := sm.LatestCompaction()
		if checkpoint == nil || checkpoint.ID == lastCheckpoint {
			t.Fatalf("round %d did not append a new checkpoint", round+1)
		}
		lastCheckpoint = checkpoint.ID
		for i := range sources {
			if !strings.Contains(checkpoint.Summary, citation(i)) {
				t.Fatalf("checkpoint %d lost %s", round+1, citation(i))
			}
		}
		if strings.Contains(checkpoint.Summary, "[msg:unknown-id]") {
			t.Fatal("an unknown source ID was saved as a citation")
		}
		if got := checkpoint.Details.ModifiedFiles; !reflect.DeepEqual(got, []string{"ok.txt"}) {
			t.Fatalf("checkpoint %d modified files = %v", round+1, got)
		}
		if !strings.HasSuffix(checkpoint.Summary, "<modified-files>\nok.txt\n</modified-files>") {
			t.Fatalf("checkpoint %d summary file list = %q", round+1, checkpoint.Summary)
		}
		msgs := sm.BuildSessionContext().Messages
		var gotUsers []string
		for _, m := range msgs[1:] {
			if u, ok := m.(*ai.UserMessage); ok {
				gotUsers = append(gotUsers, u.Content[0].(ai.TextContent).Text)
			}
		}
		if !reflect.DeepEqual(gotUsers, wantUsers) || !reflect.DeepEqual(msgs, s.Agent().State().Messages) {
			t.Fatalf("checkpoint %d restored user messages = %q, want %q", round+1, gotUsers, wantUsers)
		}
		t.Logf("checkpoint %d: preserved %d user messages and %d original citations", round+1, len(gotUsers), len(sources))
	}
	s, err := NewSession(opts, sm, ai.RetryPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := runLookup(s, "核对最终摘要的三条引用。"); err != nil {
		t.Fatal(err)
	}
	t.Log("all three checkpoints resolved the task, correction, and full command error exactly")
}

func TestAgentSessionBranch(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")), faux.Message(faux.Text("two again")))
	s, sm := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{})
	s.Run(context.Background(), prompt("first"), protocol.RunIO{})
	s.Run(context.Background(), prompt("second"), protocol.RunIO{})
	second := sm.HistoryEntries()[2]

	res, err := s.Branch(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res != "second" || len(s.Session().Transcript()) != 2 {
		t.Fatalf("branch result = %+v", res)
	}
	if err := s.Run(context.Background(), prompt("second, rephrased"), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	calls := p.Calls()
	if n := len(calls[len(calls)-1].Messages); n != 3 {
		t.Fatalf("after branching the model saw %d messages, want 3", n)
	}
	n := 0
	for _, e := range sm.Entries() {
		if e.Type == session.TypeMessage {
			n++
		}
	}
	if n != 6 {
		t.Errorf("session has %d message entries, want 6", n)
	}
	if _, err := s.Branch("missing"); err != ErrMessageNotFound {
		t.Errorf("unknown entry ID: %v", err)
	}
}
