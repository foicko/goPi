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
	c := &Client{APIKey: "test-key"}
	s := c.Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{
		OnRequest: func(b []byte) { mu.Lock(); requestBody = b; mu.Unlock() },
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
	if len(events) != 1 || events[0].Type != ai.EventError || events[0].Reason != ai.StopReasonError {
		t.Fatalf("events = %+v", events)
	}
}

func TestClientAbortMidStreamKeepsPartial(t *testing.T) {
	full := readFile(t, "testdata/tool.sse")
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
			cancel()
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
	start := full[:strings.Index(full, "\n\n")+2]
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
	atBoundary := full[:half+strings.Index(full[half:], "\n\n")+2]
	midLine := full[:half]

	for name, body := range map[string]string{"at event boundary": atBoundary, "mid line": midLine} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, body)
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

func TestUnclosedToolBlockIsNotExecutable(t *testing.T) {
	body := `event: message_start
data: {"type":"message_start","message":{"id":"r"}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"abc","name":"read_file","input":{"path":"test.txt"}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}

event: message_stop
data: {"type":"message_stop"}

`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
	defer srv.Close()
	m := (&Client{APIKey: "test"}).Stream(context.Background(), modelFor(srv), simpleContext(), ai.StreamOptions{}).Result()
	if m.StopReason != ai.StopReasonError || !strings.Contains(m.ErrorMessage, "unfinished tool") || len(m.ToolCalls()) != 1 {
		t.Fatalf("final: %+v", m)
	}
}
