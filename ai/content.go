package ai

import (
	"encoding/json"
	"fmt"
)

// Content 是内容块的封闭接口：只有本包里的四种块能实现它（isContent 未导出）。
// 对应 pi 的 TextContent | ThinkingContent | ImageContent | ToolCall 联合类型（study/01-ai-types/types.ts）。
//
// 遍历时用 type switch，每个分支里得到具体类型：
//
//	switch c := block.(type) {
//	case TextContent:     ...
//	case ThinkingContent: ...
//	case ToolCall:        ...
//	}
//
// 内容块都是值类型；消息（Message）是指针类型。
type Content interface {
	isContent()
}

// TextContent 是一段文本。TextSignature 是 provider 特有的元数据，当作不透明值原样保存。
type TextContent struct {
	Text          string `json:"text"`
	TextSignature string `json:"textSignature,omitempty"`
}

// ThinkingContent 是模型的思考过程。
// ThinkingSignature 必须原样保存、原样回传：Anthropic 用它校验 thinking 块没有被改过；
// Responses 协议里它存的是整个 reasoning item 的 JSON。
// Redacted 为 true 时，Thinking 只是占位文字，加密的内容在 ThinkingSignature 里。
type ThinkingContent struct {
	Thinking          string `json:"thinking"`
	ThinkingSignature string `json:"thinkingSignature,omitempty"`
	Redacted          bool   `json:"redacted,omitempty"`
}

// ImageContent 是一张 base64 编码的图片。
type ImageContent struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// ToolCall 是模型发起的一次工具调用。
//
// Arguments 保存模型给出的 JSON 对象原文（json.RawMessage），而不是 map[string]any：
//   - 阶段 2 的工具可以直接 json.Unmarshal 进自己的参数结构体；
//   - 回放给 Anthropic 时作为 input 对象原样嵌入，不会被改写；
//   - Inspector 显示的就是模型实际给出的内容。
//
// 参数不是合法 JSON 时（例如输出被 max_tokens 截断），Arguments 为 {}，
// ArgumentsError 写明原因和收到的原文，由工具校验阶段报告给模型（对应 pi 的 argumentsError）。
type ToolCall struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Arguments      json.RawMessage `json:"arguments"`
	ArgumentsError string          `json:"argumentsError,omitempty"`
}

func (TextContent) isContent()     {}
func (ThinkingContent) isContent() {}
func (ImageContent) isContent()    {}
func (ToolCall) isContent()        {}

// 内容块在 JSON 里靠 "type" 字段区分。Go 的结构体没有这个字段，
// 所以每种块自己实现 MarshalJSON，把 type 加回去。
// 这里用"本地类型别名 + 匿名嵌入"的写法：plain 没有 MarshalJSON 方法，避免无限递归；
// 嵌入的字段会被 encoding/json 展开到同一层。

func (c TextContent) MarshalJSON() ([]byte, error) {
	type plain TextContent
	return json.Marshal(struct {
		Type string `json:"type"`
		plain
	}{"text", plain(c)})
}

func (c ThinkingContent) MarshalJSON() ([]byte, error) {
	type plain ThinkingContent
	return json.Marshal(struct {
		Type string `json:"type"`
		plain
	}{"thinking", plain(c)})
}

func (c ImageContent) MarshalJSON() ([]byte, error) {
	type plain ImageContent
	return json.Marshal(struct {
		Type string `json:"type"`
		plain
	}{"image", plain(c)})
}

func (c ToolCall) MarshalJSON() ([]byte, error) {
	type plain ToolCall
	p := plain(c)
	if len(p.Arguments) == 0 {
		p.Arguments = json.RawMessage("{}")
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		plain
	}{"toolCall", p})
}

// decodeContent 先只读出 type 字段，再把同一段 JSON 解进对应的具体类型。
// 加新的块类型时：定义结构体 + isContent + MarshalJSON，再在这里加一个 case。
// 未知的 type 返回错误，不静默丢弃。
func decodeContent(raw json.RawMessage) (Content, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("decode content block: %w", err)
	}
	switch head.Type {
	case "text":
		var c TextContent
		err := json.Unmarshal(raw, &c)
		return c, err
	case "thinking":
		var c ThinkingContent
		err := json.Unmarshal(raw, &c)
		return c, err
	case "image":
		var c ImageContent
		err := json.Unmarshal(raw, &c)
		return c, err
	case "toolCall":
		var c ToolCall
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		if len(c.Arguments) == 0 || string(c.Arguments) == "null" {
			c.Arguments = json.RawMessage("{}")
		}
		return c, nil
	default:
		return nil, fmt.Errorf("unknown content block type %q", head.Type)
	}
}

// decodeContentList 解码一组内容块，并检查每一块都在 allowed 允许的类型里
// （例如 user 消息只能有 text 和 image）。
func decodeContentList(raws []json.RawMessage, owner string, allowed func(Content) bool) ([]Content, error) {
	out := make([]Content, 0, len(raws))
	for i, raw := range raws {
		c, err := decodeContent(raw)
		if err != nil {
			return nil, fmt.Errorf("%s content[%d]: %w", owner, i, err)
		}
		if !allowed(c) {
			return nil, fmt.Errorf("%s content[%d]: block type %T is not allowed here", owner, i, c)
		}
		out = append(out, c)
	}
	return out, nil
}

func isTextOrImage(c Content) bool {
	switch c.(type) {
	case TextContent, ImageContent:
		return true
	}
	return false
}

func isAssistantBlock(c Content) bool {
	switch c.(type) {
	case TextContent, ThinkingContent, ToolCall:
		return true
	}
	return false
}
