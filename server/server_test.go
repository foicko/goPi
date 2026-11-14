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
	"strings"
	"testing"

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
	sess := newSession("s", nil, nil)
	_, events, unsubscribe := sess.Subscribe(0)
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
	backlog, _, unsub2 := sess.Subscribe(0)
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

	store, err := config.Load(filepath.Join(t.TempDir(), "settings.json"), config.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	s.srv.opts.Settings = store

	resp := s.do("PUT", "/api/settings", map[string]any{"model": "deepseek-flash", "apiKey": "sk-test-key-for-api-0042", "maxTokens": 8192})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), "for-api") {
		t.Fatalf("response leaks the key: %s", body)
	}
	var pub config.Public
	json.Unmarshal(body, &pub)
	if pub.Model != "deepseek-flash" || pub.MaxTokens != 8192 || !pub.HasAPIKey || pub.APIKeyHint != "sk-…0042" {
		t.Fatalf("public %+v", pub)
	}
	if got := store.Get(); got.APIKey != "sk-test-key-for-api-0042" {
		t.Fatalf("store %+v", got)
	}

	// 不合法的修改：400，带错误信息，设置不变。
	resp = s.do("PUT", "/api/settings", map[string]any{"baseUrl": "ftp://x"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if store.Get().BaseURL != config.Defaults().BaseURL {
		t.Fatal("invalid update applied")
	}

	// 跨站的 PUT 被 Origin 检查拦下。
	req, _ := http.NewRequest("PUT", s.ts.URL+"/api/settings", strings.NewReader(`{"model":"x"}`))
	req.Header.Set("X-Gopi-Token", "secret")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden || store.Get().Model != "deepseek-flash" {
		t.Fatalf("status %d, model %s", resp.StatusCode, store.Get().Model)
	}
}
