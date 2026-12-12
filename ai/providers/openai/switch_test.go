package openai_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
)

var readFile = ai.Tool{
	Name:        "read_file",
	Description: "Read a text file",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
}

func fakeEndpoint(t *testing.T, path string, check func(t *testing.T, body []byte), replies ...string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != path || len(replies) == 0 {
			http.Error(w, "unexpected request "+r.URL.Path, http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		check(t, body)
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, replies[0])
		replies = replies[1:]
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var anthropicToolID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func checkAnthropicRequest(t *testing.T, body []byte) {
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type      string `json:"type"`
				ID        string `json:"id"`
				ToolUseID string `json:"tool_use_id"`
				Signature string `json:"signature"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Errorf("anthropic request: %v", err)
		return
	}
	prevToolUses := map[string]bool{}
	for _, m := range req.Messages {
		uses := map[string]bool{}
		for _, b := range m.Content {
			switch b.Type {
			case "tool_use":
				if !anthropicToolID.MatchString(b.ID) {
					t.Errorf("anthropic: invalid tool_use id %q", b.ID)
				}
				uses[b.ID] = true
			case "tool_result":
				if !prevToolUses[b.ToolUseID] {
					t.Errorf("anthropic: tool_result %q has no tool_use in the previous message", b.ToolUseID)
				}
			case "thinking":
				if b.Signature == "" || strings.HasPrefix(b.Signature, "{") {
					t.Errorf("anthropic: thinking with a foreign or missing signature %q", b.Signature)
				}
			}
		}
		prevToolUses = uses
	}
}

func checkResponsesRequest(t *testing.T, body []byte) {
	var req struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Errorf("responses request: %v", err)
		return
	}
	calls := map[string]bool{}
	for _, it := range req.Input {
		switch it["type"] {
		case "function_call":
			id, _ := it["call_id"].(string)
			if id == "" || strings.Contains(id, "|") {
				t.Errorf("responses: bad call_id %q", id)
			}
			if itemID, ok := it["id"].(string); ok && !strings.HasPrefix(itemID, "fc_") {
				t.Errorf("responses: function_call id %q must start with fc_", itemID)
			}
			calls[id] = true
		case "function_call_output":
			if id, _ := it["call_id"].(string); !calls[id] {
				t.Errorf("responses: function_call_output %q has no function_call", id)
			}
		case "reasoning":
			if _, ok := it["encrypted_content"]; !ok {
				t.Errorf("responses: reasoning item without encrypted_content: %v", it)
			}
		}
	}
}

func run(t *testing.T, p ai.Provider, m ai.Model, conv *ai.Context) *ai.AssistantMessage {
	t.Helper()
	s := p.Stream(context.Background(), m, *conv, ai.StreamOptions{Reasoning: ai.ThinkingLow})
	for range s.All() {
	}
	msg := s.Result()
	if msg.StopReason == ai.StopReasonError || msg.StopReason == ai.StopReasonAborted {
		t.Fatalf("%s: %s", m.API, msg.ErrorMessage)
	}
	conv.Messages = append(conv.Messages, msg)
	for _, c := range msg.ToolCalls() {
		conv.Messages = append(conv.Messages, &ai.ToolResultMessage{ToolCallID: c.ID, ToolName: c.Name, Content: []ai.Content{ai.TextContent{Text: "module gopi"}}})
	}
	return msg
}

func TestSwitchProtocolsMidConversation(t *testing.T) {
	anthSrv := fakeEndpoint(t, "/v1/messages", checkAnthropicRequest,
		fixture(t, "../anthropic/testdata/tool.sse"), fixture(t, "../anthropic/testdata/text.sse"))
	respSrv := fakeEndpoint(t, "/responses", checkResponsesRequest, fixture(t, "testdata/responses-tool.sse"))

	anthModel := ai.Model{ID: "deepseek-flash", API: ai.APIAnthropicMessages, Provider: "deepseek", BaseURL: anthSrv.URL, Reasoning: true, MaxTokens: 2048}
	respModel := ai.Model{ID: "deepseek-flash", API: ai.APIOpenAIResponses, Provider: "deepseek", BaseURL: respSrv.URL, Reasoning: true, MaxTokens: 2048}
	providers := ai.Registry{
		ai.APIAnthropicMessages: &anthropic.Client{APIKey: "k"},
		ai.APIOpenAIResponses:   &openai.Client{APIKey: "test-key"},
	}

	conv := &ai.Context{SystemPrompt: "Use read_file.", Tools: []ai.Tool{readFile},
		Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读一下 go.mod"}}}}}
	if m := run(t, providers, anthModel, conv); len(m.ToolCalls()) == 0 {
		t.Fatal("anthropic turn made no tool calls")
	}
	conv.Messages = append(conv.Messages, &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "再读 README.md"}}})
	if m := run(t, providers, respModel, conv); len(m.ToolCalls()) == 0 || !strings.Contains(m.ToolCalls()[0].ID, "|") {
		t.Fatalf("responses turn: %+v", m)
	}
	if m := run(t, providers, anthModel, conv); m.StopReason != ai.StopReasonStop || m.Text() == "" {
		t.Fatalf("back on anthropic: %+v", m)
	}
}
