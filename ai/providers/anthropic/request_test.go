package anthropic

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"

	"gopi/ai"
)

var update = flag.Bool("update", false, "rewrite golden files")

var testModel = ai.Model{
	ID:        "claude-opus-5-5",
	API:       ai.APIAnthropicMessages,
	Provider:  "anthropic",
	BaseURL:   "https://api.anthropic.com",
	Reasoning: true,
	MaxTokens: 4096,
}

var readFileTool = ai.Tool{
	Name:        "read_file",
	Description: "Read a text file",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
}

func goldenContext() ai.Context {
	return ai.Context{
		SystemPrompt: "You are a coding agent.",
		Tools:        []ai.Tool{readFileTool},
		Messages: []ai.Message{
			&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "读一下 go.mod 和 README.md"}}},
			&ai.AssistantMessage{
				API: ai.APIAnthropicMessages, Provider: "anthropic", Model: "claude-opus-5-5",
				StopReason: ai.StopReasonToolUse,
				Content: []ai.Content{
					ai.ThinkingContent{Thinking: "两个文件都要读。", ThinkingSignature: "EqQBCkYIBxgCKkA="},
					ai.TextContent{Text: "我来读这两个文件。"},
					ai.ToolCall{ID: "toolu_01", Name: "read_file", Arguments: json.RawMessage(`{"path":"go.mod"}`)},
					ai.ToolCall{ID: "toolu_02", Name: "read_file", Arguments: json.RawMessage(`{"path":"README.md"}`)},
				},
			},
			&ai.ToolResultMessage{ToolCallID: "toolu_01", ToolName: "read_file", Content: []ai.Content{ai.TextContent{Text: "module gopi\n"}}},
			&ai.ToolResultMessage{ToolCallID: "toolu_02", ToolName: "read_file", Content: []ai.Content{ai.TextContent{Text: "no such file"}}, IsError: true},
		},
	}
}

func TestBuildRequestGolden(t *testing.T) {
	req := buildRequest(testModel, goldenContext(), ai.StreamOptions{Reasoning: ai.ThinkingMedium})
	got, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	const golden = "testdata/request.golden.json"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run: go test ./ai/providers/anthropic -run Golden -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("request differs from %s\n--- got ---\n%s", golden, got)
	}

	if len(req.Messages) != 3 {
		t.Fatalf("want 3 messages (user, assistant, merged tool results), got %d", len(req.Messages))
	}
	results := req.Messages[2]
	if results.Role != "user" || len(results.Content) != 2 {
		t.Fatalf("two tool_results should be merged into one user message: %+v", results)
	}
	th, ok := req.Messages[1].Content[0].(*thinkingBlock)
	if !ok || th.Signature != "EqQBCkYIBxgCKkA=" || th.Thinking != "两个文件都要读。" {
		t.Fatalf("thinking block must be replayed verbatim: %#v", req.Messages[1].Content[0])
	}
	if s := string(req.Messages[1].Content[2].(*toolUseBlock).Input); s != `{"path":"go.mod"}` {
		t.Fatalf("tool_use input must be an object: %s", s)
	}
}

func TestBuildRequestAbortedAssistantIsDropped(t *testing.T) {
	c := ai.Context{Messages: []ai.Message{
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}},
		&ai.AssistantMessage{
			API: ai.APIAnthropicMessages, Provider: "anthropic", Model: "claude-opus-5-5",
			StopReason: ai.StopReasonAborted,
			Content: []ai.Content{
				ai.ThinkingContent{Thinking: "half a thought"},
				ai.ToolCall{ID: "toolu_x", Name: "read_file", Arguments: json.RawMessage(`{"pa`)},
			},
		},
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "continue"}}},
	}}
	req := buildRequest(testModel, c, ai.StreamOptions{})
	data, _ := json.Marshal(req.Messages)
	if strings.Contains(string(data), "toolu_x") || strings.Contains(string(data), "half a thought") {
		t.Fatalf("aborted assistant message must not be replayed: %s", data)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("messages = %s", data)
	}
}

func TestConvertUnsignedThinkingBecomesText(t *testing.T) {
	msgs := convertMessages([]ai.Message{&ai.AssistantMessage{Content: []ai.Content{
		ai.ThinkingContent{Thinking: "no signature"},
		ai.ThinkingContent{Thinking: "[redacted]", ThinkingSignature: "opaque", Redacted: true},
		ai.TextContent{Text: "   "},
	}}})
	data, _ := json.Marshal(msgs)
	want := `[{"role":"assistant","content":[{"type":"text","text":"no signature"},{"type":"redacted_thinking","data":"opaque"}]}]`
	if string(data) != want {
		t.Fatalf("got  %s\nwant %s", data, want)
	}
}

func TestBuildRequestThinkingOptions(t *testing.T) {
	c := ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}}
	if r := buildRequest(testModel, c, ai.StreamOptions{}); r.Thinking != nil || r.OutputConfig != nil {
		t.Fatalf("thinking should be omitted when not requested")
	}
	if r := buildRequest(testModel, c, ai.StreamOptions{Reasoning: ai.ThinkingOff}); r.Thinking != nil {
		t.Fatalf("thinking should be omitted for off")
	}
	noReasoning := testModel
	noReasoning.Reasoning = false
	if r := buildRequest(noReasoning, c, ai.StreamOptions{Reasoning: ai.ThinkingHigh}); r.Thinking != nil {
		t.Fatalf("thinking should be omitted for models without reasoning")
	}
	r := buildRequest(testModel, c, ai.StreamOptions{Reasoning: ai.ThinkingXHigh, MaxTokens: 100})
	if r.Thinking == nil || r.Thinking.Type != "adaptive" || r.OutputConfig.Effort != "xhigh" || r.MaxTokens != 100 {
		t.Fatalf("got thinking=%+v output=%+v max=%d", r.Thinking, r.OutputConfig, r.MaxTokens)
	}
}

func TestNormalizeToolCallID(t *testing.T) {
	long := strings.Repeat("a", 80)
	cases := map[string]string{
		"toolu_01":                "toolu_01",
		"call_00|fc_123":          "call_00_fc_123",
		"a.b/c":                   "a_b_c",
		long:                      long[:64],
		"call_00_PDNGh5h81sG2arq": "call_00_PDNGh5h81sG2arq",
	}
	for in, want := range cases {
		if got := normalizeToolCallID(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHistoryFromOpenAIResponses(t *testing.T) {
	resp := &ai.AssistantMessage{
		API: ai.APIOpenAIResponses, Provider: "deepseek", Model: "deepseek-flash", StopReason: ai.StopReasonToolUse,
		Content: []ai.Content{
			ai.ThinkingContent{Thinking: "reasoning", ThinkingSignature: `{"type":"reasoning","id":"rs_1","encrypted_content":"x"}`},
			ai.TextContent{Text: "reading", TextSignature: `{"v":1,"id":"msg_1"}`},
			ai.ToolCall{ID: "call_00_PD|ac1ed118-fa7d", Name: "read_file", Arguments: json.RawMessage(`{"path":"go.mod"}`)},
		},
	}
	c := ai.Context{Messages: []ai.Message{
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "read go.mod"}}},
		resp,
		&ai.ToolResultMessage{ToolCallID: "call_00_PD|ac1ed118-fa7d", ToolName: "read_file", Content: []ai.Content{ai.TextContent{Text: "module gopi"}}},
	}}
	data, _ := json.Marshal(buildRequest(testModel, c, ai.StreamOptions{}).Messages)
	got := string(data)
	if strings.Contains(got, "reasoning") || strings.Contains(got, "msg_1") || strings.Contains(got, "|") {
		t.Fatalf("foreign reasoning / signatures leaked: %s", got)
	}
	if strings.Count(got, `"call_00_PD_ac1ed118-fa7d"`) != 2 {
		t.Fatalf("tool_use and tool_result ids should both be normalized: %s", got)
	}
}

func TestBuildRequestImageBudget(t *testing.T) {
	image := ai.ImageContent{MimeType: "image/png", Data: strings.Repeat("A", 2<<20)}
	msgs := []ai.Message{
		&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "inspect"}}},
		&ai.AssistantMessage{
			API: ai.APIAnthropicMessages, Provider: "anthropic", Model: testModel.ID, StopReason: ai.StopReasonToolUse,
			Content: []ai.Content{ai.ToolCall{ID: "toolu_1", Name: "read", Arguments: json.RawMessage(`{"path":"1.png"}`)}},
		},
		&ai.ToolResultMessage{ToolCallID: "toolu_1", ToolName: "read", Content: []ai.Content{ai.TextContent{Text: "Read image"}, image}},
	}
	for range 9 {
		msgs = append(msgs, &ai.UserMessage{Content: []ai.Content{image}})
	}
	req := buildRequest(testModel, ai.Context{Messages: msgs}, ai.StreamOptions{})
	tr := req.Messages[2].Content[0].(*toolResultBlock)
	if len(tr.Content) != 2 {
		t.Fatalf("expected text + omitted image placeholder, got %d blocks", len(tr.Content))
	}
	tb, ok := tr.Content[1].(*textBlock)
	if !ok || !strings.Contains(tb.Text, "image budget") {
		t.Fatalf("oldest tool image was not replaced: %#v", tr.Content[1])
	}
	last := req.Messages[len(req.Messages)-1].Content[0]
	if _, ok := last.(*imageBlock); !ok {
		t.Fatalf("newest image was dropped: %#v", last)
	}
}
