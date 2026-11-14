package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"gopi/ai"
)

// 测试数据是 DeepSeek 的 Responses 兼容端点录的（见 testdata/README.md），Provider 用 "deepseek"。
var testModel = ai.Model{ID: "deepseek-flash", API: ai.APIOpenAIResponses, Provider: "deepseek", Reasoning: true, MaxTokens: 2048}

var readFileTool = ai.Tool{
	Name:        "read_file",
	Description: "Read a text file",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// serve 起一个本地 HTTP 服务，把录好的 SSE 原样写回去；记下收到的请求体。
func serve(t *testing.T, status int, body string) (*httptest.Server, func() []byte) {
	t.Helper()
	var mu sync.Mutex
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" || r.Header.Get("authorization") != "Bearer test-key" {
			http.Error(w, "bad request", http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = b
		mu.Unlock()
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []byte { mu.Lock(); defer mu.Unlock(); return got }
}

func stream(t *testing.T, srv *httptest.Server, conv ai.Context, opts ai.StreamOptions) (*ai.AssistantMessage, []ai.Event) {
	t.Helper()
	m := testModel
	m.BaseURL = srv.URL
	s := (&Client{APIKey: "test-key"}).Stream(context.Background(), m, conv, opts)
	var events []ai.Event
	for ev := range s.All() {
		events = append(events, ev)
	}
	return s.Result(), events
}

// checkEvents 检查块事件的配对：每个块 start → delta… → end，ContentIndex 依次递增。
func checkEvents(t *testing.T, events []ai.Event) {
	t.Helper()
	if events[0].Type != ai.EventStart {
		t.Fatalf("first event %s", events[0].Type)
	}
	open := -1
	next := 0
	for _, ev := range events[1 : len(events)-1] {
		switch {
		case strings.HasSuffix(string(ev.Type), "_start"):
			if open != -1 || ev.ContentIndex != next {
				t.Fatalf("%s at %d while %d open (next %d)", ev.Type, ev.ContentIndex, open, next)
			}
			open = ev.ContentIndex
		case strings.HasSuffix(string(ev.Type), "_delta"):
			if ev.ContentIndex != open {
				t.Fatalf("%s for block %d, open %d", ev.Type, ev.ContentIndex, open)
			}
		case strings.HasSuffix(string(ev.Type), "_end"):
			if ev.ContentIndex != open {
				t.Fatalf("%s for block %d, open %d", ev.Type, ev.ContentIndex, open)
			}
			open = -1
			next++
		}
	}
}

func TestStreamRecordedText(t *testing.T) {
	srv, _ := serve(t, 200, readFile(t, "testdata/responses-text.sse"))
	m, events := stream(t, srv, ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}}, ai.StreamOptions{})
	if m.StopReason != ai.StopReasonStop || len(m.Content) != 2 {
		t.Fatalf("final = %+v", m)
	}
	checkEvents(t, events)
	th, ok := m.Content[0].(ai.ThinkingContent)
	if !ok || th.Thinking == "" || !strings.Contains(th.ThinkingSignature, `"encrypted_content"`) {
		t.Fatalf("thinking = %+v", m.Content[0])
	}
	text, ok := m.Content[1].(ai.TextContent)
	if !ok || text.Text == "" || !strings.HasPrefix(text.TextSignature, `{"v":1,"id":"`) {
		t.Fatalf("text = %+v", m.Content[1])
	}
	if m.ResponseID == "" || m.Usage.Output == 0 || m.Usage.TotalTokens == 0 {
		t.Fatalf("metadata = %+v", m)
	}
	if last := events[len(events)-1]; last.Type != ai.EventDone || last.Message != m {
		t.Fatalf("last = %+v", last)
	}
}

// 两个并行的工具调用：id 是 "call_id|item_id"，参数以 output_item.done 里的完整参数为准；
// usage 的 input 减掉了缓存命中（298 - 128）。
func TestStreamRecordedToolCalls(t *testing.T) {
	srv, gotReq := serve(t, 200, readFile(t, "testdata/responses-tool.sse"))
	var raw int
	var mu sync.Mutex
	conv := ai.Context{Tools: []ai.Tool{readFileTool}, Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读一下 go.mod 和 README.md 这两个文件"}}}}}
	m, events := stream(t, srv, conv, ai.StreamOptions{Reasoning: ai.ThinkingLow, OnRawEvent: func(string, string) { mu.Lock(); raw++; mu.Unlock() }})
	checkEvents(t, events)
	calls := m.ToolCalls()
	if m.StopReason != ai.StopReasonToolUse || len(calls) != 2 {
		t.Fatalf("final = %+v", m)
	}
	if calls[0].ID != "call_00_PDNGh5h81sG2arqnwVLO2566|ac1ed118-fa7d-4cdb-b49c-3a5b1817ebc0" || string(calls[0].Arguments) != `{"path": "go.mod"}` {
		t.Fatalf("call 0 = %+v", calls[0])
	}
	want := ai.Usage{Input: 170, Output: 103, CacheRead: 128, Reasoning: 35, TotalTokens: 401}
	if m.Usage != want {
		t.Fatalf("usage = %+v, want %+v", m.Usage, want)
	}
	mu.Lock()
	if raw != 65 { // responses-tool.sse 里的事件数（sequence_number 0…64）
		t.Errorf("OnRawEvent called %d times", raw)
	}
	mu.Unlock()

	// 请求体：和录制时发的一样（录制时的工具定义带 strict: false，pi 现在对兼容端点不发 strict）。
	var req, rec map[string]any
	json.Unmarshal(gotReq(), &req)
	json.Unmarshal([]byte(readFile(t, "testdata/responses-tool.request.json")), &rec)
	for _, tl := range rec["tools"].([]any) {
		delete(tl.(map[string]any), "strict")
	}
	if !reflect.DeepEqual(req, rec) {
		t.Fatalf("request\n got %v\nwant %v", req, rec)
	}
}

// 第二轮：把上一轮的回复和两个工具结果回放给模型。reasoning item 原样发回；DeepSeek 的 item id 是 UUID
// （不以 fc_ 开头），所以 function_call 只带 call_id。请求的 input 要和录制时的完全一样。
func TestSecondTurnReplaysItems(t *testing.T) {
	srv1, _ := serve(t, 200, readFile(t, "testdata/responses-tool.sse"))
	user := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读一下 go.mod 和 README.md 这两个文件"}}}
	conv := ai.Context{Tools: []ai.Tool{readFileTool}, Messages: []ai.Message{user}}
	first, _ := stream(t, srv1, conv, ai.StreamOptions{Reasoning: ai.ThinkingLow})
	calls := first.ToolCalls()
	results := []string{"module gopi\n\ngo 1.27.3\n", "# goPi\n\n用 Go 重新实现 pi coding agent，用于学习 agent 架构。\n"}
	conv.Messages = append(conv.Messages, first)
	for i, c := range calls {
		conv.Messages = append(conv.Messages, &ai.ToolResultMessage{ToolCallID: c.ID, ToolName: c.Name, Content: []ai.Content{ai.TextContent{Text: results[i]}}})
	}

	srv2, gotReq := serve(t, 200, readFile(t, "testdata/responses-tool-result.sse"))
	m, events := stream(t, srv2, conv, ai.StreamOptions{Reasoning: ai.ThinkingLow})
	checkEvents(t, events)
	if m.StopReason != ai.StopReasonStop || !strings.Contains(m.Text(), "gopi") {
		t.Fatalf("answer = %+v", m)
	}
	var req, rec map[string]any
	json.Unmarshal(gotReq(), &req)
	json.Unmarshal([]byte(readFile(t, "testdata/responses-tool-result.request.json")), &rec)
	if !reflect.DeepEqual(req["input"], rec["input"]) {
		got, _ := json.MarshalIndent(req["input"], "", " ")
		t.Fatalf("input differs from the recorded request:\n%s", got)
	}
}

// HTTP 错误变成 StopReason=error 的消息，信息以 "HTTP 401" 开头（重试和超长判断靠它）。
func TestHTTPErrorBecomesErrorMessage(t *testing.T) {
	srv, _ := serve(t, 401, readFile(t, "testdata/responses-error-401.json"))
	m, events := stream(t, srv, ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}}, ai.StreamOptions{})
	if m.StopReason != ai.StopReasonError || !strings.HasPrefix(m.ErrorMessage, "HTTP 401 authentication_error: Authentication Fails") {
		t.Fatalf("final = %+v", m)
	}
	if len(events) != 1 || events[0].Type != ai.EventError {
		t.Fatalf("events = %v", events)
	}
	if ai.IsRetryableAssistantError(m) {
		t.Fatal("401 must not be retried")
	}
}

// 输出到了上限：response.incomplete + max_output_tokens → length。没有终止事件的流是错误。
func TestIncompleteAndTruncatedStreams(t *testing.T) {
	sse := func(events ...string) string {
		var b strings.Builder
		for _, e := range events {
			var w struct{ Type string }
			json.Unmarshal([]byte(e), &w)
			b.WriteString("event: " + w.Type + "\ndata: " + e + "\n\n")
		}
		return b.String()
	}
	text := []string{
		`{"type":"response.created","response":{"id":"r1"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":0,"delta":"半句"}`,
	}
	conv := ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}}

	srv, _ := serve(t, 200, sse(append(text,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","content":[{"type":"output_text","text":"半句"}]}}`,
		`{"type":"response.incomplete","response":{"id":"r1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`)...))
	if m, _ := stream(t, srv, conv, ai.StreamOptions{}); m.StopReason != ai.StopReasonLength || m.Text() != "半句" {
		t.Fatalf("incomplete = %+v", m)
	}

	srv, _ = serve(t, 200, sse(text...))
	m, _ := stream(t, srv, conv, ai.StreamOptions{})
	if m.StopReason != ai.StopReasonError || !strings.Contains(m.ErrorMessage, "before a terminal response event") || m.Text() != "半句" {
		t.Fatalf("truncated = %+v", m)
	}
}

func TestShortHashMatchesPi(t *testing.T) {
	// 期望值用 pi 的 utils/hash.ts 的 shortHash 在 Node 里算出来。
	for in, want := range map[string]string{
		"":                                     "k4n83c7h0j2b",
		"toolu_01ABC":                          "12wqxqx1exkt8z",
		"ac1ed118-fa7d-4cdb-b49c-3a5b1817ebc0": "q3wdn5uq1j96",
		"中文😀x":                                 "1maunulw5m63h",
	} {
		if got := shortHash(in); got != want {
			t.Errorf("shortHash(%q) = %s, want %s", in, got, want)
		}
	}
}
