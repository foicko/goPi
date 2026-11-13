package anthropic

import (
	"encoding/json"
	"regexp"
	"strings"

	"gopi/ai"
)

// 默认的最大输出 token 数（StreamOptions.MaxTokens 和 Model.MaxTokens 都为 0 时使用）。
const defaultMaxTokens = 16384

// ---- 线上格式：只定义 goPi 用到的字段 ----

type request struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	Stream       bool          `json:"stream"`
	System       []*textBlock  `json:"system,omitempty"`
	Messages     []message     `json:"messages"`
	Tools        []tool        `json:"tools,omitempty"`
	Thinking     *thinking     `json:"thinking,omitempty"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
}

type message struct {
	Role    string `json:"role"` // "user" 或 "assistant"
	Content []any  `json:"content"`
}

type cacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

var ephemeral = &cacheControl{Type: "ephemeral"}

type textBlock struct {
	Type         string        `json:"type"` // "text"
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type imageBlock struct {
	Type         string        `json:"type"` // "image"
	Source       imageSource   `json:"source"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type imageSource struct {
	Type      string `json:"type"` // "base64"
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type thinkingBlock struct {
	Type      string `json:"type"` // "thinking"
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
}

type redactedThinkingBlock struct {
	Type string `json:"type"` // "redacted_thinking"
	Data string `json:"data"`
}

type toolUseBlock struct {
	Type  string          `json:"type"` // "tool_use"
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"` // 对象，不是字符串
}

type toolResultBlock struct {
	Type         string        `json:"type"` // "tool_result"
	ToolUseID    string        `json:"tool_use_id"`
	Content      []any         `json:"content"`
	IsError      bool          `json:"is_error,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	// 让工具参数一小段一小段地流式到达，而不是服务端缓冲完再一次性发来。
	// 代价是参数可能被截断，所以 content_block_stop 时要严格解析（见 stream.go 的 parseArguments）。
	EagerInputStreaming bool `json:"eager_input_streaming,omitempty"`
}

type thinking struct {
	Type    string `json:"type"`              // "adaptive"
	Display string `json:"display,omitempty"` // "summarized"：返回思考摘要；不设时思考文本为空
}

type outputConfig struct {
	Effort string `json:"effort"` // low / medium / high / xhigh / max
}

// cacheable 是可以打 cache_control 的块（text、image、tool_result）。
type cacheable interface{ setCacheControl(*cacheControl) }

func (b *textBlock) setCacheControl(c *cacheControl)       { b.CacheControl = c }
func (b *imageBlock) setCacheControl(c *cacheControl)      { b.CacheControl = c }
func (b *toolResultBlock) setCacheControl(c *cacheControl) { b.CacheControl = c }

// buildRequest 把统一的上下文转换成 Anthropic 的请求体，对应 pi 的 buildParams。
func buildRequest(model ai.Model, c ai.Context, opts ai.StreamOptions) *request {
	req := &request{
		Model:     model.ID,
		MaxTokens: firstPositive(opts.MaxTokens, model.MaxTokens, defaultMaxTokens),
		Stream:    true,
		Messages:  convertMessages(ai.TransformMessages(c.Messages, model, normalizeToolCallID)),
	}

	// system prompt 不是消息，是顶层的 system 字段；打上缓存标记，之后每轮都能命中。
	if c.SystemPrompt != "" {
		req.System = []*textBlock{{Type: "text", Text: c.SystemPrompt, CacheControl: ephemeral}}
	}

	for _, t := range c.Tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		req.Tools = append(req.Tools, tool{Name: t.Name, Description: t.Description, InputSchema: schema, EagerInputStreaming: true})
	}

	// 思考：新模型用 adaptive + effort（不能再用 budget_tokens）。
	// 不开启时干脆不写 thinking 字段，由模型决定（Claude Opus 5.5 总是会思考）。
	if model.Reasoning && opts.Reasoning != "" && opts.Reasoning != ai.ThinkingOff {
		req.Thinking = &thinking{Type: "adaptive", Display: "summarized"}
		req.OutputConfig = &outputConfig{Effort: string(opts.Reasoning)}
	}
	return req
}

// convertMessages 把（已经 TransformMessages 清洗过的）消息转换成 Anthropic 的 messages 数组，
// 对应 pi 的 convertMessages。和统一格式的主要区别：
//   - 只有 user / assistant 两种角色；工具结果是 user 消息里的 tool_result 块，
//     **连续的多条 toolResult 合并进同一条 user 消息**；
//   - 空文本块会被 API 拒绝，要过滤掉；
//   - thinking 带签名原样回传；没有签名的降级成 text；redacted 的作为 redacted_thinking 回传；
//   - 最后一条 user 消息的最后一个块打 cache_control，下一轮请求时这之前的历史都能命中缓存。
func convertMessages(msgs []ai.Message) []message {
	var out []message
	for i := 0; i < len(msgs); i++ {
		switch m := msgs[i].(type) {
		case *ai.UserMessage:
			blocks := convertUserContent(m.Content)
			if len(blocks) > 0 {
				out = append(out, message{Role: "user", Content: blocks})
			}

		case *ai.AssistantMessage:
			var blocks []any
			for _, c := range m.Content {
				switch b := c.(type) {
				case ai.TextContent:
					if strings.TrimSpace(b.Text) != "" {
						blocks = append(blocks, &textBlock{Type: "text", Text: b.Text})
					}
				case ai.ThinkingContent:
					switch {
					case b.Redacted:
						blocks = append(blocks, &redactedThinkingBlock{Type: "redacted_thinking", Data: b.ThinkingSignature})
					case strings.TrimSpace(b.ThinkingSignature) != "":
						blocks = append(blocks, &thinkingBlock{Type: "thinking", Thinking: b.Thinking, Signature: b.ThinkingSignature})
					case strings.TrimSpace(b.Thinking) != "":
						// 没有签名（例如流在 signature_delta 之前被中断）：发过去无法校验，降级成普通文本。
						blocks = append(blocks, &textBlock{Type: "text", Text: b.Thinking})
					}
				case ai.ToolCall:
					input := b.Arguments
					if len(input) == 0 {
						input = json.RawMessage("{}")
					}
					blocks = append(blocks, &toolUseBlock{Type: "tool_use", ID: b.ID, Name: b.Name, Input: input})
				}
			}
			if len(blocks) > 0 {
				out = append(out, message{Role: "assistant", Content: blocks})
			}

		case *ai.ToolResultMessage:
			// 把从这里开始的连续 toolResult 合并成一条 user 消息。
			var blocks []any
			for ; i < len(msgs); i++ {
				r, ok := msgs[i].(*ai.ToolResultMessage)
				if !ok {
					break
				}
				content := convertUserContent(r.Content)
				if len(content) == 0 {
					content = []any{&textBlock{Type: "text", Text: "(no output)"}}
				}
				blocks = append(blocks, &toolResultBlock{Type: "tool_result", ToolUseID: r.ToolCallID, Content: content, IsError: r.IsError})
			}
			i-- // 外层 for 还会 i++
			out = append(out, message{Role: "user", Content: blocks})
		}
	}

	if n := len(out); n > 0 && out[n-1].Role == "user" {
		last := out[n-1].Content
		if b, ok := last[len(last)-1].(cacheable); ok {
			b.setCacheControl(ephemeral)
		}
	}
	return out
}

// convertUserContent 转换 text / image 块，过滤掉空文本。
func convertUserContent(content []ai.Content) []any {
	var blocks []any
	for _, c := range content {
		switch b := c.(type) {
		case ai.TextContent:
			if strings.TrimSpace(b.Text) != "" {
				blocks = append(blocks, &textBlock{Type: "text", Text: b.Text})
			}
		case ai.ImageContent:
			blocks = append(blocks, &imageBlock{Type: "image", Source: imageSource{Type: "base64", MediaType: b.MimeType, Data: b.Data}})
		}
	}
	return blocks
}

var invalidToolIDChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// normalizeToolCallID 把别家模型生成的工具调用 id 改成 Anthropic 接受的形式：^[a-zA-Z0-9_-]{1,64}$。
func normalizeToolCallID(id string) string {
	id = invalidToolIDChars.ReplaceAllString(id, "_")
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}
