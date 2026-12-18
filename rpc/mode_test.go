package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding"
	"gopi/protocol"
	"gopi/session"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// ---------------------------------------------------------------------------
// jsonl.go
// ---------------------------------------------------------------------------

func TestReadJSONLinesFraming(t *testing.T) {
	big := strings.Repeat("x", 200_000)
	input := "{\"a\":1}\r\n\n{\"b\":\" \"}\n{\"c\":\"" + big + "\"}"
	var got []string
	if err := readJSONLines(strings.NewReader(input), func(line []byte) { got = append(got, string(line)) }); err != nil {
		t.Fatal(err)
	}
	want := []string{`{"a":1}`, ``, "{\"b\":\" \"}", `{"c":"` + big + `"}`}
	if len(got) != len(want) {
		t.Fatalf("got %d lines, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %.40q, want %.40q", i, got[i], want[i])
		}
	}
}

func TestSerializeJSONLineEscapesLineSeparators(t *testing.T) {
	line, err := serializeJSONLine(map[string]string{"s": "a b\nc"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(line, []byte("\n")) != 1 || !bytes.HasSuffix(line, []byte("\n")) {
		t.Fatalf("line must contain exactly one trailing LF: %q", line)
	}
	if bytes.Contains(line, []byte(" ")) {
		t.Fatalf("U+2028 should be escaped: %q", line)
	}
}

type client struct {
	t     *testing.T
	in    *io.PipeWriter
	lines chan json.RawMessage
	done  chan error
	all   []json.RawMessage
}

func startRPC(t *testing.T, runner coding.Runtime, needs func(string) bool) *client {
	t.Helper()
	return startRPCHost(t, runner, needs, nil)
}

func startRPCHost(t *testing.T, runner coding.Runtime, needs func(string) bool, host Host) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, in: inW, lines: make(chan json.RawMessage, 4096), done: make(chan error, 1)}
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(nil, 16<<20)
		for sc.Scan() {
			c.lines <- append(json.RawMessage(nil), sc.Bytes()...)
		}
		close(c.lines)
	}()
	go func() {
		var policy func(protocol.ApprovalRequest) bool
		if needs != nil {
			policy = func(req protocol.ApprovalRequest) bool { return needs(req.ToolName) }
		}
		err := Run(context.Background(), Options{In: inR, Out: outW, Runner: runner, NeedsApproval: policy, Host: host})
		outW.Close()
		c.done <- err
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *client) send(cmd string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, cmd+"\n"); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next() map[string]any {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.t.Fatal("output closed")
		}
		c.all = append(c.all, line)
		var v map[string]any
		if err := json.Unmarshal(line, &v); err != nil {
			c.t.Fatalf("bad JSON line %s: %v", line, err)
		}
		return v
	case <-time.After(5 * time.Second):
		c.t.Fatal("timed out waiting for output")
		return nil
	}
}

func (c *client) until(pred func(map[string]any) bool) map[string]any {
	c.t.Helper()
	for {
		if v := c.next(); pred(v) {
			return v
		}
	}
}

func isType(t string) func(map[string]any) bool {
	return func(v map[string]any) bool { return v["type"] == t }
}

func isResponse(id string) func(map[string]any) bool {
	return func(v map[string]any) bool { return v["type"] == "response" && v["id"] == id }
}

func (c *client) checkEvents() {
	c.t.Helper()
	var buf bytes.Buffer
	n := 0
	for _, line := range c.all {
		if protocol.TypeOf(line) == "response" {
			continue
		}
		n++
		env, _ := json.Marshal(protocol.Envelope{ID: int64(n), At: int64(n), Event: line})
		buf.Write(env)
		buf.WriteByte('\n')
	}
	if err := protocol.CheckStream(&buf); err != nil {
		c.t.Fatalf("event stream breaks the contract: %v", err)
	}
}

func (c *client) close() {
	c.t.Helper()
	c.in.Close()
	for line := range c.lines {
		c.all = append(c.all, line)
	}
	select {
	case err := <-c.done:
		if err != nil {
			c.t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		c.t.Fatal("Run did not return after stdin closed")
	}
}

func TestSessionWithoutModelSelector(t *testing.T) {
	m := mode{runner: newSession(t, faux.New())}
	resp, _ := m.handle(context.Background(), Command{Type: "get_available_thinking_levels"})
	if levels := resp.Data.(map[string][]string)["levels"]; len(levels) != 1 || levels[0] != "off" {
		t.Fatalf("levels = %v", levels)
	}
	for _, command := range []string{"set_model", "set_thinking_level", "cycle_thinking_level"} {
		resp, _ := m.handle(context.Background(), Command{Type: command})
		if resp.Success || resp.Error != errNoSupport(command).Error() {
			t.Fatalf("%s: %+v", command, resp)
		}
	}
}

func newSession(t testing.TB, p *faux.Provider) *coding.AgentSession {
	t.Helper()
	return testSession(t, p, session.InMemory("/proj"))
}

func testSession(t testing.TB, p *faux.Provider, sm *session.Manager) *coding.AgentSession {
	t.Helper()
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	s, err := coding.NewSession(coding.Options{
		Model:         ai.Model{ID: "m", API: faux.API, Provider: "faux"},
		Provider:      p,
		Env:           env.NewMemory("/proj", nil),
		Shell:         &sh,
		ThinkingLevel: ai.ThinkingLow,
	}, sm, ai.RetryPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ---------------------------------------------------------------------------
// mode.go
// ---------------------------------------------------------------------------

func TestPromptStreamsEventsAndSettles(t *testing.T) {
	c := startRPC(t, newSession(t, faux.New(faux.Reply(faux.Message(faux.Text("hello there"))))), nil)
	if first := c.next(); first["type"] != "session_loaded" {
		t.Fatalf("first record = %v, want session_loaded", first["type"])
	}
	c.send(`{"id":"1","type":"prompt","message":"hi"}`)
	resp := c.until(isResponse("1"))
	if resp["success"] != true || resp["command"] != "prompt" || resp["data"].(map[string]any)["disposition"] != "started" {
		t.Fatalf("prompt response = %v", resp)
	}
	c.until(isType("agent_settled"))

	c.send(`{"id":"2","type":"get_last_assistant_text"}`)
	if text := c.until(isResponse("2"))["data"].(map[string]any)["text"]; text != "hello there" {
		t.Fatalf("last assistant text = %v", text)
	}
	c.send(`{"id":"3","type":"get_messages"}`)
	if msgs := c.until(isResponse("3"))["data"].(map[string]any)["messages"].([]any); len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	c.close()
	c.checkEvents()
}

func TestPromptWhileRunningNeedsStreamingBehavior(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text(strings.Repeat("slow ", 200)))), faux.Reply(faux.Message(faux.Text("second"))))
	p.Delay = 2 * time.Millisecond
	c := startRPC(t, newSession(t, p), nil)
	c.send(`{"id":"1","type":"prompt","message":"first"}`)
	c.until(isResponse("1"))
	c.send(`{"id":"2","type":"prompt","message":"again"}`)
	resp := c.until(isResponse("2"))
	if resp["success"] != false || !strings.Contains(resp["error"].(string), "streamingBehavior") {
		t.Fatalf("prompt while running = %v", resp)
	}
	c.send(`{"id":"3","type":"get_state"}`)
	if st := c.until(isResponse("3"))["data"].(map[string]any); st["isStreaming"] != true {
		t.Fatalf("state = %v, want isStreaming", st)
	}
	c.send(`{"id":"4","type":"prompt","message":"later","streamingBehavior":"followUp"}`)
	if d := c.until(isResponse("4"))["data"].(map[string]any)["disposition"]; d != "queued" {
		t.Fatalf("followUp disposition = %v", d)
	}
	c.until(isType("agent_settled"))
	c.close()
	c.checkEvents()
}

func TestApprovalRoundTrip(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCallWithID("call_1", "write", map[string]any{"path": "a.txt", "content": "x"}))),
		faux.Reply(faux.Message(faux.Text("written"))),
	)
	c := startRPC(t, newSession(t, p), coding.NeedsApproval)
	c.send(`{"id":"1","type":"prompt","message":"write a file"}`)
	req := c.until(isType("tool_approval_request"))
	if req["toolCallId"] != "call_1" || req["toolName"] != "write" {
		t.Fatalf("approval request = %v", req)
	}
	c.send(`{"id":"2","type":"approve","toolCallId":"nope","decision":"once"}`)
	if r := c.until(isResponse("2")); r["success"] != false {
		t.Fatalf("approving an unknown call should fail: %v", r)
	}
	c.send(`{"id":"3","type":"approve","toolCallId":"call_1","decision":"once"}`)
	if r := c.until(isResponse("3")); r["success"] != true {
		t.Fatalf("approve = %v", r)
	}
	end := c.until(isType("tool_execution_end"))
	if end["isError"] != false {
		t.Fatalf("tool should succeed after approval: %v", end)
	}
	settled := c.until(isType("agent_settled"))
	if settled["aborted"] != false {
		t.Fatalf("settled = %v", settled)
	}
	c.close()
	c.checkEvents()
}

func TestAbortWhileWaitingForApproval(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.ToolCallWithID("call_1", "bash", map[string]any{"command": "echo hi"}))))
	c := startRPC(t, newSession(t, p), coding.NeedsApproval)
	c.send(`{"id":"1","type":"prompt","message":"run it"}`)
	c.until(isType("tool_approval_request"))
	c.send(`{"id":"2","type":"abort"}`)
	var sawSettled bool
	c.until(func(v map[string]any) bool {
		if v["type"] == "agent_settled" {
			sawSettled = true
			if v["aborted"] != true {
				t.Fatalf("settled = %v, want aborted", v)
			}
		}
		return v["type"] == "response" && v["id"] == "2"
	})
	if !sawSettled {
		t.Fatal("abort responded before agent_settled")
	}
	c.close()
	c.checkEvents()
}

func TestSteerWhileIdleStartsARun(t *testing.T) {
	c := startRPC(t, newSession(t, faux.New(faux.Reply(faux.Message(faux.Text("ok"))))), nil)
	c.send(`{"id":"1","type":"steer","message":"go"}`)
	if d := c.until(isResponse("1"))["data"].(map[string]any)["disposition"]; d != "started" {
		t.Fatalf("idle steer disposition = %v, want started", d)
	}
	c.until(isType("agent_settled"))
	c.close()
}

func TestBadInput(t *testing.T) {
	c := startRPC(t, newSession(t, faux.New()), nil)
	c.send(`not json`)
	if r := c.until(isType("response")); r["command"] != "parse" || r["success"] != false {
		t.Fatalf("parse error = %v", r)
	}
	c.send(`{"id":"u","type":"frobnicate"}`)
	if r := c.until(isResponse("u")); r["error"] != "Unknown command: frobnicate" {
		t.Fatalf("unknown = %v", r)
	}
	c.send(`{"id":"b","type":"bash","command":"ls"}`)
	if r := c.until(isResponse("b")); !strings.Contains(r["error"].(string), "not supported by goPi") {
		t.Fatalf("unsupported = %v", r)
	}
	c.send(`{"id":"n","type":"set_session_name","name":"  "}`)
	if r := c.until(isResponse("n")); r["error"] != "Session name cannot be empty" {
		t.Fatalf("empty name = %v", r)
	}
	c.send(`{"id":"a","type":"set_approval_mode","mode":"yolo"}`)
	if r := c.until(isResponse("a")); r["error"] != `mode must be "default", "auto_edit" or "turbo"` {
		t.Fatalf("bad approval mode = %v", r)
	}
	c.send(`{"id":"h","type":"get_available_models"}`)
	if r := c.until(isResponse("h")); r["success"] != false {
		t.Fatalf("no host should fail: %v", r)
	}
	c.close()
}

func TestCompactNothingToCompactSettles(t *testing.T) {
	c := startRPC(t, newSession(t, faux.New()), nil)
	c.send(`{"id":"1","type":"compact"}`)
	var sawSettled bool
	resp := c.until(func(v map[string]any) bool {
		sawSettled = sawSettled || v["type"] == "agent_settled"
		return v["type"] == "response" && v["id"] == "1"
	})
	if resp["success"] != false || !sawSettled {
		t.Fatalf("compact on an empty session = %v (settled before response: %v)", resp, sawSettled)
	}
	c.close()
	c.checkEvents()
}

func TestForkSwitchesSessionAndReloads(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("one"))), faux.Reply(faux.Message(faux.Text("two"))))
	c := startRPC(t, newSession(t, p), nil)
	c.send(`{"id":"1","type":"prompt","message":"first question"}`)
	first := c.until(isType("message_end"))
	c.until(isType("agent_settled"))
	c.send(`{"id":"2","type":"prompt","message":"second question"}`)
	c.until(isType("agent_settled"))

	c.send(`{"id":"3","type":"get_fork_messages"}`)
	msgs := c.until(isResponse("3"))["data"].(map[string]any)["messages"].([]any)
	if len(msgs) != 2 || first["entryId"] != msgs[0].(map[string]any)["entryId"] {
		t.Fatalf("fork messages = %v", msgs)
	}
	second := msgs[1].(map[string]any)
	if second["text"] != "second question" {
		t.Fatalf("second fork message = %v", second)
	}
	c.send(`{"id":"4","type":"fork","entryId":"` + second["entryId"].(string) + `"}`)
	loaded := c.until(isType("session_loaded"))
	if n := len(loaded["messages"].([]any)); n != 2 {
		t.Fatalf("forked session has %d messages, want 2 (first question + answer)", n)
	}
	resp := c.until(isResponse("4"))
	if resp["data"].(map[string]any)["text"] != "second question" {
		t.Fatalf("fork response = %v", resp)
	}
	c.send(`{"id":"5","type":"fork","entryId":"missing"}`)
	if r := c.until(isResponse("5")); r["success"] != false {
		t.Fatalf("fork with an unknown entry should fail: %v", r)
	}
	c.close()
}

func TestStdinCloseAbortsTheRun(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text(strings.Repeat("long ", 2000)))))
	p.Delay = 2 * time.Millisecond
	c := startRPC(t, newSession(t, p), nil)
	c.send(`{"id":"1","type":"prompt","message":"go"}`)
	c.until(isType("message_update"))
	c.close()
	last := c.all[len(c.all)-1]
	if protocol.TypeOf(last) != "agent_settled" || !strings.Contains(string(last), `"aborted":true`) {
		t.Fatalf("last record = %s, want agent_settled aborted", last)
	}
	c.checkEvents()
}

func entriesFromMessages(messages []ai.Message) []session.HistoryEntry {
	entries := make([]session.HistoryEntry, len(messages))
	for i, msg := range messages {
		entries[i].Message = msg
	}
	return entries
}

func TestPagedHistory(t *testing.T) {
	var messages []ai.Message
	for i := 0; i < 12; i++ {
		messages = append(messages, &ai.UserMessage{Timestamp: int64(i)})
	}
	messages = append(messages, &ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "call", Name: "read", Arguments: json.RawMessage("{}")}}}, &ai.ToolResultMessage{ToolCallID: "call", Content: []ai.Content{ai.TextContent{Text: "large-result"}}})
	for i := 0; i < historyPageSize-1; i++ {
		messages = append(messages, &ai.UserMessage{Content: []ai.Content{ai.ImageContent{Data: "large-image"}}})
	}
	h := &historySnapshot{id: 1, entries: entriesFromMessages(messages)}
	page := h.page(len(messages))
	buf, err := json.Marshal(page)
	if err != nil || bytes.Contains(buf, []byte("large-")) || page["before"] != 12 {
		t.Fatalf("page boundary or leaked detail: %v %v", page["before"], err)
	}
	m := mode{history: h}
	if m.historyCommand(Command{Type: "history_page", Before: 12, HistoryID: 2}).Success {
		t.Fatal("accepted stale history")
	}
	if got := h.page(12); got["before"] != 0 || len(got["messages"].([]any)) != 12 {
		t.Fatal("incorrect previous page")
	}
	for index, want := range map[int]string{13: "large-result", 14: "large-image"} {
		r := m.historyCommand(Command{Type: "history_detail", HistoryID: 1, Index: index})
		data, err := json.Marshal(r.Data)
		if err != nil || !r.Success || !bytes.Contains(data, []byte(want)) {
			t.Fatal("missing lazy content")
		}
	}
}

type rejectedPrompt struct{ coding.Runtime }

func (rejectedPrompt) Run(context.Context, protocol.RunRequest, protocol.RunIO) error {
	return io.ErrUnexpectedEOF
}

func TestRecoverPromptBeforeFirstEvent(t *testing.T) {
	c := startRPC(t, rejectedPrompt{newSession(t, faux.New())}, nil)
	c.send(`{"type":"prompt","message":"keep my draft"}`)
	event := c.until(isType("queue_update"))
	if discarded := event["discarded"].([]any); len(discarded) != 1 || discarded[0] != "keep my draft" {
		t.Fatal(event)
	}
	c.until(isType("agent_settled"))
	c.close()
	c.checkEvents()
}

func TestDesktopEditForkPreservesOriginalAndImages(t *testing.T) {
	r := newSession(t, faux.New())
	sm := r.Session()
	for _, msg := range []*ai.UserMessage{
		{Timestamp: 10, Content: []ai.Content{ai.TextContent{Text: "same"}}},
		{Timestamp: 20, Content: []ai.Content{ai.TextContent{Text: "same"}, ai.ImageContent{MimeType: "image/png", Data: "YWJj"}}},
	} {
		if _, err := sm.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	c := startRPC(t, r, nil)
	c.next()
	c.send(`{"type":"fork_for_edit","editTimestamp":20,"id":"edit"}`)
	loaded := c.until(isType("session_loaded"))
	if len(loaded["messages"].([]any)) != 1 || len(sm.Transcript()) != 2 {
		t.Fatal("wrong fork position")
	}
	data := c.until(isResponse("edit"))["data"].(map[string]any)
	if data["text"] != "same" || data["images"].([]any)[0].(map[string]any)["data"] != "YWJj" {
		t.Fatal(data)
	}
	c.send(`{"type":"fork_for_edit","editTimestamp":20,"id":"stale"}`)
	if c.until(isResponse("stale"))["success"] != false {
		t.Fatal("stale edit accepted")
	}
	c.close()
}

type desktopPreflight struct{ coding.Runtime }

func (desktopPreflight) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	trace := httptrace.ContextClientTrace(ctx)
	if trace != nil {
		trace.GetConn("private-address")
		trace.WroteRequest(httptrace.WroteRequestInfo{})
	}
	return context.Canceled
}
func TestDesktopStagesAndFailedAttachment(t *testing.T) {
	runner := desktopPreflight{newSession(t, faux.New())}
	var output bytes.Buffer
	cmd := `{"id":"1","type":"prompt","message":"draft","images":[{"type":"image","data":"YWJj","mimeType":"image/png"}]}`
	m := &mode{out: &writer{w: &output}, history: &historySnapshot{}}
	m.setRunnerLocked(runner)
	var c Command
	if err := json.Unmarshal([]byte(cmd), &c); err != nil {
		t.Fatal(err)
	}
	if err := m.startPrompt(c.Message, c.Images); err != nil {
		t.Fatal(err)
	}
	<-m.done
	lines := output.String()
	if strings.Contains(lines, "private-address") || !strings.Contains(lines, "connecting") || !strings.Contains(lines, "waiting") || !strings.Contains(lines, "prompt_returned") || !strings.Contains(lines, "YWJj") {
		t.Fatal(lines)
	}
}

func TestDesktopConversationExportAndUsage(t *testing.T) {
	messages := []ai.Message{
		&ai.UserMessage{Timestamp: 1, Content: []ai.Content{ai.TextContent{Text: "中文"}, ai.ImageContent{Data: "secret"}}},
		&ai.AssistantMessage{Usage: ai.Usage{TotalTokens: 12, Output: 3}, Content: []ai.Content{ai.ThinkingContent{Thinking: "secret"}}},
		&ai.ToolResultMessage{Content: []ai.Content{ai.TextContent{Text: "secret"}}},
		&ai.AssistantMessage{Usage: ai.Usage{Input: 1, Output: 3, Reasoning: 2, CacheRead: 4}, Content: []ai.Content{ai.TextContent{Text: "**ok**"}}},
		&ai.UserMessage{Timestamp: 2},
		&ai.AssistantMessage{Usage: ai.Usage{TotalTokens: 9}},
	}
	h := historySnapshot{durations: map[int64]int64{1: 100, 2: 200}, entries: entriesFromMessages(messages)}
	row := h.page(1)["messages"].([]any)[0].(map[string]any)
	if usage := row["taskUsage"].(ai.Usage); row["taskTokens"] != 20 || usage.Output != 6 || usage.CacheRead != 4 || usage.Input != 1 {
		t.Fatalf("split turn: %v", row)
	}
	if got := conversationMarkdown(messages); got != "# goPi 会话\n\n## 用户\n\n中文\n[图片已省略]\n\n## 助手\n\n**ok**\n" {
		t.Fatalf("export: %q", got)
	}
}

func TestPagedCompactionUsesStoredEntryType(t *testing.T) {
	r := newSession(t, faux.New())
	sm := r.Session()
	userID, err := sm.AppendMessage(session.CompactionSummaryMessage("user input", 123))
	if err != nil {
		t.Fatal(err)
	}
	summaryID, err := sm.AppendCompaction("checkpoint", userID, 100, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := mode{history: &historySnapshot{}}
	rows := m.loadedEvent(r).(map[string]any)["messages"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["role"] != ai.RoleUser || rows[0].(map[string]any)["entryId"] != userID {
		t.Fatal(rows)
	}
	summary := rows[1].(map[string]any)
	if summary["role"] != "compaction" || summary["summary"] != "checkpoint" || summary["content"] != nil {
		t.Fatal(summary)
	}
	if forks := forkMessages(r); len(forks) != 1 || forks[0].EntryID != userID {
		t.Fatal(forks)
	}
	if _, err := r.Branch(summaryID); err == nil {
		t.Fatal("compaction accepted as branch target")
	}
	if _, _, err := editTarget(r, Command{EditTimestamp: 123}); err != nil {
		t.Fatal(err)
	}
	full := (&mode{}).loadedEvent(r).(protocol.SessionLoadedEvent)
	if sum, ok := session.SummaryOf(full.Messages[1]); !ok || sum != "checkpoint" {
		t.Fatal("unpaged transcript changed")
	}
}

func BenchmarkPagedSessionRestore(b *testing.B) {
	r := newSession(b, faux.New())
	sm := r.Session()
	now := time.Now().UnixMilli()
	for i := range 5000 {
		if _, err := sm.AppendMessage(&ai.UserMessage{Timestamp: now + int64(i)*2, Content: []ai.Content{ai.TextContent{Text: "input"}}}); err != nil {
			b.Fatal(err)
		}
		if _, err := sm.AppendMessage(&ai.AssistantMessage{Timestamp: now + int64(i)*2 + 1, Content: []ai.Content{ai.TextContent{Text: "answer"}}, Usage: ai.Usage{Input: 20, Output: 5}}); err != nil {
			b.Fatal(err)
		}
	}
	m := mode{runner: r, history: &historySnapshot{}}
	b.ReportAllocs()
	for b.Loop() {
		m.loadedEvent(r)
		if st := m.state(); st.MessageCount != 10000 {
			b.Fatal(st.MessageCount)
		}
	}
}

func TestPagedStateSeparatesActiveBranchFromSessionTotals(t *testing.T) {
	r := newSession(t, faux.New())
	sm := r.Session()
	root, err := sm.AppendMessage(&ai.UserMessage{Timestamp: 100})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sm.AppendMessage(&ai.AssistantMessage{Usage: ai.Usage{Input: 10}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.AppendMessage(&ai.UserMessage{Timestamp: 200}); err != nil {
		t.Fatal(err)
	}
	if err := sm.Branch(root); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.AppendCompaction("summary", root, 5, nil, &ai.Usage{Output: 2}); err != nil {
		t.Fatal(err)
	}
	m := mode{runner: r, history: &historySnapshot{}}
	page := m.loadedEvent(r).(map[string]any)
	state := m.state()
	if state.MessageCount != 2 || state.Stats == nil || state.Stats.TotalMessages != 3 || state.Stats.Tokens.TotalTokens != 12 || state.Stats.SessionID != state.SessionID {
		t.Fatalf("invalid paged state: %+v, stats: %+v", state, state.Stats)
	}
	if len(page["messages"].([]any)) != 2 || page["usage"].(*ai.Usage).TotalTokens != 12 {
		t.Fatal(page)
	}
	m.history = nil
	full := m.loadedEvent(r).(protocol.SessionLoadedEvent)
	if len(full.Messages) != 2 || len(full.CompactionUsage) != 1 || full.Usage.TotalTokens != 12 || len(full.TaskDurations) != 1 {
		t.Fatal(full)
	}
	data, err := json.Marshal(m.state())
	if err != nil || bytes.Contains(data, []byte(`"stats"`)) {
		t.Fatalf("unexpected default state: %s, %v", data, err)
	}
}

func TestWriterReportsBrokenPipe(t *testing.T) {
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	output := newWriter(w, cancel)
	output.write(map[string]string{"type": "test"})
	if err := output.finish(); err == nil || ctx.Err() == nil {
		t.Fatal(err, ctx.Err())
	}
}
func TestPagedQueueRestoresImages(t *testing.T) {
	var buf bytes.Buffer
	m := mode{out: &writer{w: &buf}, history: &historySnapshot{}}
	m.emit(protocol.QueueUpdateEvent{Discarded: []string{"placeholder"}, Returned: []protocol.ReturnedPrompt{{Text: "draft", Images: []ai.ImageContent{{Data: "YWJj", MimeType: "image/png"}}}}})
	if got := buf.String(); strings.Contains(got, "placeholder") || !strings.Contains(got, "YWJj") || !strings.Contains(got, protocol.PromptReturned) {
		t.Fatal(got)
	}
}
