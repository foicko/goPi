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

type rawContent struct {
	Type              string          `json:"type"`
	Text              string          `json:"text"`
	TextSignature     string          `json:"textSignature"`
	Thinking          string          `json:"thinking"`
	ThinkingSignature string          `json:"thinkingSignature"`
	Redacted          bool            `json:"redacted"`
	Data              string          `json:"data"`
	MimeType          string          `json:"mimeType"`
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Arguments         json.RawMessage `json:"arguments"`
	ArgumentsError    string          `json:"argumentsError"`
}

func (rc rawContent) toContent() (Content, error) {
	switch rc.Type {
	case "text":
		return TextContent{Text: rc.Text, TextSignature: rc.TextSignature}, nil
	case "thinking":
		return ThinkingContent{Thinking: rc.Thinking, ThinkingSignature: rc.ThinkingSignature, Redacted: rc.Redacted}, nil
	case "image":
		return ImageContent{Data: rc.Data, MimeType: rc.MimeType}, nil
	case "toolCall":
		args := rc.Arguments
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		return ToolCall{ID: rc.ID, Name: rc.Name, Arguments: args, ArgumentsError: rc.ArgumentsError}, nil
	default:
		return nil, fmt.Errorf("unknown content block type %q", rc.Type)
	}
}

func convertRawContentList(raws []rawContent, owner string, allowed func(Content) bool) ([]Content, error) {
	out := make([]Content, 0, len(raws))
	for i, rc := range raws {
		c, err := rc.toContent()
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
