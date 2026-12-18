package compaction

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/session"
)

func user(text string) *ai.UserMessage {
	return &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}, Timestamp: 1}
}

func reply(text string, calls ...ai.ToolCall) *ai.AssistantMessage {
	content := []ai.Content{ai.TextContent{Text: text}}
	for _, c := range calls {
		content = append(content, c)
	}
	return &ai.AssistantMessage{Content: content, StopReason: ai.StopReasonStop, Timestamp: 2}
}

func result(id, text string) *ai.ToolResultMessage {
	return &ai.ToolResultMessage{ToolCallID: id, ToolName: "read", Content: []ai.Content{ai.TextContent{Text: text}}, Timestamp: 3}
}

func call(id, name, args string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
}

func buildSession(t *testing.T) *session.Manager {
	t.Helper()
	m := session.InMemory("/w")
	big := strings.Repeat("x", 400)
	for i, msg := range []ai.Message{
		user("first " + big), reply("ok", call("c1", "read", `{"path":"a.go"}`)), result("c1", big),
		user("second " + big), reply("done", call("c2", "edit", `{"path":"b.go","edits":[]}`)),
		&ai.ToolResultMessage{ToolCallID: "c2", ToolName: "edit", Content: []ai.Content{ai.TextContent{Text: "ok"}}},
		user("third " + big), reply("answer " + big),
	} {
		if _, err := m.AppendMessage(msg); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	return m
}

func TestFindCutPointKeepsRecentTurns(t *testing.T) {
	m := buildSession(t)
	entries := m.ContextEntries()
	cut := FindCutPoint(entries, 0, len(entries), 200)
	if got := entries[cut.FirstKeptEntryIndex].Message.(*ai.UserMessage); !strings.HasPrefix(textOf(got.Content, ""), "third") || cut.IsSplitTurn {
		t.Fatalf("cut = %+v at %q", cut, textOf(got.Content, ""))
	}
	cut = FindCutPoint(entries, 0, len(entries), 50)
	if entries[cut.FirstKeptEntryIndex].Message.Role() != ai.RoleAssistant || !cut.IsSplitTurn || cut.TurnStartIndex != 6 {
		t.Fatalf("split cut = %+v", cut)
	}
}

func TestPrepareAndCompactThenContextStartsWithSummary(t *testing.T) {
	m := buildSession(t)
	p := PrepareCompaction(m.GetBranch(""), Settings{Enabled: true, KeepRecentTokens: 200})
	if p == nil || len(p.MessagesToSummarize) != 6 || p.IsSplitTurn {
		t.Fatalf("preparation = %+v", p)
	}
	if !p.FileOps.Read["a.go"] || !p.FileOps.Edited["b.go"] {
		t.Errorf("file ops = %+v", p.FileOps)
	}

	prov := faux.New(faux.Reply(faux.Message(faux.Text("## Goal\nsummary one"))))
	s := Summarizer{Model: ai.Model{ID: "m", API: faux.API}, Provider: prov}
	res, err := s.Compact(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Summary, "## Goal\nsummary one\n\n<read-files>\na.go\n</read-files>\n\n<modified-files>\nb.go\n</modified-files>") {
		t.Fatalf("summary = %q", res.Summary)
	}
	req := prov.Calls()[0]
	prompt := textOf(req.Messages[0].(*ai.UserMessage).Content, "")
	if req.SystemPrompt != SummarizationSystemPrompt || !strings.HasPrefix(prompt, "<conversation>\nOriginal message ID: ") ||
		!strings.Contains(prompt, "[User]: first") ||
		!strings.Contains(prompt, `[Assistant tool calls]: read(path="a.go")`) || !strings.HasSuffix(prompt, "Preserve exact file paths, function names, and error messages.") {
		t.Fatalf("summarization request:\n%s", prompt)
	}

	if _, err := m.AppendCompaction(res.Summary, res.FirstKeptEntryID, res.TokensBefore, res.Details, &res.Usage); err != nil {
		t.Fatal(err)
	}
	ctx := m.BuildSessionContext()
	if len(ctx.Messages) != 4 {
		t.Fatalf("after compaction the context has %d messages, want summary + earlier user input + 2 kept", len(ctx.Messages))
	}
	if sum, ok := session.SummaryOf(ctx.Messages[0]); !ok || !strings.HasPrefix(sum, "## Goal") {
		t.Fatalf("first message is not the summary: %+v", ctx.Messages[0])
	}

	m.AppendMessage(user("fourth " + strings.Repeat("y", 400)))
	m.AppendMessage(reply("fine " + strings.Repeat("y", 400)))
	p2 := PrepareCompaction(m.GetBranch(""), Settings{Enabled: true, KeepRecentTokens: 150})
	if p2 == nil || p2.PreviousSummary != res.Summary || !p2.FileOps.Read["a.go"] {
		t.Fatalf("second preparation = %+v", p2)
	}
	prov.Push(faux.Reply(faux.Message(faux.Text("summary two"))))
	if _, err := s.Compact(context.Background(), p2, "focus on tests"); err != nil {
		t.Fatal(err)
	}
	prompt2 := textOf(prov.Calls()[1].Messages[0].(*ai.UserMessage).Content, "")
	if !strings.Contains(prompt2, "<previous-summary>\n## Goal\nsummary one") || !strings.Contains(prompt2, "Additional focus: focus on tests") ||
		strings.Contains(prompt2, "[User]: first") {
		t.Fatalf("update prompt:\n%s", prompt2)
	}
}

func TestNothingToCompact(t *testing.T) {
	m := session.InMemory("/w")
	m.AppendMessage(user("hi"))
	m.AppendMessage(reply("hello"))
	if p := PrepareCompaction(m.GetBranch(""), DefaultSettings); p != nil {
		t.Fatalf("a short session must not be compacted: %+v", p)
	}
}

func TestSummaryFailures(t *testing.T) {
	s := Summarizer{Model: ai.Model{ID: "m", API: faux.API}, Provider: faux.New(faux.Reply(faux.Truncated(faux.Text("half"))))}
	if _, _, err := s.GenerateSummary(context.Background(), []ai.Message{user("x")}, "", ""); err == nil || !strings.Contains(err.Error(), "token cap") {
		t.Fatalf("length stop must fail, got %v", err)
	}
}

func TestEstimateUsesUsageAfterCompactionOnly(t *testing.T) {
	m := session.InMemory("/w")
	m.AppendMessage(user("hi"))
	a := reply("hello")
	a.Usage = ai.Usage{Input: 90000, Output: 10, TotalTokens: 90010}
	id, _ := m.AppendMessage(a)
	if got := EstimateSessionContextTokens(m.GetBranch("")).Tokens; got != 90010 {
		t.Fatalf("before compaction: %d", got)
	}
	m.AppendCompaction("short", id, 90010, nil, nil)
	if got := EstimateSessionContextTokens(m.GetBranch("")).Tokens; got > 100 {
		t.Fatalf("after compaction the stale usage was trusted: %d", got)
	}
}

func TestMissingProviderReturnsFailure(t *testing.T) {
	result := Summarizer{}.complete(t.Context(), "summarize")
	if result.StopReason != ai.StopReasonError || result.ErrorMessage == "" {
		t.Fatal(result)
	}
}

func TestPrefixToolCallFallsBackToSummary(t *testing.T) {
	model := ai.Model{API: ai.APIOpenAIResponses, ID: "m"}
	msgs := []ai.Message{user("history")}
	p := &Preparation{FirstKeptEntryID: "keep", prefix: msgs, MessagesToSummarize: msgs, FileOps: NewFileOps()}
	prov := faux.New(faux.Reply(faux.Message(faux.ToolCallWithID("x", "read", map[string]any{}))), faux.Reply(faux.Message(faux.Text("recovered"))))
	s := Summarizer{Model: model, Provider: prov, LastRequest: SnapshotRequest(model, ai.Context{Messages: msgs, Tools: []ai.Tool{{Name: "read"}}}, ai.StreamOptions{})}
	res, err := s.Compact(t.Context(), p, "")
	if err != nil || res.Summary != "recovered" || len(prov.Calls()) != 2 || len(prov.Calls()[1].Tools) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}
