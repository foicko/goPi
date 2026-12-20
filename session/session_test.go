package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/ai"
)

func user(text string, ts int64) *ai.UserMessage {
	return &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}, Timestamp: ts}
}

func assistant(text string, ts int64) *ai.AssistantMessage {
	return &ai.AssistantMessage{Content: []ai.Content{ai.TextContent{Text: text}}, API: "anthropic-messages", Provider: "deepseek", Model: "deepseek-flash", StopReason: ai.StopReasonStop, Timestamp: ts}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func TestFileCreatedLazilyThenAppended(t *testing.T) {
	dir := t.TempDir()
	m := must(Create("/work/proj", dir))
	must(m.AppendModelChange("deepseek", "deepseek-flash"))
	must(m.AppendThinkingLevelChange("low"))
	if _, err := os.Stat(m.File()); !os.IsNotExist(err) {
		t.Fatalf("file must not exist before the first message, stat err = %v", err)
	}
	id1 := must(m.AppendMessage(user("hi", 1)))
	got := lines(t, m.File())
	if len(got) != 4 {
		t.Fatalf("want header + 3 entries, got %d lines:\n%s", len(got), strings.Join(got, "\n"))
	}
	if !strings.HasPrefix(got[0], `{"type":"session","version":3,"id":"`) {
		t.Errorf("header: %s", got[0])
	}
	if !strings.Contains(got[1], `"parentId":null`) {
		t.Errorf("root entry must have parentId null: %s", got[1])
	}
	id2 := must(m.AppendMessage(assistant("hello", 2)))
	got = lines(t, m.File())
	if len(got) != 5 {
		t.Fatalf("want 5 lines, got %d", len(got))
	}
	var last struct{ ParentID string }
	json.Unmarshal([]byte(got[4]), &last)
	if last.ParentID != id1 || m.LeafID() != id2 {
		t.Errorf("parent = %q, want %q; leaf = %q, want %q", last.ParentID, id1, m.LeafID(), id2)
	}
	if base := filepath.Base(m.File()); !strings.HasSuffix(base, "_"+m.ID()+".jsonl") || strings.ContainsAny(base, ":") {
		t.Errorf("file name %q", base)
	}
}

func TestOpenRestoresContext(t *testing.T) {
	dir := t.TempDir()
	m := must(Create("/work/proj", dir))
	must(m.AppendThinkingLevelChange("high"))
	must(m.AppendMessage(user("hi", 1)))
	failed := assistant("", 2)
	failed.StopReason, failed.ErrorMessage = ai.StopReasonError, "HTTP 529 overloaded_error: Overloaded"
	must(m.AppendMessage(failed))
	must(m.AppendMessage(assistant("hello", 3)))

	o := must(Open(m.File()))
	if o.ID() != m.ID() || o.LeafID() != m.LeafID() {
		t.Fatalf("id/leaf differ after reopen")
	}
	c := o.BuildSessionContext()
	if len(c.Messages) != 3 || c.ThinkingLevel != "high" || c.Model == nil || c.Model.ModelID != "deepseek-flash" {
		t.Fatalf("context = %+v", c)
	}
	if a := c.Messages[2].(*ai.AssistantMessage); a.Text() != "hello" {
		t.Errorf("last message = %q", a.Text())
	}
	must(o.AppendMessage(user("again", 4)))
	if n := len(lines(t, m.File())); n != 6 {
		t.Errorf("want 6 lines after appending to the reopened session, got %d", n)
	}
}

func TestBranch(t *testing.T) {
	m := InMemory("/w")
	u1 := must(m.AppendMessage(user("one", 1)))
	must(m.AppendMessage(assistant("a1", 2)))
	oldLeaf := m.LeafID()
	if err := m.Branch(u1); err != nil {
		t.Fatal(err)
	}
	must(m.AppendMessage(assistant("a1-alt", 3)))
	c := m.BuildSessionContext()
	if len(c.Messages) != 2 || c.Messages[1].(*ai.AssistantMessage).Text() != "a1-alt" {
		t.Fatalf("branch context = %+v", c.Messages)
	}
	if old := m.GetBranch(oldLeaf); len(old) != 2 || old[1].Message.(*ai.AssistantMessage).Text() != "a1" {
		t.Errorf("old branch lost")
	}
	if m.Branch("nope") == nil {
		t.Error("branching to a missing entry must fail")
	}
}

func TestTruncatedLastLineIsSkipped(t *testing.T) {
	dir := t.TempDir()
	m := must(Create("/w", dir))
	must(m.AppendMessage(user("hi", 1)))
	f, _ := os.OpenFile(m.File(), os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"type":"message","id":"deadbeef","parentId":`)
	f.Close()

	o := must(Open(m.File()))
	backups := must(filepath.Glob(m.File() + ".partial-*"))
	if len(backups) != 1 || !strings.HasSuffix(string(must(os.ReadFile(backups[0]))), `"parentId":`) {
		t.Fatal("missing partial record backup")
	}
	if n := len(o.Entries()); n != 1 {
		t.Fatalf("want 1 entry, got %d", n)
	}
	must(o.AppendMessage(assistant("ok", 2)))
	o2 := must(Open(m.File()))
	if n := len(o2.Entries()); n != 2 {
		t.Fatalf("want 2 entries after repair, got %d", n)
	}
}

func TestStaleSessionCannotAppend(t *testing.T) {
	m := must(Create("/w", t.TempDir()))
	must(m.AppendMessage(user("hi", 1)))
	stale := must(Open(m.File()))
	must(m.AppendMessage(assistant("ok", 2)))
	if _, err := stale.AppendMessage(user("stale", 3)); err == nil {
		t.Fatal("stale writer appended to a changed session")
	}
	if entries := must(Open(m.File())).Entries(); len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
}

func TestUnknownEntriesKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x_s1.jsonl")
	content := `{"type":"session","version":3,"id":"s1","timestamp":"2026-11-14T08:00:00.000Z","cwd":"/w"}
{"type":"message","id":"a1","parentId":null,"timestamp":"2026-11-14T08:00:01.000Z","message":{"role":"user","content":"hi","timestamp":1}}
{"type":"label","id":"b2","parentId":"a1","timestamp":"2026-11-14T08:00:02.000Z","targetId":"a1","label":"start"}
{"type":"message","id":"c3","parentId":"b2","timestamp":"2026-11-14T08:00:03.000Z","message":{"role":"custom","customType":"x","content":"injected","display":true,"timestamp":2}}
`
	os.WriteFile(path, []byte(content), 0o600)
	m := must(Open(path))
	if c := m.BuildSessionContext(); len(c.Messages) != 1 {
		t.Fatalf("want only the user message in context, got %d", len(c.Messages))
	}
	label, _ := json.Marshal(m.Entry("b2"))
	if !strings.Contains(string(label), `"label":"start"`) {
		t.Errorf("unknown entry not preserved: %s", label)
	}
	custom, _ := json.Marshal(m.Entry("c3"))
	if !strings.Contains(string(custom), `"customType":"x"`) {
		t.Errorf("unknown message role not preserved: %s", custom)
	}
}

func TestListFindAndName(t *testing.T) {
	root := t.TempDir()
	dir := DefaultDir(root, "/work/proj")
	if strings.ContainsAny(filepath.Base(dir), `:\/`) || !strings.HasPrefix(filepath.Base(dir), "--") {
		t.Fatalf("DefaultDir = %q", dir)
	}
	a := must(Create("/work/proj", dir))
	must(a.AppendMessage(user("first session", 1000)))
	b := must(Create("/work/proj", dir))
	must(b.AppendMessage(user("second\nsession", 2000)))
	must(b.AppendSessionInfo("Named\nsession"))
	empty := must(Create("/work/proj", dir))
	_ = empty

	list := must(List(dir, ""))
	if len(list) != 2 {
		t.Fatalf("want 2 sessions, got %d", len(list))
	}
	if list[0].ID != b.ID() || list[0].Title() != "Named session" || list[1].Title() != "first session" {
		t.Errorf("list = %+v", list)
	}
	if got := FindByID(dir, a.ID()); got != a.File() {
		t.Errorf("FindByID = %q, want %q", got, a.File())
	}
	if FindByID(dir, "../../etc") != "" || FindByID(dir, "missing") != "" {
		t.Error("FindByID must reject bad or unknown ids")
	}
	if FindMostRecent(dir, "/elsewhere") != "" {
		t.Error("FindMostRecent must filter by cwd")
	}
	if FindMostRecent(dir, "/work/proj") == "" {
		t.Error("FindMostRecent found nothing")
	}
}

func TestCreateBranchedSessionAndStats(t *testing.T) {
	dir := t.TempDir()
	m := must(Create("/work/proj", dir))
	must(m.AppendMessage(user("one", 1)))
	a1 := must(m.AppendMessage(assistant("r1", 2)))
	must(m.AppendMessage(user("two", 3)))
	must(m.AppendMessage(assistant("r2", 4)))

	fork := must(m.CreateBranchedSession(a1))
	if fork.ID() == m.ID() || fork.Header().ParentSession != m.File() {
		t.Fatalf("fork header = %+v", fork.Header())
	}
	if got := lines(t, fork.File()); len(got) != 3 {
		t.Fatalf("fork file has %d lines, want header + 2 entries", len(got))
	}
	if msgs := fork.BuildSessionContext().Messages; len(msgs) != 2 {
		t.Fatalf("fork context has %d messages", len(msgs))
	}
	must(fork.AppendMessage(user("three", 5)))
	reopened := must(Open(fork.File()))
	if n := len(reopened.BuildSessionContext().Messages); n != 3 {
		t.Fatalf("reopened fork has %d messages", n)
	}
	if n := len(m.BuildSessionContext().Messages); n != 4 {
		t.Fatalf("original changed: %d messages", n)
	}

	empty := must(m.CreateBranchedSession(""))
	if _, err := os.Stat(empty.File()); !os.IsNotExist(err) {
		t.Fatal("an empty fork must not create its file yet")
	}
	if _, err := m.CreateBranchedSession("nope"); err == nil {
		t.Fatal("unknown entry should fail")
	}

	st := m.Stats()
	if st.UserMessages != 2 || st.AssistantMessages != 2 || st.TotalMessages != 4 || st.SessionFile != m.File() {
		t.Fatalf("stats = %+v", st)
	}
}

func TestArchivePreservesNameAndDelete(t *testing.T) {
	dir := t.TempDir()
	m, err := Create("/work", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage(user("hello", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendSessionInfo("My Chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendArchived(true); err != nil {
		t.Fatal(err)
	}
	if m.SessionName() != "My Chat" || !m.Archived() {
		t.Fatalf("in-memory name=%q archived=%v", m.SessionName(), m.Archived())
	}

	infos, err := List(dir, "/work")
	if err != nil || len(infos) != 1 || infos[0].Title() != "My Chat" || !infos[0].Archived {
		t.Fatalf("List = %+v, err=%v", infos, err)
	}

	if _, err := m.AppendArchived(false); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(m.File())
	if err != nil {
		t.Fatal(err)
	}
	if reopened.SessionName() != "My Chat" || reopened.Archived() {
		t.Fatalf("reopened name=%q archived=%v", reopened.SessionName(), reopened.Archived())
	}

	if err := Delete(m.File()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(m.File()); !os.IsNotExist(err) {
		t.Fatalf("session file still exists after Delete: %v", err)
	}
}

func TestWorkspaceAndBrokenHistory(t *testing.T) {
	cwd := t.TempDir()
	m := must(Create(cwd, t.TempDir()))
	id := must(m.AppendMessage(user("first", 1)))
	must(m.AppendMessage(user("middle", 2)))
	must(m.AppendMessage(user("last", 3)))
	orig := string(must(os.ReadFile(m.File())))
	if _, err := OpenForWorkspace(m.File(), t.TempDir()); err == nil {
		t.Fatal("accepted foreign session")
	}
	if len(must(OpenForWorkspace(m.File(), cwd)).Transcript()) != 3 {
		t.Fatal("wrong history")
	}
	lines := strings.Split(orig, "\n")
	for _, bad := range []string{"{", strings.Replace(lines[2], id, "missing", 1), lines[1], `{"type":"message","id":"broken","message":{"role":"user","content":42}}`} {
		data := strings.Replace(orig, lines[2], bad, 1)
		if err := os.WriteFile(m.File(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(m.File()); err == nil || !strings.Contains(err.Error(), "第 3 行") {
			t.Fatalf("accepted damaged line %s: %v", bad, err)
		}
		if string(must(os.ReadFile(m.File()))) != data {
			t.Fatal("damaged file modified")
		}
	}
}

func TestPagedToolOutputRestoration(t *testing.T) {
	cwd := t.TempDir()
	sm := must(Create(cwd, t.TempDir()))
	must(sm.AppendMessage(user("old", 1)))
	large := strings.Repeat("content", 8192)
	result := func(id string) *ai.ToolResultMessage {
		return &ai.ToolResultMessage{ToolCallID: id, ToolName: "read", Content: []ai.Content{ai.TextContent{Text: large}}}
	}
	archived := must(sm.AppendMessage(result("old")))
	kept := must(sm.AppendMessage(user("new", 3)))
	active := must(sm.AppendMessage(result("new")))
	must(sm.AppendCompaction("summary", kept, 50000, nil, nil))
	paged := must(OpenPaged(sm.File(), cwd))
	if paged.Entry(archived).archive == nil || paged.Entry(active).archive == nil {
		t.Fatal("expected large tool results to stay deferred on OpenPaged")
	}
	if got := paged.Entry(archived).Message.(*ai.ToolResultMessage); len(got.Content) != 0 {
		t.Fatal("retained historical payload")
	}
	if got := paged.Entry(active).Message.(*ai.ToolResultMessage); len(got.Content) != 0 {
		t.Fatal("eagerly loaded active payload before hydration")
	}
	hydrated, err := paged.HydrateContext()
	if err != nil || !hydrated {
		t.Fatalf("HydrateContext() = %v, %v; want true, nil", hydrated, err)
	}
	if paged.Entry(archived).archive == nil || paged.Entry(active).archive != nil {
		t.Fatal("unexpected deferred set after HydrateContext")
	}
	check := func(msg ai.Message) {
		t.Helper()
		if got := msg.(*ai.ToolResultMessage).Content; len(got) != 1 || got[0].(ai.TextContent).Text != large {
			t.Fatal("incomplete restored output")
		}
	}
	check(paged.Entry(active).Message)
	if hydrated, err := paged.HydrateContext(); err != nil || hydrated {
		t.Fatalf("second HydrateContext() = %v, %v; want false, nil", hydrated, err)
	}
	check(must(paged.ReadBranchMessage(archived)))
	check(must(paged.FullTranscript())[1])
	snapshot := paged.HistoryEntries()[1]
	check(must(snapshot.FullMessage()))
	fork := must(paged.CreateBranchedSession(archived))
	check(must(Open(fork.File())).Transcript()[1])
	if err := paged.Branch(archived); err != nil {
		t.Fatal(err)
	}
	check(paged.BuildSessionContext().Messages[1])
	orig := string(must(os.ReadFile(sm.File())))
	if err := os.WriteFile(sm.File(), []byte(strings.Replace(orig, large, strings.Repeat("X", len(large)), 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot.FullMessage(); err == nil {
		t.Fatal("stale offset accepted")
	}
}

func TestAppendMetaToFileAndPersistedInfo(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(dir, "work")
	sm, err := Create(cwd, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sm.PersistedInfo(); ok {
		t.Fatal("unflushed session reported persisted info")
	}
	if _, err := sm.AppendMessage(user("hello", 1000)); err != nil {
		t.Fatal(err)
	}
	info, ok := sm.PersistedInfo()
	if !ok || info.ID != sm.ID() || info.Title() != "hello" {
		t.Fatalf("unexpected persisted info: %+v ok=%v", info, ok)
	}
	if err := AppendSessionInfoToFile(sm.File(), cwd, "wrong-id", "bad"); err == nil {
		t.Fatal("accepted mismatched session id")
	}
	if err := AppendSessionInfoToFile(sm.File(), cwd, sm.ID(), "line1\n\nline2"); err != nil {
		t.Fatal(err)
	}
	if err := AppendArchivedToFile(sm.File(), cwd, sm.ID(), true); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenForWorkspace(sm.File(), cwd)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.SessionName() != "line1 line2" || !reopened.Archived() {
		t.Fatalf("unexpected metadata: name=%q archived=%v", reopened.SessionName(), reopened.Archived())
	}
}

func TestFastScanMatchesFullOpenOnLargeEscapedPayloads(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	sm := must(Create(cwd, dir))
	must(sm.AppendMessage(user("inspect escaped payloads", 1000)))
	escaped := strings.Repeat(`quote:\" slash:\\ nested:{"a":[1,2,"]}"]} `+"\n", 1500)
	tr := &ai.ToolResultMessage{
		ToolCallID: `call-"1"`,
		ToolName:   "bash",
		Content:    []ai.Content{ai.TextContent{Text: escaped}},
		Details:    json.RawMessage(`{"meta":"a\"b\\","arr":[true,false,null,-1.5e2]}`),
		IsError:    true,
		Timestamp:  2000,
	}
	id := must(sm.AppendMessage(tr))
	a := assistant("done", 3000)
	a.Usage = ai.Usage{Input: 100, Output: 50, TotalTokens: 150}
	must(sm.AppendMessage(a))

	paged := must(OpenPaged(sm.File(), cwd))
	got := paged.Entry(id).Message.(*ai.ToolResultMessage)
	if got.ToolCallID != tr.ToolCallID || got.ToolName != tr.ToolName || !got.IsError || got.Timestamp != tr.Timestamp {
		t.Fatalf("stub mismatch: %+v", got)
	}
	if paged.Entry(id).archive == nil || len(got.Content) != 0 {
		t.Fatalf("expected deferred payload on OpenPaged")
	}
	full, err := paged.ReadBranchMessage(id)
	if err != nil {
		t.Fatal(err)
	}
	if full.(*ai.ToolResultMessage).Content[0].(ai.TextContent).Text != escaped {
		t.Fatal("restored content mismatch")
	}

	// Trailing large tool result stays deferred while exposing estimated chars for token accounting.
	tailID := must(sm.AppendMessage(&ai.ToolResultMessage{
		ToolCallID: "call-tail",
		ToolName:   "read",
		Content:    []ai.Content{ai.ImageContent{Data: strings.Repeat("A", 40000), MimeType: "image/png"}},
		Timestamp:  4000,
	}))
	paged2 := must(OpenPaged(sm.File(), cwd))
	if paged2.Entry(tailID).archive == nil {
		t.Fatal("expected trailing large tool result to remain deferred")
	}
	if chars, ok := paged2.Entry(tailID).ArchivedChars(); !ok || chars != estimatedImageChars {
		t.Fatalf("ArchivedChars() = %d, %v; want %d, true", chars, ok, estimatedImageChars)
	}
	if paged2.Entry(id).archive == nil {
		t.Fatal("expected earlier tool result before last usage assistant to remain deferred")
	}
}
