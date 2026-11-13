package ai

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// sampleMessages 按 study/00-overview/message-types.md 里的结构手写的几条消息。
func sampleMessages() []Message {
	return []Message{
		&UserMessage{
			Content: []Content{
				TextContent{Text: "读一下 go.mod"},
				ImageContent{Data: "iVBORw0KGgo=", MimeType: "image/png"},
			},
			Timestamp: 1794582000000,
		},
		&AssistantMessage{
			Content: []Content{
				ThinkingContent{Thinking: "需要读文件", ThinkingSignature: "sig-123"},
				ThinkingContent{Thinking: "[Reasoning redacted]", ThinkingSignature: "opaque", Redacted: true},
				TextContent{Text: "好的，我来读。"},
				ToolCall{ID: "toolu_01", Name: "read_file", Arguments: json.RawMessage(`{"path":"go.mod"}`)},
				ToolCall{ID: "toolu_02", Name: "read_file", Arguments: json.RawMessage(`{}`), ArgumentsError: "unexpected end of JSON input"},
			},
			API:        APIAnthropicMessages,
			Provider:   "anthropic",
			Model:      "claude-opus-5-5",
			ResponseID: "msg_01",
			Usage: Usage{
				Input: 36, Output: 105, CacheRead: 10, CacheWrite: 5, Reasoning: 69, TotalTokens: 156,
			},
			StopReason: StopReasonToolUse,
			Timestamp:  1794582001000,
		},
		&ToolResultMessage{
			ToolCallID: "toolu_01",
			ToolName:   "read_file",
			Content:    []Content{TextContent{Text: "module gopi\n"}},
			Details:    json.RawMessage(`{"bytes":12}`),
			Timestamp:  1794582002000,
		},
		&ToolResultMessage{
			ToolCallID: "toolu_02",
			ToolName:   "read_file",
			Content:    []Content{TextContent{Text: "Invalid arguments"}},
			IsError:    true,
			Timestamp:  1794582002001,
		},
		&AssistantMessage{
			Content:      []Content{TextContent{Text: "部分回"}},
			API:          APIAnthropicMessages,
			Provider:     "anthropic",
			Model:        "claude-opus-5-5",
			StopReason:   StopReasonAborted,
			ErrorMessage: "Request was aborted",
			Timestamp:    1794582003000,
		},
	}
}

func TestMessageJSONRoundTrip(t *testing.T) {
	for _, want := range sampleMessages() {
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatalf("marshal %T: %v", want, err)
		}
		got, err := DecodeMessage(data)
		if err != nil {
			t.Fatalf("decode %s: %v", data, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("round trip mismatch\n json: %s\n got:  %#v\n want: %#v", data, got, want)
		}
	}
}

func TestMarshalAddsTypeAndRole(t *testing.T) {
	data, err := json.Marshal(sampleMessages()[1])
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		`"role":"assistant"`,
		`"type":"thinking"`,
		`"thinkingSignature":"sig-123"`,
		`"type":"text"`,
		`"type":"toolCall"`,
		`"arguments":{"path":"go.mod"}`, // 参数是对象，不是字符串
		`"stopReason":"toolUse"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestUserContentStringShorthand(t *testing.T) {
	m, err := DecodeMessage([]byte(`{"role":"user","content":"你好","timestamp":1}`))
	if err != nil {
		t.Fatal(err)
	}
	want := &UserMessage{Content: []Content{TextContent{Text: "你好"}}, Timestamp: 1}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("got %#v", m)
	}
}

func TestToolCallMissingArgumentsBecomesEmptyObject(t *testing.T) {
	m, err := DecodeMessage([]byte(`{"role":"assistant","content":[{"type":"toolCall","id":"a","name":"x"}],"stopReason":"toolUse"}`))
	if err != nil {
		t.Fatal(err)
	}
	tc := m.(*AssistantMessage).ToolCalls()[0]
	if string(tc.Arguments) != "{}" {
		t.Fatalf("arguments = %s", tc.Arguments)
	}
}

func TestDecodeErrors(t *testing.T) {
	cases := map[string]string{
		"unknown block type": `{"role":"assistant","content":[{"type":"video"}]}`,
		"unknown role":       `{"role":"system","content":"x"}`,
		"toolCall in user":   `{"role":"user","content":[{"type":"toolCall","id":"a","name":"x","arguments":{}}]}`,
		"thinking in result": `{"role":"toolResult","toolCallId":"a","content":[{"type":"thinking","thinking":"x"}]}`,
		"not json":           `{`,
	}
	for name, in := range cases {
		if _, err := DecodeMessage([]byte(in)); err == nil {
			t.Errorf("%s: expected error", name)
		} else {
			t.Logf("%s: %v", name, err)
		}
	}
}

func TestAssistantHelpers(t *testing.T) {
	m := sampleMessages()[1].(*AssistantMessage)
	if got := m.Text(); got != "好的，我来读。" {
		t.Errorf("Text() = %q", got)
	}
	if n := len(m.ToolCalls()); n != 2 {
		t.Errorf("ToolCalls() len = %d", n)
	}
}
