package anthropic

import (
	"encoding/json"
	"regexp"
	"strings"

	"gopi/ai"
	"gopi/ai/providers/internal/images"
)

const defaultMaxTokens = 16384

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
	Role    string `json:"role"`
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
	Input json.RawMessage `json:"input"`
}

type toolResultBlock struct {
	Type         string        `json:"type"` // "tool_result"
	ToolUseID    string        `json:"tool_use_id"`
	Content      []any         `json:"content"`
	IsError      bool          `json:"is_error,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type tool struct {
	Name                string          `json:"name"`
	Description         string          `json:"description"`
	InputSchema         json.RawMessage `json:"input_schema"`
	EagerInputStreaming bool            `json:"eager_input_streaming,omitempty"`
}

type thinking struct {
	Type    string `json:"type"` // "adaptive"
	Display string `json:"display,omitempty"`
}

type outputConfig struct {
	Effort string `json:"effort"` // low / medium / high / xhigh / max
}

type cacheable interface{ setCacheControl(*cacheControl) }

func (b *textBlock) setCacheControl(c *cacheControl)       { b.CacheControl = c }
func (b *imageBlock) setCacheControl(c *cacheControl)      { b.CacheControl = c }
func (b *toolResultBlock) setCacheControl(c *cacheControl) { b.CacheControl = c }

func buildRequest(model ai.Model, c ai.Context, opts ai.StreamOptions) *request {
	req := &request{
		Model:     model.ID,
		MaxTokens: firstPositive(opts.MaxTokens, model.MaxTokens, defaultMaxTokens),
		Stream:    true,
		Messages:  convertMessages(images.Limit(ai.TransformMessages(c.Messages, model, normalizeToolCallID))),
	}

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

	if model.Reasoning && opts.Reasoning != "" && opts.Reasoning != ai.ThinkingOff {
		req.Thinking = &thinking{Type: "adaptive", Display: "summarized"}
		req.OutputConfig = &outputConfig{Effort: string(opts.Reasoning)}
	}
	return req
}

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
			i--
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
