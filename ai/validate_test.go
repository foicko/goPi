package ai

import (
	"encoding/json"
	"strings"
	"testing"
)

// editTool 是一个仿照 pi 的 edit 工具写的参数 schema，覆盖了各种需要宽松转换的类型：
// integer、boolean、字符串数组、对象数组，以及 additionalProperties: false（不允许多余字段）。
var editTool = Tool{
	Name: "edit",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"path":  {"type": "string"},
			"limit": {"type": "integer", "minimum": 1},
			"dryRun": {"type": "boolean"},
			"paths": {"type": "array", "items": {"type": "string"}},
			"edits": {"type": "array", "items": {
				"type": "object",
				"properties": {"oldText": {"type": "string"}, "newText": {"type": "string"}},
				"required": ["oldText", "newText"]
			}}
		},
		"required": ["path"],
		"additionalProperties": false
	}`),
}

func validate(t *testing.T, args string) (string, error) {
	t.Helper()
	out, err := ValidateToolArguments(editTool, ToolCall{Name: "edit", Arguments: json.RawMessage(args)})
	return string(out), err
}

// 模型常见的"差不多对"的参数都应该被修正后接受。
// 期望的输出键是按字母排序的，因为 json.Marshal 序列化 map 时会排序。
func TestValidateAcceptsAndCoerces(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"already valid":            {`{"path":"a.go","limit":10}`, `{"limit":10,"path":"a.go"}`},
		"number as string":         {`{"path":"a.go","limit":"10"}`, `{"limit":10,"path":"a.go"}`},
		"boolean as string":        {`{"path":"a.go","dryRun":"true"}`, `{"dryRun":true,"path":"a.go"}`},
		"single value for array":   {`{"path":"a.go","paths":"b.go"}`, `{"path":"a.go","paths":["b.go"]}`},
		"null optional is dropped": {`{"path":"a.go","limit":null}`, `{"path":"a.go"}`},
		"number for string":        {`{"path":42}`, `{"path":"42"}`},
		"nested items coerced":     {`{"path":"a","edits":{"oldText":"x","newText":"y"}}`, `{"edits":[{"newText":"y","oldText":"x"}],"path":"a"}`},
	}
	for name, c := range cases {
		got, err := validate(t, c.in)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

// 修不好的参数要报错，而且错误信息要让模型看得懂：指出哪个路径错了，并把收到的参数打印出来。
func TestValidateRejectsWithReadableMessage(t *testing.T) {
	_, err := validate(t, `{"limit":0,"edits":[{"oldText":"x"}],"extra":1}`)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	t.Log(msg)
	for _, want := range []string{
		`Validation failed for tool "edit"`,
		"root:",    // 缺少 path、多了 extra
		"limit:",   // minimum
		"edits.0:", // 缺少 newText
		"Received arguments:",
		`"extra": 1`, // 原始参数缩进打印
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q", want)
		}
	}
}

// provider 已经发现参数不是合法 JSON（ArgumentsError）时直接报错；找不到工具时报"not found"。
func TestValidateArgumentsErrorAndUnknownTool(t *testing.T) {
	_, err := ValidateToolArguments(editTool, ToolCall{Name: "edit", ArgumentsError: "invalid JSON in tool arguments"})
	if err == nil || !strings.Contains(err.Error(), `Invalid arguments for tool "edit"`) {
		t.Fatalf("argumentsError: %v", err)
	}
	if _, _, err := ValidateToolCall([]Tool{editTool}, ToolCall{Name: "nope"}); err == nil || !strings.Contains(err.Error(), `"nope" not found`) {
		t.Fatalf("unknown tool: %v", err)
	}
	tool, args, err := ValidateToolCall([]Tool{editTool}, ToolCall{Name: "edit", Arguments: json.RawMessage(`{"path":"x"}`)})
	if err != nil || tool.Name != "edit" || string(args) != `{"path":"x"}` {
		t.Fatalf("found: %v %s %v", tool.Name, args, err)
	}
}

func TestValidateNoSchemaAndEmptyArgs(t *testing.T) {
	out, err := ValidateToolArguments(Tool{Name: "noop"}, ToolCall{Name: "noop"})
	if err != nil || string(out) != "{}" {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestFormatPointer(t *testing.T) {
	for in, want := range map[string]string{"": "root", "/edits/0/oldText": "edits.0.oldText", "/a~1b/c~0d": "a/b.c~d"} {
		if got := formatPointer(in); got != want {
			t.Errorf("formatPointer(%q) = %q, want %q", in, got, want)
		}
	}
}
