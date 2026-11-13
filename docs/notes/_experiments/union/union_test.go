package union

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Content 是"封闭"接口：未导出的方法让包外无法实现它。
type Content interface{ isContent() }

type TextContent struct {
	Text string `json:"text"`
}
type ThinkingContent struct {
	Thinking  string `json:"thinking"`
	Signature string `json:"thinkingSignature,omitempty"`
}
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (TextContent) isContent()     {}
func (ThinkingContent) isContent() {}
func (ToolCall) isContent()        {}

// decodeContent：先只读 type 字段，再按 type 解到具体类型。加新块类型只改这里 + 定义类型。
func decodeContent(raw json.RawMessage) (Content, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, err
	}
	switch head.Type {
	case "text":
		var c TextContent
		return c, json.Unmarshal(raw, &c)
	case "thinking":
		var c ThinkingContent
		return c, json.Unmarshal(raw, &c)
	case "toolCall":
		var c ToolCall
		return c, json.Unmarshal(raw, &c)
	}
	return nil, fmt.Errorf("unknown content type %q", head.Type)
}

type AssistantMessage struct {
	Content []Content
}

func (m *AssistantMessage) UnmarshalJSON(b []byte) error {
	var wire struct {
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	m.Content = m.Content[:0]
	for _, raw := range wire.Content {
		c, err := decodeContent(raw)
		if err != nil {
			return err
		}
		m.Content = append(m.Content, c)
	}
	return nil
}

func TestDecodeAndWalk(t *testing.T) {
	in := `{"role":"assistant","content":[
	  {"type":"thinking","thinking":"先读文件","thinkingSignature":"sig"},
	  {"type":"text","text":"好的"},
	  {"type":"toolCall","id":"call_1","name":"read_file","arguments":{"path":"go.mod"}}]}`
	var m AssistantMessage
	if err := json.Unmarshal([]byte(in), &m); err != nil {
		t.Fatal(err)
	}
	for _, c := range m.Content {
		switch c := c.(type) { // type switch 后 c 就是具体类型，等价于 TS 的类型收窄
		case ThinkingContent:
			t.Logf("thinking %q sig=%q", c.Thinking, c.Signature)
		case TextContent:
			t.Logf("text %q", c.Text)
		case ToolCall:
			t.Logf("toolCall %s(%s)", c.Name, c.Arguments)
		default:
			t.Fatalf("未处理的块类型 %T", c) // 编译器不会提醒漏掉的 case，只能靠 default + linter
		}
	}
	err := json.Unmarshal([]byte(`{"content":[{"type":"video"}]}`), &m)
	t.Logf("未知类型: %v", err)
	if err == nil {
		t.Fatal("unknown type must fail")
	}
}
