package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gopi/ai"
)

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func modelFor(srv *httptest.Server) ai.Model {
	m := testModel
	m.BaseURL = srv.URL
	return m
}

func simpleContext() ai.Context {
	return ai.Context{
		SystemPrompt: "be brief",
		Tools:        []ai.Tool{readFileTool},
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读一下 go.mod"}}}},
	}
}

func TestClientStreamsRecordedResponse(t *testing.T) {
	sseBody := readFile(t, "testdata/tool.sse")
	var gotReq struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		gotHeaders = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotReq)
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, sseBody)
	}))
	defer srv.Close()

	var mu sync.Mutex
	var requestBody []byte
	var rawEvents int
	c := &Client{APIKey: "test-key"}
	s := c.Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{
		OnRequest:  func(b []byte) { mu.Lock(); requestBody = b; mu.Unlock() },
		OnRawEvent: func(event, data string) { mu.Lock(); rawEvents++; mu.Unlock() },
	})
	var types []ai.Event
	for ev := range s.All() {
		types = append(types, ev)
	}
	m := s.Result()

	if m.StopReason != ai.StopReasonToolUse || len(m.ToolCalls()) != 2 {
		t.Fatalf("final = %+v", m)
	}
	if m.API != ai.APIAnthropicMessages || m.Provider != "anthropic" || m.Model != "claude-opus-5-5" || m.Timestamp == 0 {
		t.Fatalf("metadata = %+v", m)
	}
	if first, last := types[0], types[len(types)-1]; first.Type != ai.EventStart || last.Type != ai.EventDone || last.Message != m {
		t.Fatalf("first=%s last=%s", first.Type, last.Type)
	}
	if gotHeaders.Get("x-api-key") != "test-key" || gotHeaders.Get("anthropic-version") != DefaultVersion ||
		!strings.HasPrefix(gotHeaders.Get("content-type"), "application/json") {
		t.Fatalf("headers = %v", gotHeaders)
	}
	if gotReq.Model != "claude-opus-5-5" || !gotReq.Stream {
		t.Fatalf("request = %+v", gotReq)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(string(requestBody), `"read_file"`) {
		t.Fatalf("OnRequest got %s", requestBody)
	}
	if rawEvents != 73 { // tool.sse 里的事件数
		t.Fatalf("OnRawEvent called %d times", rawEvents)
	}
}

func TestClientHTTPErrorBecomesErrorMessage(t *testing.T) {
	errBody := readFile(t, "testdata/error-401.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, errBody)
	}))
	defer srv.Close()

	s := (&Client{APIKey: "invalid"}).Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{})
	var events []ai.Event
	for ev := range s.All() {
		events = append(events, ev)
	}
	m := s.Result()
	if m.StopReason != ai.StopReasonError {
		t.Fatalf("stop = %s", m.StopReason)
	}
	if !strings.Contains(m.ErrorMessage, "HTTP 401 authentication_error") || !strings.Contains(m.ErrorMessage, "Authentication Fails") {
		t.Fatalf("error message = %q", m.ErrorMessage)
	}
	// 请求没成功：没有 start，只有一个 error 事件
	if len(events) != 1 || events[0].Type != ai.EventError || events[0].Reason != ai.StopReasonError {
		t.Fatalf("events = %+v", events)
	}
}

func TestClientAbortMidStreamKeepsPartial(t *testing.T) {
	full := readFile(t, "testdata/tool.sse")
	// 只发到第一个工具调用的参数 `{"path": "go` 为止，然后挂起，直到客户端断开。
	cut := strings.Index(full, `"partial_json":"go"`)
	cut += strings.Index(full[cut:], "\n\n") + 2
	partial := full[:cut]

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, partial)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := (&Client{APIKey: "k"}).Stream(ctx, modelFor(srv), simpleContext(), ai.StreamOptions{})
	for ev := range s.All() {
		if ev.Type == ai.EventToolCallDelta && ev.Delta == "go" {
			cancel() // 用户按了中断
		}
	}
	done := make(chan *ai.AssistantMessage)
	go func() { done <- s.Result() }()
	var m *ai.AssistantMessage
	select {
	case m = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Result() did not return after cancel")
	}

	if m.StopReason != ai.StopReasonAborted || m.ErrorMessage != "Request was aborted" {
		t.Fatalf("final = %+v", m)
	}
	// 已经收到的内容都保留：完整的 thinking、半截的工具调用、message_start 里的 input tokens
	if len(m.Content) != 2 {
		t.Fatalf("content = %#v", m.Content)
	}
	if th := m.Content[0].(ai.ThinkingContent); !strings.HasPrefix(th.Thinking, "The user wants") || th.ThinkingSignature == "" {
		t.Fatalf("thinking = %+v", th)
	}
	tc := m.Content[1].(ai.ToolCall)
	if tc.Name != "read_file" || string(tc.Arguments) != "{}" || !strings.Contains(tc.ArgumentsError, `{"path": "go`) {
		t.Fatalf("partial tool call = %+v", tc)
	}
	if m.Usage.Input != 298 {
		t.Fatalf("usage = %+v", m.Usage)
	}
}

func TestClientMidStreamErrorEvent(t *testing.T) {
	full := readFile(t, "testdata/text.sse")
	start := full[:strings.Index(full, "\n\n")+2] // 只有 message_start
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, start)
		io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	}))
	defer srv.Close()

	m := (&Client{APIKey: "k"}).Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || m.ErrorMessage != "overloaded_error: Overloaded" || m.Usage.Input != 36 {
		t.Fatalf("final = %+v", m)
	}
}

func TestClientTruncatedStream(t *testing.T) {
	full := readFile(t, "testdata/text.sse")
	half := len(full) / 2
	atBoundary := full[:half+strings.Index(full[half:], "\n\n")+2] // 在事件边界处断开
	midLine := full[:half]                                         // 在一行 data 中间断开

	for name, body := range map[string]string{"at event boundary": atBoundary, "mid line": midLine} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, body) // 连接正常关闭，但没有 message_stop
			}))
			defer srv.Close()

			m := (&Client{APIKey: "k"}).Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{}).Result()
			if m.StopReason != ai.StopReasonError || m.ErrorMessage == "" {
				t.Fatalf("final = %+v", m)
			}
			if name == "at event boundary" && !strings.Contains(m.ErrorMessage, "before message_stop") {
				t.Fatalf("error = %q", m.ErrorMessage)
			}
			if len(m.Content) == 0 {
				t.Fatalf("partial content should be kept")
			}
			t.Logf("error: %.80s", m.ErrorMessage)
		})
	}
}

func TestClientMissingKey(t *testing.T) {
	m := (&Client{}).Stream(context.Background(), testModel, simpleContext(), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || !strings.Contains(m.ErrorMessage, "API key") {
		t.Fatalf("final = %+v", m)
	}
}
