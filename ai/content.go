package ai

import (
	"encoding/json"
	"fmt"
)

type Content interface {
	isContent()
}

type TextContent struct {
	Text          string `json:"text"`
	TextSignature string `json:"textSignature,omitempty"`
}

type ThinkingContent struct {
	Thinking          string `json:"thinking"`
	ThinkingSignature string `json:"thinkingSignature,omitempty"`
	Redacted          bool   `json:"redacted,omitempty"`
}

type ImageContent struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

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
