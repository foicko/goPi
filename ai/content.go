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

// 这四个空方法就是"封闭"的全部机制：isContent 首字母小写，只有 ai 包内的类型能实现它，
// 所以别的包无法往 Content 里塞自己的类型，type switch 列出这四种就一定覆盖全了。
// TypeScript 里靠联合类型 + type 字段做到的事，Go 里靠"未导出方法的接口"做到。
func (TextContent) isContent()     {}
func (ThinkingContent) isContent() {}
func (ImageContent) isContent()    {}
func (ToolCall) isContent()        {}

// 内容块在 JSON 里靠 "type" 字段区分。Go 的结构体没有这个字段，
// 所以每种块自己实现 MarshalJSON，把 type 加回去。
// 这里用"本地类型别名 + 匿名嵌入"的写法：plain 没有 MarshalJSON 方法，避免无限递归；
// 嵌入的字段会被 encoding/json 展开到同一层。
//
// 接收者用值（c TextContent）而不是指针：值方法同时属于 T 和 *T 的方法集，
// 于是不管 []Content 里放的是值还是指针，序列化时都会走到这里。
// 例如 TextContent{Text: "hi"} 序列化为 {"type":"text","text":"hi"}。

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
	// nil 的 RawMessage 会被序列化成 null，长度为 0 但非 nil 的则会让 json.Marshal 报错；
	// 而回放给模型时 input 必须是对象。所以没有参数时统一写成 {}。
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
	// 第一遍：只关心 type。结构体里没声明的字段，encoding/json 会直接忽略，所以这一步很便宜。
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("decode content block: %w", err)
	}
	// 第二遍：知道了具体类型，再把同一段 JSON 完整解一次。
	// 注意解出来的是值（c），不是 &c：和"内容块一律用值"的约定保持一致。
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
		// 缺少 arguments 字段时 RawMessage 为空；字段写成 null 时 RawMessage 是字面量 "null"。
		// 两种都规范成 {}，后面的代码就不用到处判断了。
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

// 下面两个函数是 decodeContentList 的 allowed 参数，对应各角色允许出现的块：
// user 和 toolResult 只能有文本和图片；assistant 可以有文本、思考和工具调用，但不能有图片。
// 在解码时就拦住不合法的组合，比等到发请求时被 API 拒绝更容易定位问题。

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
