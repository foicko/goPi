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

func (m *UserMessage) UnmarshalJSON(b []byte) error {
	type plain UserMessage
	var w struct {
		plain
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*m = UserMessage(w.plain)
	trimmed := bytes.TrimSpace(w.Content)
	switch {
	case len(trimmed) == 0 || string(trimmed) == "null":
		m.Content = []Content{}
	case trimmed[0] == '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		m.Content = []Content{TextContent{Text: s}}
	default:
		var raws []json.RawMessage
		if err := json.Unmarshal(trimmed, &raws); err != nil {
			return fmt.Errorf("user content: %w", err)
		}
		content, err := decodeContentList(raws, "user", isTextOrImage)
		if err != nil {
			return err
		}
		m.Content = content
	}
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
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := decodeContentList(w.Content, "assistant", isAssistantBlock)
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
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := decodeContentList(w.Content, "toolResult", isTextOrImage)
	if err != nil {
		return err
	}
	*m = ToolResultMessage(w.plain)
	m.Content = content
	return nil
}

func DecodeMessage(data []byte) (Message, error) {
	var head struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}
	var m Message
	switch head.Role {
	case RoleUser:
		m = &UserMessage{}
	case RoleAssistant:
		m = &AssistantMessage{}
	case RoleToolResult:
		m = &ToolResultMessage{}
	default:
		return nil, fmt.Errorf("unknown message role %q", head.Role)
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("decode %s message: %w", head.Role, err)
	}
	return m, nil
}
