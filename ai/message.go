package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

const (
	RoleUser       = "user"
	RoleAssistant  = "assistant"
	RoleToolResult = "toolResult"
)

type Message interface {
	Role() string
	isMessage()
}

type StopReason string

const (
	StopReasonStop    StopReason = "stop"
	StopReasonLength  StopReason = "length"
	StopReasonToolUse StopReason = "toolUse"
	StopReasonError   StopReason = "error"
	StopReasonAborted StopReason = "aborted"
)

type Usage struct {
	Input       int  `json:"input"`
	Output      int  `json:"output"`
	CacheRead   int  `json:"cacheRead"`
	CacheWrite  int  `json:"cacheWrite"`
	Reasoning   int  `json:"reasoning,omitempty"`
	TotalTokens int  `json:"totalTokens"`
	Cost        Cost `json:"cost"`
}

type Cost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Total      float64 `json:"total"`
}

type UserMessage struct {
	Content   []Content `json:"content"`
	Timestamp int64     `json:"timestamp"`
}

type AssistantMessage struct {
	Content      []Content     `json:"content"`
	API          string        `json:"api"`
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	ResponseID   string        `json:"responseId,omitempty"`
	Usage        Usage         `json:"usage"`
	StopReason   StopReason    `json:"stopReason"`
	ErrorMessage string        `json:"errorMessage,omitempty"`
	RetryAfter   time.Duration `json:"-"`
	Timestamp    int64         `json:"timestamp"`
}

type ToolResultMessage struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Content    []Content       `json:"content"`
	Details    json.RawMessage `json:"details,omitempty"`
	IsError    bool            `json:"isError"`
	Timestamp  int64           `json:"timestamp"`
}

func (*UserMessage) Role() string       { return RoleUser }
func (*AssistantMessage) Role() string  { return RoleAssistant }
func (*ToolResultMessage) Role() string { return RoleToolResult }

func (*UserMessage) isMessage()       {}
func (*AssistantMessage) isMessage()  {}
func (*ToolResultMessage) isMessage() {}

func (m *AssistantMessage) ToolCalls() []ToolCall {
	var calls []ToolCall
	for _, c := range m.Content {
		if tc, ok := c.(ToolCall); ok {
			calls = append(calls, tc)
		}
	}
	return calls
}

func (m *AssistantMessage) Text() string {
	var b bytes.Buffer
	for _, c := range m.Content {
		if t, ok := c.(TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func (m UserMessage) MarshalJSON() ([]byte, error) {
	type plain UserMessage
	p := plain(m)
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleUser, p})
}

func decodeUserContent(raw json.RawMessage) ([]Content, error) {
	trimmed := bytes.TrimSpace(raw)
	switch {
	case len(trimmed) == 0 || string(trimmed) == "null":
		return []Content{}, nil
	case trimmed[0] == '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, err
		}
		return []Content{TextContent{Text: s}}, nil
	default:
		var raws []rawContent
		if err := json.Unmarshal(trimmed, &raws); err != nil {
			return nil, fmt.Errorf("user content: %w", err)
		}
		return convertRawContentList(raws, "user", isTextOrImage)
	}
}

func decodeArrayContent(raw json.RawMessage, owner string, allowed func(Content) bool) ([]Content, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return []Content{}, nil
	}
	var raws []rawContent
	if err := json.Unmarshal(trimmed, &raws); err != nil {
		return nil, fmt.Errorf("%s content: %w", owner, err)
	}
	return convertRawContentList(raws, owner, allowed)
}

func (m *UserMessage) UnmarshalJSON(b []byte) error {
	type plain UserMessage
	var w struct {
		plain
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := decodeUserContent(w.Content)
	if err != nil {
		return err
	}
	*m = UserMessage(w.plain)
	m.Content = content
	return nil
}

func (m AssistantMessage) MarshalJSON() ([]byte, error) {
	type plain AssistantMessage
	p := plain(m)
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleAssistant, p})
}

func (m *AssistantMessage) UnmarshalJSON(b []byte) error {
	type plain AssistantMessage
	var w struct {
		plain
		Content []rawContent `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := convertRawContentList(w.Content, "assistant", isAssistantBlock)
	if err != nil {
		return err
	}
	*m = AssistantMessage(w.plain)
	m.Content = content
	return nil
}

func (m ToolResultMessage) MarshalJSON() ([]byte, error) {
	type plain ToolResultMessage
	p := plain(m)
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleToolResult, p})
}

func (m *ToolResultMessage) UnmarshalJSON(b []byte) error {
	type plain ToolResultMessage
	var w struct {
		plain
		Content []rawContent `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := convertRawContentList(w.Content, "toolResult", isTextOrImage)
	if err != nil {
		return err
	}
	*m = ToolResultMessage(w.plain)
	m.Content = content
	return nil
}

func DecodeMessage(data []byte) (Message, error) {
	var raw struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		API          string          `json:"api"`
		Provider     string          `json:"provider"`
		Model        string          `json:"model"`
		ResponseID   string          `json:"responseId"`
		Usage        Usage           `json:"usage"`
		StopReason   StopReason      `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
		ToolCallID   string          `json:"toolCallId"`
		ToolName     string          `json:"toolName"`
		Details      json.RawMessage `json:"details"`
		IsError      bool            `json:"isError"`
		Timestamp    int64           `json:"timestamp"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}
	switch raw.Role {
	case RoleUser:
		content, err := decodeUserContent(raw.Content)
		if err != nil {
			return nil, fmt.Errorf("decode user message: %w", err)
		}
		return &UserMessage{Content: content, Timestamp: raw.Timestamp}, nil
	case RoleAssistant:
		content, err := decodeArrayContent(raw.Content, "assistant", isAssistantBlock)
		if err != nil {
			return nil, fmt.Errorf("decode assistant message: %w", err)
		}
		return &AssistantMessage{
			Content:      content,
			API:          raw.API,
			Provider:     raw.Provider,
			Model:        raw.Model,
			ResponseID:   raw.ResponseID,
			Usage:        raw.Usage,
			StopReason:   raw.StopReason,
			ErrorMessage: raw.ErrorMessage,
			Timestamp:    raw.Timestamp,
		}, nil
	case RoleToolResult:
		content, err := decodeArrayContent(raw.Content, "toolResult", isTextOrImage)
		if err != nil {
			return nil, fmt.Errorf("decode toolResult message: %w", err)
		}
		return &ToolResultMessage{
			ToolCallID: raw.ToolCallID,
			ToolName:   raw.ToolName,
			Content:    content,
			Details:    raw.Details,
			IsError:    raw.IsError,
			Timestamp:  raw.Timestamp,
		}, nil
	default:
		return nil, fmt.Errorf("unknown message role %q", raw.Role)
	}
}
