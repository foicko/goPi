package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding"
	"gopi/protocol"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// 会话管理的接口（名字、统计、命令、fork、导出、带图片的消息），用真的 coding.AgentSession 加假模型测试。
func newSessionServer(t *testing.T, p *faux.Provider) *testServer {
	t.Helper()
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	srv := New(Options{
		NewRunner: func() (protocol.Runner, error) {
			return coding.NewSession(coding.Options{
				Model: ai.Model{ID: "m", API: faux.API, Provider: "faux"}, Provider: p,
				Env: env.NewMemory("/proj", nil), Shell: &sh,
				PromptTemplates: []coding.PromptTemplate{{Name: "hi", Description: "Say hi", Content: "Hello $1"}},
			}, nil, ai.RetryPolicy{})
		},
		Token: "secret",
	})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	return &testServer{t: t, ts: ts, srv: srv, p: p}
}

func decode[T any](t *testing.T, resp *http.Response, status int) T {
	t.Helper()
	defer resp.Body.Close()
	var v T
	if resp.StatusCode != status {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d (want %d): %s", resp.StatusCode, status, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSessionManagementOverHTTP(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("one"))), faux.Reply(faux.Message(faux.Text("two"))))
	s := newSessionServer(t, p)
	id := s.createSession()
	ev := s.events(id, 0)
	base := "/api/sessions/" + id

	// 模板在服务端展开；图片随消息一起进入请求。
	gif := "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAICRAEAOw=="
	decode[SessionInfo](t, s.do("POST", base+"/prompt", map[string]any{"text": "/hi there", "images": []map[string]string{{"data": gif, "mimeType": "image/gif"}}}), http.StatusAccepted)
	ev.until(protocol.AgentSettled)
	u := p.Calls()[0].Messages[0].(*ai.UserMessage)
	if len(u.Content) != 2 || u.Content[0].(ai.TextContent).Text != "Hello there" {
		t.Fatalf("first request = %#v", u.Content)
	}
	decode[SessionInfo](t, s.do("POST", base+"/prompt", map[string]any{"text": "second"}), http.StatusAccepted)
	ev.until(protocol.AgentSettled)
	ev.check()
	if resp := s.do("POST", base+"/prompt", map[string]any{"images": []map[string]string{{"data": "x", "mimeType": "text/html"}}}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad image accepted: %d", resp.StatusCode)
	}

	cmds := decode[[]protocol.Command](t, s.do("GET", base+"/commands", nil), http.StatusOK)
	if len(cmds) != 1 || cmds[0].Name != "hi" {
		t.Fatalf("commands = %+v", cmds)
	}
	info := decode[SessionInfo](t, s.do("POST", base+"/name", map[string]string{"name": "重构计划"}), http.StatusOK)
	if info.Title != "重构计划" {
		t.Fatalf("title after rename = %q", info.Title)
	}
	stats := decode[protocol.SessionStats](t, s.do("GET", base+"/stats", nil), http.StatusOK)
	if stats.UserMessages != 2 || stats.AssistantMessages != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	cleared := decode[map[string][]string](t, s.do("POST", base+"/clear_queue", nil), http.StatusOK)
	if len(cleared["steering"]) != 0 || len(cleared["followUp"]) != 0 {
		t.Fatalf("clear_queue while idle = %v", cleared)
	}

	// fork 从第二条用户消息分出新会话：新会话的事件流以 session_loaded 开始，带着第一轮对话。
	ts := p.Calls()[1].Messages[2].(*ai.UserMessage).Timestamp
	forked := decode[struct {
		Session SessionInfo `json:"session"`
		Text    string      `json:"text"`
	}](t, s.do("POST", base+"/fork", map[string]any{"timestamp": ts}), http.StatusCreated)
	if forked.Text != "second" || forked.Session.ID == id {
		t.Fatalf("fork = %+v", forked)
	}
	loaded := s.events(forked.Session.ID, 0).until(protocol.SessionLoaded)
	var sl struct {
		Messages []json.RawMessage `json:"messages"`
	}
	json.Unmarshal(loaded.Event, &sl)
	if len(sl.Messages) != 2 {
		t.Fatalf("forked session_loaded has %d messages", len(sl.Messages))
	}
	clone := decode[struct {
		Session SessionInfo `json:"session"`
	}](t, s.do("POST", base+"/fork", map[string]any{"clone": true}), http.StatusCreated)
	if clone.Session.Title != "重构计划" {
		t.Fatalf("clone title = %q", clone.Session.Title)
	}
	if resp := s.do("POST", base+"/fork", map[string]any{"timestamp": 1}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("fork from unknown message: %d", resp.StatusCode)
	}

	resp := s.do("GET", base+"/export", nil)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	html := string(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(html, "<title>重构计划</title>") || !strings.Contains(html, "Hello there") ||
		!strings.Contains(html, "data:image/gif;base64,"+gif) {
		t.Fatalf("export: %d\n%s", resp.StatusCode, html)
	}
}

// 导出时文字被转义，不能注入脚本；图片只接受 image/* 的 base64。
func TestExportEscapes(t *testing.T) {
	msgs := []ai.Message{
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "<script>alert(1)</script>"}, ai.ImageContent{Data: "AA==", MimeType: "text/html"}}},
	}
	page := buildExport(msgs)
	if len(page[0].Blocks) != 1 {
		t.Fatalf("non-image mime type was kept: %+v", page[0].Blocks)
	}
	var b strings.Builder
	if err := exportTemplate.Execute(&b, map[string]any{"Title": "<b>", "ID": "x", "Exported": "", "Messages": page}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<script>alert") || strings.Contains(b.String(), "<title><b>") {
		t.Fatalf("not escaped:\n%s", b.String())
	}
}
