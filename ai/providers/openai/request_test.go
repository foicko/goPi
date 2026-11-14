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

// 会话中途从 Anthropic 换到 Responses：Anthropic 的思考（签名只有 Anthropic 认）丢掉，文本变成 message item
// （没有签名，用备用 id msg_pi_N），工具调用的 id 改成合法字符，工具结果的 call_id 跟着改，配对不断。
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

// 目标是 OpenAI 自家的 provider 时，别家的 "call_id|item_id" 保留两段：item id 换成 fc_ + 哈希
// （OpenAI 要求 function_call 的 id 以 fc_ 开头）；别的兼容端点整段变成合法字符。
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

// 同一个 provider 的另一个模型产生的工具调用不带 item id；思考关掉时推理模型发 effort: none。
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
