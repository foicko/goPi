package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/config"
	"gopi/protocol"
)

// 这些测试起一个真的 HTTP 服务（httptest），用真的 agent 加假 provider，像浏览器一样：
// 建会话 → 打开 SSE → POST prompt → 等审批事件 → POST approve → 读到 agent_settled。

func echoTool() *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{Name: "echo", Description: "echo", Parameters: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`)},
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct{ Text string }
			json.Unmarshal(args, &p)
			return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: p.Text}}}, nil
		},
	}
}

type testServer struct {
	t   *testing.T
	ts  *httptest.Server
	srv *Server
	p   *faux.Provider
}

func newTestServer(t *testing.T, steps ...faux.Step) *testServer {
	p := faux.New(steps...)
	srv := New(Options{
		NewRunner: func() (protocol.Runner, error) {
			return agent.New(agent.Options{Model: ai.Model{ID: "m", API: faux.API}, Provider: p, Tools: []*agent.Tool{echoTool()}}), nil
		},
		Token: "secret",
		Info:  func() map[string]any { return map[string]any{"model": "m"} },
	})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	return &testServer{t: t, ts: ts, srv: srv, p: p}
}

func (s *testServer) do(method, path string, body any) *http.Response {
	s.t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, s.ts.URL+path, r)
	req.Header.Set("X-Gopi-Token", "secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	return resp
}

func (s *testServer) createSession() string {
	resp := s.do("POST", "/api/sessions", nil)
	defer resp.Body.Close()
	var info SessionInfo
	json.NewDecoder(resp.Body).Decode(&info)
	if resp.StatusCode != http.StatusCreated || info.ID == "" {
		s.t.Fatalf("create session: %d %+v", resp.StatusCode, info)
	}
	return info.ID
}

// stream 是一个打开的 SSE 连接，next 读下一个 Envelope。
type stream struct {
	t    *testing.T
	resp *http.Response
	sc   *bufio.Scanner
	all  []protocol.Envelope
}

func (s *testServer) events(id string, lastEventID int64) *stream {
	s.t.Helper()
	req, _ := http.NewRequest("GET", s.ts.URL+"/api/sessions/"+id+"/events", nil)
	req.Header.Set("X-Gopi-Token", "secret")
	if lastEventID > 0 {
		req.Header.Set("Last-Event-ID", fmt.Sprint(lastEventID))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		s.t.Fatalf("content type %q", ct)
	}
	st := &stream{t: s.t, resp: resp, sc: bufio.NewScanner(resp.Body)}
	st.sc.Buffer(make([]byte, 1<<20), 1<<20)
	s.t.Cleanup(func() { resp.Body.Close() })
	return st
}

func (st *stream) next() protocol.Envelope {
	st.t.Helper()
	for st.sc.Scan() {
		line := st.sc.Text()
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var env protocol.Envelope
			if err := json.Unmarshal([]byte(data), &env); err != nil {
				st.t.Fatal(err)
			}
			st.all = append(st.all, env)
			return env
		}
	}
	st.t.Fatalf("stream ended: %v", st.sc.Err())
	return protocol.Envelope{}
}

// until 一直读到某种事件为止，返回它。
func (st *stream) until(typ string) protocol.Envelope {
	st.t.Helper()
	for {
		env := st.next()
		if protocol.TypeOf(env.Event) == typ {
			return env
		}
	}
}

// check 用 protocol.CheckStream 检查目前读到的全部事件。
func (st *stream) check() {
	st.t.Helper()
	var b bytes.Buffer
	for _, env := range st.all {
		line, _ := json.Marshal(env)
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := protocol.CheckStream(&b); err != nil {
		st.t.Fatalf("contract: %v\n%s", err, b.String())
	}
}

func TestRunWithApprovalOverHTTP(t *testing.T) {
	s := newTestServer(t,
		faux.Reply(faux.Message(faux.Text("我先 echo 一下"), faux.ToolCallWithID("c1", "echo", map[string]any{"text": "hi"}))),
		faux.Reply(faux.Message(faux.Text("好了"))),
	)
	id := s.createSession()
	st := s.events(id, 0)

	if resp := s.do("POST", "/api/sessions/"+id+"/prompt", map[string]string{"text": "echo hi"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt: %d", resp.StatusCode)
	}
	st.until(protocol.ToolApprovalRequest)

	// 运行中再发 prompt：409。
	if resp := s.do("POST", "/api/sessions/"+id+"/prompt", map[string]string{"text": "again"}); resp.StatusCode != http.StatusConflict {
		t.Errorf("prompt while running: %d, want 409", resp.StatusCode)
	}
	deletion := s.do("DELETE", "/api/sessions/"+id, nil)
	deletion.Body.Close()
	if deletion.StatusCode != http.StatusConflict {
		t.Fatalf("delete while running: %d, want 409", deletion.StatusCode)
	}
	// 不存在的 toolCallId：404。
	if resp := s.do("POST", "/api/sessions/"+id+"/approve", map[string]string{"toolCallId": "nope", "decision": "once"}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("approve unknown: %d", resp.StatusCode)
	}
	if resp := s.do("POST", "/api/sessions/"+id+"/approve", map[string]string{"toolCallId": "c1", "decision": "once"}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("approve: %d", resp.StatusCode)
	}
	settled := st.until(protocol.AgentSettled)
	if !strings.Contains(string(settled.Event), `"aborted":false`) {
		t.Errorf("settled = %s", settled.Event)
	}
	st.check()

	resp := s.do("GET", "/api/sessions", nil)
	var list []SessionInfo
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list) != 1 || list[0].Title != "echo hi" || list[0].Running || list[0].LastEventID != settled.ID {
		t.Errorf("list = %+v", list)
	}
}

func TestAbortDuringApprovalThenContinue(t *testing.T) {
	s := newTestServer(t,
		faux.Reply(faux.Message(faux.ToolCallWithID("c1", "echo", map[string]any{"text": "x"}))),
		faux.Reply(faux.Message(faux.Text("第二条消息的回答"))),
	)
	id := s.createSession()
	st := s.events(id, 0)
	s.do("POST", "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})
	st.until(protocol.ToolApprovalRequest)
	s.do("POST", "/api/sessions/"+id+"/abort", nil)
	if settled := st.until(protocol.AgentSettled); !strings.Contains(string(settled.Event), `"aborted":true`) {
		t.Errorf("settled = %s", settled.Event)
	}

	// 中断后马上发下一条：能正常完成，并且发给模型的历史里每个 tool_use 都有结果（不会 400）。
	if resp := s.do("POST", "/api/sessions/"+id+"/prompt", map[string]string{"text": "继续"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("second prompt: %d", resp.StatusCode)
	}
	st.until(protocol.AgentSettled)
	st.check()

	calls := s.p.Calls()
	results := map[string]bool{}
	for _, m := range calls[1].Messages {
		if r, ok := m.(*ai.ToolResultMessage); ok {
			results[r.ToolCallID] = true
		}
	}
	if !results["c1"] {
		t.Errorf("second request has an orphan tool_use: %+v", calls[1].Messages)
	}
}

func TestReplayFromLastEventID(t *testing.T) {
	s := newTestServer(t, faux.Reply(faux.Message(faux.Text("一二三四五六七八九十"))))
	id := s.createSession()
	st := s.events(id, 0)
	s.do("POST", "/api/sessions/"+id+"/prompt", map[string]string{"text": "数数"})
	last := st.until(protocol.AgentSettled)

	// 重连：从第 3 个事件之后开始补发，一直补到最后一个。
	re := s.events(id, 3)
	first := re.next()
	if first.ID != 4 {
		t.Errorf("first replayed id = %d, want 4", first.ID)
	}
	for env := first; env.ID != last.ID; env = re.next() {
	}
}

func TestSecurity(t *testing.T) {
	s := newTestServer(t)
	get := func(path string, mod func(*http.Request)) *http.Response {
		req, _ := http.NewRequest("GET", s.ts.URL+path, nil)
		mod(req)
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	if r := get("/api/sessions", func(*http.Request) {}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: %d", r.StatusCode)
	}
	if r := get("/api/sessions", func(r *http.Request) { r.Header.Set("X-Gopi-Token", "wrong") }); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", r.StatusCode)
	}
	if r := get("/api/sessions", func(r *http.Request) { r.Header.Set("X-Gopi-Token", "secret"); r.Host = "evil.example:80" }); r.StatusCode != http.StatusForbidden {
		t.Errorf("DNS rebinding host: %d", r.StatusCode)
	}
	if r := get("/api/sessions", func(r *http.Request) {
		r.Header.Set("X-Gopi-Token", "secret")
		r.Header.Set("Origin", "https://evil.example")
	}); r.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin: %d", r.StatusCode)
	}
	if r := get("/api/sessions", func(r *http.Request) {
		r.Header.Set("X-Gopi-Token", "secret")
		r.Header.Set("Origin", s.ts.URL)
	}); r.StatusCode != http.StatusOK {
		t.Errorf("same origin: %d", r.StatusCode)
	}

	// /api/auth：token 对了就换成 cookie 并跳转到首页。
	r := get("/api/auth?token=secret", func(*http.Request) {})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/" {
		t.Fatalf("auth: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == tokenCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookie)
	}
	if r := get("/api/info", func(r *http.Request) { r.AddCookie(cookie) }); r.StatusCode != http.StatusOK {
		t.Errorf("with cookie: %d", r.StatusCode)
	}
	if r := get("/api/auth?token=nope", func(*http.Request) {}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("auth with wrong token: %d", r.StatusCode)
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	sess := newSession(StoredSession{ID: "s"}, nil, false)
	_, events, unsubscribe := sess.subscribe(0, false)
	defer unsubscribe()
	for i := 0; i < subscriberBuffer+10; i++ {
		sess.emit(protocol.AgentSettledEvent{})
	}
	n := 0
	for range events { // channel 被关掉之后 range 结束
		n++
	}
	if n != subscriberBuffer {
		t.Errorf("received %d events before being dropped, want %d", n, subscriberBuffer)
	}
	// 被断开的订阅者重新订阅，能从日志里补齐全部事件。
	backlog, _, unsub2 := sess.subscribe(0, false)
	defer unsub2()
	if len(backlog) != subscriberBuffer+10 {
		t.Errorf("backlog has %d events", len(backlog))
	}
}

func TestSettingsAPI(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "GOPI_MODEL"} {
		t.Setenv(k, "")
	}
	s := newTestServer(t)
	// 没有配置设置存储时是 404。
	if resp := s.do("GET", "/api/settings", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}

	store, err := config.Load(filepath.Join(t.TempDir(), "settings.json"), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	s.srv.opts.Settings = store

	// 新建一个服务商，并把它设成默认。
	resp := s.do("PUT", "/api/settings/providers/deepseek", map[string]any{
		"name": "DeepSeek", "api": "anthropic-messages", "baseUrl": "https://api.deepseek.com/anthropic",
		"apiKey": "sk-test-key-for-api-0042", "models": []map[string]any{{"id": "deepseek-flash", "reasoning": true, "maxTokens": 8192}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), "for-api") {
		t.Fatalf("response leaks the key: %s", body)
	}
	if resp := s.do("PUT", "/api/settings", map[string]any{"defaultProvider": "deepseek", "defaultModel": "deepseek-flash"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var pub config.Public
	json.NewDecoder(s.do("GET", "/api/settings", nil).Body).Decode(&pub)
	if pub.DefaultProvider != "deepseek" || len(pub.Providers) != 2 || !pub.Providers[1].HasAPIKey || pub.Providers[1].APIKeyHint != "sk-…0042" || pub.Providers[1].Models[0].MaxTokens != 8192 {
		t.Fatalf("public %+v", pub)
	}
	if res, _, _ := store.Resolve(store.Default()); res.Key != "sk-test-key-for-api-0042" {
		t.Fatalf("store %+v", res)
	}

	// 不合法的修改：400，带错误信息，设置不变。
	resp = s.do("PUT", "/api/settings/providers/deepseek", map[string]any{"api": "anthropic-messages", "baseUrl": "ftp://x", "models": []any{}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if res, _, _ := store.Resolve(store.Default()); res.BaseURL != "https://api.deepseek.com/anthropic" {
		t.Fatal("invalid update applied")
	}

	// 删除默认服务商：默认值换到剩下的那个。
	if resp := s.do("DELETE", "/api/settings/providers/deepseek", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status %d", resp.StatusCode)
	}
	if d := store.Default(); d.Provider == "deepseek" {
		t.Fatalf("default not moved: %+v", d)
	}

	// 跨站的 PUT 被 Origin 检查拦下。
	req, _ := http.NewRequest("PUT", s.ts.URL+"/api/settings/providers/evil", strings.NewReader(`{"api":"anthropic-messages","baseUrl":"https://evil.example","models":[]}`))
	req.Header.Set("X-Gopi-Token", "secret")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden || len(store.Public().Providers) != 1 {
		t.Fatalf("status %d, providers %d", resp.StatusCode, len(store.Public().Providers))
	}

	// 没接上模型发现时是 501。
	if resp := s.do("POST", "/api/settings/discover-models", map[string]any{"api": "anthropic-messages"}); resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("discover status %d", resp.StatusCode)
	}
}

// fakeStore 是一个"磁盘上已经有一个会话"的 SessionStore，测试恢复会话用。
type fakeStore struct {
	p      *faux.Provider
	opened int
}

func (f *fakeStore) runner(history []ai.Message) protocol.Runner {
	return agent.New(agent.Options{Model: ai.Model{ID: "m", API: faux.API}, Provider: f.p, Messages: history})
}

var savedHistory = []ai.Message{
	&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "earlier question"}}, Timestamp: 1},
	&ai.AssistantMessage{Content: []ai.Content{ai.TextContent{Text: "earlier answer"}}, StopReason: ai.StopReasonStop, Timestamp: 2},
}

func (f *fakeStore) Create() (StoredSession, error) {
	return StoredSession{ID: "new-" + randomHex(4), Runner: f.runner(nil), CreatedAt: time.UnixMilli(3000), UpdatedAt: time.UnixMilli(3000)}, nil
}

func (f *fakeStore) Open(id string) (StoredSession, error) {
	if id != "saved" {
		return StoredSession{}, ErrSessionNotFound
	}
	f.opened++
	return StoredSession{ID: id, Runner: f.runner(savedHistory), Title: "earlier question", CreatedAt: time.UnixMilli(1000), UpdatedAt: time.UnixMilli(2000), History: savedHistory}, nil
}

func (f *fakeStore) List() ([]StoredInfo, error) {
	return []StoredInfo{{ID: "saved", Title: "earlier question", CreatedAt: time.UnixMilli(1000), UpdatedAt: time.UnixMilli(2000)}}, nil
}

// 保存过的会话：出现在列表里；第一次访问时打开（只打开一次），事件日志以 session_loaded 开头，
// 之后的对话带着恢复的历史；浏览器带着上一次启动的 Last-Event-ID 重连时从头补发。
func TestStoredSessionIsRestored(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("continuing"))))
	store := &fakeStore{p: p}
	srv := New(Options{Store: store, Token: "secret"})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	s := &testServer{t: t, ts: ts, srv: srv, p: p}

	newID := s.createSession()
	resp := s.do("GET", "/api/sessions", nil)
	var list []SessionInfo
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 2 || list[0].ID != newID || list[1].ID != "saved" || list[1].Title != "earlier question" {
		t.Fatalf("list = %+v", list)
	}

	st := s.events("saved", 0)
	first := st.next()
	if first.ID != 1 || protocol.TypeOf(first.Event) != protocol.SessionLoaded || !strings.Contains(string(first.Event), "earlier answer") {
		t.Fatalf("first event = %s", first.Event)
	}
	s.do("POST", "/api/sessions/saved/prompt", map[string]string{"text": "go on"}).Body.Close()
	st.until(protocol.AgentSettled)
	st.check()
	if n := len(p.Calls()[0].Messages); n != 3 {
		t.Errorf("model saw %d messages, want 3 (2 restored + 1 new)", n)
	}
	if store.opened != 1 {
		t.Errorf("opened %d times, want 1", store.opened)
	}

	// 上一次启动的 id：epoch 不同，从第 1 个事件补发。这一次启动的 id：只补后面的。
	stale := s.eventsWithID("saved", "0badbeef-40")
	if env := stale.next(); env.ID != 1 {
		t.Errorf("stale Last-Event-ID: first replayed id = %d, want 1", env.ID)
	}
	fresh := s.eventsWithID("saved", srv.epoch+"-1")
	if env := fresh.next(); env.ID != 2 {
		t.Errorf("current Last-Event-ID: first replayed id = %d, want 2", env.ID)
	}

	if resp := s.do("GET", "/api/sessions/missing", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing session: %d", resp.StatusCode)
	}
}

func (s *testServer) eventsWithID(id, lastEventID string) *stream {
	s.t.Helper()
	req, _ := http.NewRequest("GET", s.ts.URL+"/api/sessions/"+id+"/events", nil)
	req.Header.Set("X-Gopi-Token", "secret")
	req.Header.Set("Last-Event-ID", lastEventID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	st := &stream{t: s.t, resp: resp, sc: bufio.NewScanner(resp.Body)}
	st.sc.Buffer(make([]byte, 1<<20), 1<<20)
	s.t.Cleanup(func() { resp.Body.Close() })
	return st
}

// ctxRunner 是一个支持压缩和分支的假 Runner。
type ctxRunner struct{ protocol.Runner }

func (ctxRunner) Compact(ctx context.Context, instructions string, io protocol.RunIO) error {
	io.Emit(protocol.CompactionStartEvent{Reason: protocol.CompactionManual})
	io.Emit(protocol.CompactionEndEvent{Reason: protocol.CompactionManual, Result: map[string]string{"summary": instructions}})
	return nil
}

func (ctxRunner) Branch(ts int64) (protocol.BranchResult, error) {
	if ts != 42 {
		return protocol.BranchResult{}, protocol.ErrBranchMessageNotFound
	}
	return protocol.BranchResult{Text: "edit me", Messages: savedHistory[:1]}, nil
}

func TestCompactAndBranchOverHTTP(t *testing.T) {
	p := faux.New()
	srv := New(Options{Token: "secret", NewRunner: func() (protocol.Runner, error) {
		return ctxRunner{agent.New(agent.Options{Model: ai.Model{ID: "m", API: faux.API}, Provider: p})}, nil
	}})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	s := &testServer{t: t, ts: ts, srv: srv, p: p}

	id := s.createSession()
	st := s.events(id, 0)
	if resp := s.do("POST", "/api/sessions/"+id+"/compact", map[string]string{"instructions": "focus"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("compact: %d", resp.StatusCode)
	}
	st.until(protocol.AgentSettled)

	resp := s.do("POST", "/api/sessions/"+id+"/branch", map[string]int64{"timestamp": 42})
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || body["text"] != "edit me" {
		t.Fatalf("branch: %d %v", resp.StatusCode, body)
	}
	if env := st.next(); protocol.TypeOf(env.Event) != protocol.SessionLoaded {
		t.Fatalf("after branch: %s", env.Event)
	}
	st.check()
	if resp := s.do("POST", "/api/sessions/"+id+"/branch", map[string]int64{"timestamp": 7}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown message: %d", resp.StatusCode)
	}

	// 普通的 agent 不支持压缩：501。
	plain := newTestServer(t)
	pid := plain.createSession()
	if resp := plain.do("POST", "/api/sessions/"+pid+"/compact", nil); resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("compact on a plain runner: %d", resp.StatusCode)
	}
}

// queueRunner 是一个支持插话 / 追加的假 Runner：Run 一直阻塞到 release 收到值。
// closing 为 true 时模拟"运行快结束、队列已经关上"：Steer 返回 ErrNotRunning，同时让 Run 返回。
type queueRunner struct {
	mu                         sync.Mutex
	prompts, steers, followUps []string
	closing                    bool
	release                    chan struct{}
}

func (r *queueRunner) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	r.mu.Lock()
	r.prompts = append(r.prompts, req.Prompt.Content[0].(ai.TextContent).Text)
	r.closing = false
	r.mu.Unlock()
	select {
	case <-r.release:
	case <-ctx.Done():
	}
	return nil
}

func (r *queueRunner) Steer(text string, _ []ai.ImageContent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		go func() { r.release <- struct{}{} }()
		return protocol.ErrNotRunning
	}
	r.steers = append(r.steers, text)
	return nil
}

func (r *queueRunner) FollowUp(text string, _ []ai.ImageContent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.followUps = append(r.followUps, text)
	return nil
}

func (r *queueRunner) snapshot() (prompts, steers, followUps []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.prompts), slices.Clone(r.steers), slices.Clone(r.followUps)
}

// 插话 / 追加：没在运行时等于 prompt；运行中进队列；运行刚好在结束时等它结束，再当作 prompt。
func TestSteerAndFollowUpOverHTTP(t *testing.T) {
	r := &queueRunner{release: make(chan struct{})}
	srv := New(Options{Token: "secret", NewRunner: func() (protocol.Runner, error) { return r, nil }})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	s := &testServer{t: t, ts: ts, srv: srv}
	id := s.createSession()
	t.Cleanup(func() { s.do("POST", "/api/sessions/"+id+"/abort", nil) })

	queue := func(kind, text string) bool {
		t.Helper()
		resp := s.do("POST", "/api/sessions/"+id+"/"+kind, map[string]string{"text": text})
		defer resp.Body.Close()
		var body struct {
			Queued bool `json:"queued"`
		}
		json.NewDecoder(resp.Body).Decode(&body)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s %q: %d", kind, text, resp.StatusCode)
		}
		return body.Queued
	}
	waitPrompts := func(n int) {
		t.Helper()
		for range 200 {
			if p, _, _ := r.snapshot(); len(p) == n {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("Run was not called %d times", n)
	}

	if queue("steer", "first") {
		t.Fatal("steer while idle should start a run, not queue")
	}
	waitPrompts(1)
	if !queue("steer", "a") || !queue("follow_up", "b") {
		t.Fatal("messages while running should be queued")
	}
	r.mu.Lock()
	r.closing = true
	r.mu.Unlock()
	if queue("steer", "c") {
		t.Fatal("steer while the run is closing should become a prompt")
	}
	waitPrompts(2)
	prompts, steers, followUps := r.snapshot()
	if !slices.Equal(prompts, []string{"first", "c"}) || !slices.Equal(steers, []string{"a"}) || !slices.Equal(followUps, []string{"b"}) {
		t.Fatalf("prompts %v, steers %v, follow-ups %v", prompts, steers, followUps)
	}
	if resp := s.do("POST", "/api/sessions/"+id+"/steer", map[string]string{"text": " "}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty steer: %d", resp.StatusCode)
	}
}

type stubStore struct {
	mu     sync.Mutex
	opened map[string]int
	saved  map[string]StoredInfo
}

func (s *stubStore) Create() (StoredSession, error) {
	id := randomHex(6)
	now := time.Now()
	s.mu.Lock()
	s.saved[id] = StoredInfo{ID: id, CreatedAt: now, UpdatedAt: now}
	s.mu.Unlock()
	return StoredSession{ID: id, Runner: noopRunner{}, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *stubStore) Open(id string) (StoredSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, ok := s.saved[id]
	if !ok {
		return StoredSession{}, ErrSessionNotFound
	}
	s.opened[id]++
	return StoredSession{ID: id, Runner: noopRunner{}, CreatedAt: info.CreatedAt, UpdatedAt: info.UpdatedAt}, nil
}

func (s *stubStore) List() ([]StoredInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]StoredInfo, 0, len(s.saved))
	for _, info := range s.saved {
		out = append(out, info)
	}
	return out, nil
}

type noopRunner struct{}

func (noopRunner) Run(context.Context, protocol.RunRequest, protocol.RunIO) error { return nil }

func TestIdleSessionEviction(t *testing.T) {
	now := time.Now()
	st := &stubStore{
		opened: map[string]int{},
		saved: map[string]StoredInfo{
			"s1": {ID: "s1", CreatedAt: now, UpdatedAt: now},
			"s2": {ID: "s2", CreatedAt: now, UpdatedAt: now},
			"s3": {ID: "s3", CreatedAt: now, UpdatedAt: now},
		},
	}
	srv := New(Options{Store: st, Token: "secret", MaxCachedSessions: 2})
	ts := httptest.NewServer(srv.Handler())
	srv.opts.Addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	s := &testServer{t: t, ts: ts, srv: srv}

	get := func(id string) {
		t.Helper()
		resp := s.do("GET", "/api/sessions/"+id, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d", id, resp.StatusCode)
		}
	}

	// 打开 s1、s2，再访问一次 s1 让 s2 成为最久未访问的；打开 s3 时应淘汰 s2。
	get("s1")
	get("s2")
	get("s1")
	get("s3")

	srv.mu.Lock()
	_, hasS1 := srv.sessions["s1"]
	_, hasS2 := srv.sessions["s2"]
	_, hasS3 := srv.sessions["s3"]
	srv.mu.Unlock()
	if !hasS1 || hasS2 || !hasS3 {
		t.Fatalf("expected s2 evicted (s1=%v s2=%v s3=%v)", hasS1, hasS2, hasS3)
	}

	// 再次访问 s2 应按需重新 Open。
	get("s2")
	st.mu.Lock()
	opens := st.opened["s2"]
	st.mu.Unlock()
	if opens != 2 {
		t.Fatalf("expected s2 opened twice after eviction, got %d", opens)
	}
}

func TestArchiveAndDeleteSession(t *testing.T) {
	s := newTestServer(t)
	id := s.createSession()
	stream := s.events(id, 0)

	resp := s.do("POST", "/api/sessions/"+id+"/archive", map[string]bool{"archived": true})
	var info SessionInfo
	json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !info.Archived {
		t.Fatalf("archive = %d %+v", resp.StatusCode, info)
	}

	resp = s.do("POST", "/api/sessions/"+id+"/archive", map[string]bool{"archived": false})
	info = SessionInfo{}
	json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || info.Archived {
		t.Fatalf("unarchive = %d %+v", resp.StatusCode, info)
	}

	resp = s.do("DELETE", "/api/sessions/"+id, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", resp.StatusCode)
	}
	disconnected := make(chan error, 1)
	go func() {
		for stream.sc.Scan() {
		}
		disconnected <- stream.sc.Err()
	}()
	select {
	case err := <-disconnected:
		if err != nil {
			t.Fatalf("subscriber did not close cleanly: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("subscriber still connected after delete")
	}

	resp = s.do("GET", "/api/sessions/"+id, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("after delete GET = %d, want 404", resp.StatusCode)
	}
}
