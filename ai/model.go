package ai

import (
	"encoding/json"
	"slices"
)

const (
	APIAnthropicMessages = "anthropic-messages"
	APIOpenAIResponses   = "openai-responses"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema（type: object）
}

type Context struct {
	SystemPrompt string
	Messages     []Message
	Tools        []Tool
}

type Model struct {
	ID            string
	API           string
	Provider      string
	BaseURL       string
	Reasoning     bool
	MaxTokens     int
	ContextWindow int
	Input         []string
}

func (m Model) SupportsImages() bool {
	return m.Input == nil || slices.Contains(m.Input, "image")
}

type ThinkingLevel string

const (
	ThinkingOff    ThinkingLevel = "off"
	ThinkingLow    ThinkingLevel = "low"
	ThinkingMedium ThinkingLevel = "medium"
	ThinkingHigh   ThinkingLevel = "high"
	ThinkingXHigh  ThinkingLevel = "xhigh"
)

type StreamOptions struct {
	MaxTokens int
	Reasoning ThinkingLevel
	SessionID string

	OnRequest func(body []byte)
}
