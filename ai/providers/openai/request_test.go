package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"gopi/ai"
)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHistoryFromAnthropic(t *testing.T) {
	anth := &ai.AssistantMessage{
		API: ai.APIAnthropicMessages, Provider: "anthropic", Model: "claude-opus-5-5", StopReason: ai.StopReasonToolUse,
		Content: []ai.Content{
			ai.ThinkingContent{Thinking: "想一想", ThinkingSignature: "EqQBCkYI..."},
			ai.TextContent{Text: "我来读一下。"},
			ai.ToolCall{ID: "toolu_01ABC", Name: "read_file", Arguments: json.RawMessage(`{"path": "go.mod"}`)},
		},
	}
	conv := ai.Context{
		SystemPrompt: "be brief",
		Tools:        []ai.Tool{readFileTool},
		Messages: []ai.Message{
			&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读 go.mod"}}},
			anth,
			&ai.ToolResultMessage{ToolCallID: "toolu_01ABC", ToolName: "read_file", Content: []ai.Content{ai.TextContent{Text: "module gopi"}}},
			&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "继续"}}},
		},
	}
	got := mustJSON(t, buildRequest(testModel, conv, ai.StreamOptions{Reasoning: ai.ThinkingHigh}).Input)
	want := `[{"role":"developer","content":"be brief"},` +
		`{"role":"user","content":[{"type":"input_text","text":"读 go.mod"}]},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"我来读一下。","annotations":[]}],"status":"completed","id":"msg_pi_1"},` +
		`{"type":"function_call","call_id":"toolu_01ABC","name":"read_file","arguments":"{\"path\":\"go.mod\"}"},` +
		`{"type":"function_call_output","call_id":"toolu_01ABC","output":"module gopi"},` +
		`{"role":"user","content":[{"type":"input_text","text":"继续"}]}]`
	if got != want {
		t.Fatalf("input\n got %s\nwant %s", got, want)
	}
}

func TestNormalizeToolCallID(t *testing.T) {
	openai := ai.Model{ID: "gpt-6", API: ai.APIOpenAIResponses, Provider: "openai"}
	cases := []struct {
		model    ai.Model
		in, want string
	}{
		{openai, "call_00_x|ac1ed118-fa7d", "call_00_x|fc_" + shortHash("ac1ed118-fa7d")},
		{openai, "call_1|fc_abc", "call_1|fc_abc"},
		{openai, "toolu_01.ABC", "toolu_01_ABC"},
		{testModel, "call_00_x|ac1ed118-fa7d", "call_00_x_ac1ed118-fa7d"},
		{testModel, strings.Repeat("a", 70) + "!", strings.Repeat("a", 64)},
	}
	for _, c := range cases {
		if got := normalizeToolCallID(c.model)(c.in); got != c.want {
			t.Errorf("%s: normalize(%q) = %q, want %q", c.model.Provider, c.in, got, c.want)
		}
	}
}

func TestDifferentModelAndThinkingOff(t *testing.T) {
	other := &ai.AssistantMessage{
		API: ai.APIOpenAIResponses, Provider: "openai", Model: "gpt-5", StopReason: ai.StopReasonToolUse,
		Content: []ai.Content{ai.ToolCall{ID: "call_1|fc_abc", Name: "read_file", Arguments: json.RawMessage(`{}`)}},
	}
	model := ai.Model{ID: "gpt-6", API: ai.APIOpenAIResponses, Provider: "openai", Reasoning: true}
	conv := ai.Context{Messages: []ai.Message{
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "x"}}}, other,
		&ai.ToolResultMessage{ToolCallID: "call_1|fc_abc", ToolName: "read_file", Content: []ai.Content{ai.TextContent{Text: ""}}},
	}}
	req := buildRequest(model, conv, ai.StreamOptions{})
	got := mustJSON(t, req.Input[1:])
	want := `[{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":"(no tool output)"}]`
	if got != want {
		t.Fatalf("input\n got %s\nwant %s", got, want)
	}
	if req.Reasoning == nil || req.Reasoning.Effort != "none" || req.Include != nil {
		t.Fatalf("reasoning = %+v include = %v", req.Reasoning, req.Include)
	}
}

func TestTextSignatureRoundTrip(t *testing.T) {
	sig := encodeTextSignature("msg_1", "final_answer")
	if id, phase := parseTextSignature(sig); id != "msg_1" || phase != "final_answer" {
		t.Fatalf("parse(%s) = %s %s", sig, id, phase)
	}
	if id, phase := parseTextSignature("legacy_id"); id != "legacy_id" || phase != "" {
		t.Fatalf("legacy = %s %s", id, phase)
	}
}

func TestPromptCacheKeyAndReasoningNoneOmission(t *testing.T) {
	o3 := ai.Model{ID: "o3-mini", API: ai.APIOpenAIResponses, Provider: "openai", Reasoning: true}
	req := buildRequest(o3, ai.Context{}, ai.StreamOptions{SessionID: "sess_123"})
	if req.PromptCacheKey != "sess_123" {
		t.Fatalf("prompt_cache_key = %q, want sess_123", req.PromptCacheKey)
	}
	if req.Reasoning != nil {
		t.Fatalf("o3-mini with ThinkingOff should omit reasoning, got %+v", req.Reasoning)
	}
}
