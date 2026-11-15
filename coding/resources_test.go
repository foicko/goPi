package coding

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
	"gopi/session"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseFrontmatter(t *testing.T) {
	fm, body := parseFrontmatter("\uFEFF---\r\nname: pdf\r\ndescription: >\r\n  Work with PDFs.\r\n  Fill forms.\r\nquoted: \"a \\\"b\\\"\"\r\nflag: true\r\nlist:\r\n  - x\r\n---\r\n\r\n# Body\r\n")
	if fm["name"] != "pdf" || fm["description"] != "Work with PDFs. Fill forms." || fm["quoted"] != `a "b"` || fm["flag"] != true {
		t.Fatalf("frontmatter = %#v", fm)
	}
	if body != "# Body" {
		t.Fatalf("body = %q", body)
	}
	if fm, body := parseFrontmatter("no frontmatter"); len(fm) != 0 || body != "no frontmatter" {
		t.Fatalf("plain = %v %q", fm, body)
	}
}

// 技能的发现规则（pi 的 loadSkillsFromDirInternal）：有 SKILL.md 的目录是一个技能；根目录下带说明的 .md 也算；
// 没有说明的不算；名字默认是目录名；同名的先到先得。
func TestLoadSkills(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	writeFile(t, filepath.Join(a, "pdf", "SKILL.md"), "---\ndescription: Work with PDF files\n---\nUse pdftotext.")
	writeFile(t, filepath.Join(a, "pdf", "nested", "SKILL.md"), "---\ndescription: hidden below a skill root\n---\n")
	writeFile(t, filepath.Join(a, "notes.md"), "---\nname: notes\ndescription: Take notes\ndisable-model-invocation: true\n---\n")
	writeFile(t, filepath.Join(a, "README.md"), "# not a skill")
	writeFile(t, filepath.Join(a, "Bad_Name", "SKILL.md"), "---\ndescription: bad name\n---\n")
	b := filepath.Join(root, "b")
	writeFile(t, filepath.Join(b, "pdf", "SKILL.md"), "---\ndescription: duplicate\n---\n")

	skills, diags := LoadSkills([]string{a, b, filepath.Join(root, "missing")})
	var names []string
	for _, s := range skills {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Bad_Name", "notes", "pdf"}) {
		t.Fatalf("skills = %v", names)
	}
	var msgs []string
	for _, d := range diags {
		msgs = append(msgs, d.Message)
	}
	joined := strings.Join(msgs, "|")
	if !strings.Contains(joined, "invalid characters") || !strings.Contains(joined, "collision") {
		t.Fatalf("diagnostics = %v", msgs)
	}

	prompt := FormatSkillsForPrompt(skills, "read")
	if !strings.Contains(prompt, "<name>pdf</name>") || strings.Contains(prompt, "<name>notes</name>") || !strings.Contains(prompt, "Use the read tool") {
		t.Fatalf("prompt =\n%s", prompt)
	}
	sp := BuildSystemPrompt(SystemPromptOptions{Skills: skills, Cwd: "/x"})
	if !strings.Contains(sp, "<skills>\nThe following skills") || strings.Index(sp, "<skills>") > strings.Index(sp, "<cwd>") {
		t.Fatalf("system prompt =\n%s", sp)
	}

	var pdf Skill
	for _, s := range skills {
		if s.Name == "pdf" {
			pdf = s
		}
	}
	got := expandSkillCommand("/skill:pdf fill form.pdf", skills)
	want := "<skill name=\"pdf\" location=\"" + pdf.FilePath + "\">\nReferences are relative to " + pdf.BaseDir + ".\n\nUse pdftotext.\n</skill>\n\nfill form.pdf"
	if got != want {
		t.Fatalf("expanded =\n%s", got)
	}
	if got := expandSkillCommand("/skill:nope x", skills); got != "/skill:nope x" {
		t.Fatalf("unknown skill = %q", got)
	}
}

func TestPromptTemplates(t *testing.T) {
	if got := parseCommandArgs(`a "b c" '' don't "unclosed`); !slices.Equal(got, []string{"a", "b c", "", "don't", `"unclosed`}) {
		t.Fatalf("args = %q", got)
	}
	got := substituteArgs("1=$1 all=$@ def=${3:-none} from2=${@:2} one=${@:2:1} missing=$9", []string{"x", "y", "z"})
	if got != "1=x all=x y z def=z from2=y z one=y missing=" {
		t.Fatalf("substitute = %q", got)
	}
	if got := substituteArgs("${2:-dflt} $ARGUMENTS", []string{"$1"}); got != "dflt $1" {
		t.Fatalf("no recursion = %q", got)
	}

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "review.md"), "---\ndescription: Review code\nargument-hint: <file>\n---\nReview $1 carefully.")
	writeFile(t, filepath.Join(dir, "plain.md"), "\nFirst line is the description\nmore")
	templates, _ := LoadPromptTemplates([]string{dir})
	if len(templates) != 2 {
		t.Fatalf("templates = %+v", templates)
	}
	if got := ExpandPromptTemplate("/review main.go", templates); got != "Review main.go carefully." {
		t.Fatalf("expanded = %q", got)
	}
	if got := ExpandPromptTemplate("/nope x", templates); got != "/nope x" {
		t.Fatalf("unknown = %q", got)
	}
	for _, tpl := range templates {
		if tpl.Name == "plain" && tpl.Description != "First line is the description" {
			t.Fatalf("description = %q", tpl.Description)
		}
	}
}

// prompt 和插话都会展开模板和技能；会话文件里记的是展开之后的消息。附带的图片原样（小图不缩放）进入请求。
func TestAgentSessionExpandsInputAndKeepsImages(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "fix.md"), "Fix the bug in $1.")
	templates, _ := LoadPromptTemplates([]string{dir})
	p := faux.New(faux.Reply(faux.Message(faux.Text("ok"))))
	sm := session.InMemory("/proj")
	s := newTestSession(t, p, sm, ai.RetryPolicy{})
	s.templates = templates

	gif := base64.StdEncoding.EncodeToString([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"))
	req := protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "/fix main.go"}, ai.ImageContent{Data: gif, MimeType: "image/gif"}}}}
	if err := s.Run(context.Background(), req, protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	u := p.Calls()[0].Messages[0].(*ai.UserMessage)
	if userText(u) != "Fix the bug in main.go." || len(u.Content) != 2 {
		t.Fatalf("request user message = %#v", u.Content)
	}
	if img, ok := u.Content[1].(ai.ImageContent); !ok || img.Data != gif {
		t.Fatalf("image changed: %#v", u.Content[1])
	}
	if got := userText(sm.Transcript()[0].(*ai.UserMessage)); got != "Fix the bug in main.go." {
		t.Fatalf("session stored %q", got)
	}
	cmds := s.Commands()
	if len(cmds) != 1 || cmds[0].Name != "fix" || cmds[0].Source != "prompt" {
		t.Fatalf("commands = %+v", cmds)
	}
}

// ClearQueue 清掉排队的消息并返回它们；之后的请求里没有它们。
func TestAgentSessionClearQueue(t *testing.T) {
	p := faux.New()
	var s *AgentSession
	var cleared []string
	p.Push(func(ai.Context) *ai.AssistantMessage {
		s.FollowUp("later", nil)
		_, cleared = s.ClearQueue()
		return faux.Message(faux.Text("done"))
	})
	s = newTestSession(t, p, nil, ai.RetryPolicy{})
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("q"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cleared, []string{"later"}) || len(p.Calls()) != 1 {
		t.Fatalf("cleared = %v, calls = %d", cleared, len(p.Calls()))
	}
	q := queueUpdates(t, &rec)
	if last := q[len(q)-1]; len(last["followUp"]) != 0 || len(last["discarded"]) != 0 {
		t.Fatalf("queue updates = %v", q)
	}
}

// AbortRetry 只取消重试：运行正常结束（不是 aborted），auto_retry_end 说 Retry cancelled。
func TestAgentSessionAbortRetry(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error(overloaded)))
	s := newTestSession(t, p, nil, ai.RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: time.Hour})
	if s.AbortRetry() {
		t.Fatal("AbortRetry with no retry pending should return false")
	}
	var rec protocol.Recorder
	emit := func(ev any) {
		rec.Emit(ev)
		if _, ok := ev.(protocol.AutoRetryStartEvent); ok {
			go func() {
				for !s.AbortRetry() {
					time.Sleep(time.Millisecond)
				}
			}()
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background(), prompt("hi"), protocol.RunIO{Emit: emit}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after AbortRetry")
	}
	checkRun(t, &rec, false)
	events := rec.Events()
	if last := string(events[len(events)-1]); !strings.Contains(last, `"finalError":"Retry cancelled"`) {
		t.Fatalf("last event = %s", last)
	}
}

// 名字、统计、fork 和 clone。
func TestAgentSessionManage(t *testing.T) {
	dir := t.TempDir()
	sm, err := session.Create("/proj", dir)
	if err != nil {
		t.Fatal(err)
	}
	p := faux.New(faux.Reply(faux.Message(faux.Text("a1"))), faux.Reply(faux.Message(faux.Text("a2"))))
	s := newTestSession(t, p, sm, ai.RetryPolicy{})
	run := func(text string, ts int64) {
		t.Helper()
		req := protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}, Timestamp: ts}}
		if err := s.Run(context.Background(), req, protocol.RunIO{}); err != nil {
			t.Fatal(err)
		}
	}
	run("first", 100)
	run("second", 200)
	if err := s.SetSessionName("my work"); err != nil || s.SessionName() != "my work" {
		t.Fatalf("name = %q, %v", s.SessionName(), err)
	}
	st := s.SessionStats()
	if st.UserMessages != 2 || st.AssistantMessages != 2 || st.SessionFile == "" || st.ContextTokens <= 0 {
		t.Fatalf("stats = %+v", st)
	}

	f, err := s.Fork(200, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Text != "second" || len(f.History) != 2 || f.SessionID == sm.ID() || f.Title != "first" {
		t.Fatalf("fork = %+v", f)
	}
	// fork 点在起名字之前，所以新会话没有名字，标题是第一条消息；clone 复制整条路径，名字也带过去。
	c, err := s.Fork(0, true)
	if err != nil || len(c.History) != 4 || c.Text != "" || c.Title != "my work" {
		t.Fatalf("clone = %+v, %v", c, err)
	}
	if _, err := s.Fork(999, false); err != ErrMessageNotFound {
		t.Fatalf("unknown message: %v", err)
	}
	// 新会话能接着对话，写的是自己的文件。
	p.Push(func(ai.Context) *ai.AssistantMessage { return faux.Message(faux.Text("forked")) })
	ns := f.Runner.(*AgentSession)
	if err := ns.Run(context.Background(), prompt("again"), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	if ns.Session().File() == sm.File() || len(ns.Session().Transcript()) != 4 || len(sm.Transcript()) != 4 {
		t.Fatalf("fork wrote to the wrong file or changed the original")
	}
}
