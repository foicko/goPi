package ai

import (
	"encoding/json"
	"strings"
	"testing"
)

var targetModel = Model{ID: "m1", API: APIAnthropicMessages, Provider: "p1"}

func assistant(model string, stop StopReason, blocks ...Content) *AssistantMessage {
	return &AssistantMessage{Content: blocks, API: APIAnthropicMessages, Provider: "p1", Model: model, StopReason: stop}
}

func user(text string) *UserMessage { return &UserMessage{Content: []Content{TextContent{Text: text}}} }

func result(id string) *ToolResultMessage {
	return &ToolResultMessage{ToolCallID: id, ToolName: "t", Content: []Content{TextContent{Text: "ok"}}}
}

func call(id string) ToolCall {
	return ToolCall{ID: id, Name: "t", Arguments: json.RawMessage(`{}`)}
}

func roles(msgs []Message) string {
	var parts []string
	for _, m := range msgs {
		parts = append(parts, m.Role())
	}
	return strings.Join(parts, ",")
}

// 出错 / 中断的 assistant 消息整条丢掉，连同它半截的工具调用（所以也不用补结果）。
func TestTransformDropsErroredAndAbortedAssistant(t *testing.T) {
	in := []Message{
		user("hi"),
		assistant("m1", StopReasonAborted, TextContent{Text: "half"}, call("a")),
		user("again"),
		assistant("m1", StopReasonError, TextContent{Text: "x"}),
	}
	out := TransformMessages(in, targetModel, nil)
	if got := roles(out); got != "user,user" {
		t.Fatalf("roles = %s", got)
	}
}

// "有调用没结果"时补一条错误结果，位置在下一条 user 消息之前；历史末尾的孤儿调用也要补。
// 这是避免下一次请求 400 的关键。
func TestTransformSynthesizesMissingToolResults(t *testing.T) {
	in := []Message{
		user("hi"),
		assistant("m1", StopReasonToolUse, call("a"), call("b")),
		result("a"),
		user("next"), // b 没有结果
	}
	out := TransformMessages(in, targetModel, nil)
	if got := roles(out); got != "user,assistant,toolResult,toolResult,user" {
		t.Fatalf("roles = %s", got)
	}
	synth := out[3].(*ToolResultMessage)
	if synth.ToolCallID != "b" || !synth.IsError || synth.Content[0].(TextContent).Text != "No result provided" {
		t.Fatalf("synthesized = %+v", synth)
	}
	// 历史末尾的孤儿调用也要补
	out = TransformMessages([]Message{user("hi"), assistant("m1", StopReasonToolUse, call("z"))}, targetModel, nil)
	if got := roles(out); got != "user,assistant,toolResult" {
		t.Fatalf("roles at end = %s", got)
	}
}

// thinking 的去留规则（见 TransformMessages 的注释），并确认输入的消息没有被原地修改。
func TestTransformThinkingRules(t *testing.T) {
	in := []Message{
		assistant("m1", StopReasonStop,
			ThinkingContent{Thinking: "signed", ThinkingSignature: "sig"},
			ThinkingContent{Thinking: "unsigned"},
			ThinkingContent{Thinking: "  "},
			ThinkingContent{Thinking: "[redacted]", ThinkingSignature: "opaque", Redacted: true},
			TextContent{Text: "answer", TextSignature: "ts"},
		),
		assistant("other-model", StopReasonStop,
			ThinkingContent{Thinking: "foreign", ThinkingSignature: "sig2"},
			TextContent{Text: "foreign answer", TextSignature: "ts2"},
		),
	}
	out := TransformMessages(in, targetModel, nil)
	same := out[0].(*AssistantMessage).Content
	if len(same) != 4 { // 空白的 thinking 被丢掉
		t.Fatalf("same-model content = %#v", same)
	}
	if same[3].(TextContent).TextSignature != "ts" {
		t.Fatalf("same-model text signature should be kept")
	}
	foreign := out[1].(*AssistantMessage).Content
	if len(foreign) != 1 || foreign[0].(TextContent).TextSignature != "" {
		t.Fatalf("foreign content = %#v", foreign)
	}
	// 原消息没有被修改
	if len(in[0].(*AssistantMessage).Content) != 5 {
		t.Fatalf("input was mutated")
	}
}

// 别的模型产生的工具调用 id 可能不符合当前 API 的格式要求（例如含有 |），
// 改写 id 时，后面对应的 toolResult 也要跟着改，否则配对就断了。
func TestTransformNormalizesForeignToolCallIDs(t *testing.T) {
	in := []Message{
		assistant("other-model", StopReasonToolUse, call("call|with|pipes")),
		result("call|with|pipes"),
	}
	norm := func(id string) string { return strings.ReplaceAll(id, "|", "_") }
	out := TransformMessages(in, targetModel, norm)
	if id := out[0].(*AssistantMessage).ToolCalls()[0].ID; id != "call_with_pipes" {
		t.Fatalf("call id = %s", id)
	}
	if id := out[1].(*ToolResultMessage).ToolCallID; id != "call_with_pipes" {
		t.Fatalf("result id = %s", id)
	}
	if roles(out) != "assistant,toolResult" {
		t.Fatalf("roles = %s (no synthetic result expected)", roles(out))
	}
}

// 不能看图的模型：用户消息和工具结果里的图片换成占位文字，连续的只留一个；原消息不变。
func TestTransformDowngradesImagesForTextOnlyModels(t *testing.T) {
	img := ImageContent{Data: "AAAA", MimeType: "image/png"}
	u := &UserMessage{Content: []Content{TextContent{Text: "look"}, img, img}}
	r := &ToolResultMessage{ToolCallID: "a", ToolName: "read", Content: []Content{img}}
	in := []Message{u, assistant("m1", StopReasonToolUse, call("a")), r}

	textOnly := targetModel
	textOnly.Input = []string{"text"}
	out := TransformMessages(in, textOnly, nil)
	gotUser := out[0].(*UserMessage).Content
	if len(gotUser) != 2 || gotUser[1].(TextContent).Text != nonVisionUserImagePlaceholder {
		t.Fatalf("user content = %#v", gotUser)
	}
	if got := out[2].(*ToolResultMessage).Content[0].(TextContent).Text; got != nonVisionToolImagePlaceholder {
		t.Fatalf("tool result = %q", got)
	}
	if len(u.Content) != 3 {
		t.Fatal("original message was modified")
	}

	vision := targetModel
	vision.Input = []string{"text", "image"}
	if out := TransformMessages(in, vision, nil); len(out[0].(*UserMessage).Content) != 3 {
		t.Fatal("images dropped for a vision model")
	}
}
