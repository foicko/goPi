package agent

import (
	"context"
	"encoding/json"

	"gopi/ai"
)

type ToolExecutionMode string

const (
	ToolExecutionParallel   ToolExecutionMode = "parallel"
	ToolExecutionSequential ToolExecutionMode = "sequential"
)

type ToolResult struct {
	Content   []ai.Content
	Details   any
	IsError   bool
	Terminate bool
}

func (r ToolResult) MarshalJSON() ([]byte, error) {
	content := r.Content
	if content == nil {
		content = []ai.Content{}
	}
	return json.Marshal(struct {
		Content []ai.Content `json:"content"`
		Details any          `json:"details,omitempty"`
	}{content, r.Details})
}

type ToolUpdateFunc func(partial ToolResult)

type Tool struct {
	ai.Tool

	Label string

	PrepareArguments func(args json.RawMessage) json.RawMessage

	ExecutionMode ToolExecutionMode

	Execute func(ctx context.Context, toolCallID string, args json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error)
}

type Context struct {
	SystemPrompt string
	Messages     []ai.Message
	Tools        []*Tool
}

type BeforeToolCallContext struct {
	AssistantMessage *ai.AssistantMessage
	ToolCall         ai.ToolCall
	Args             json.RawMessage
	Context          *Context
}

type BeforeToolCallResult struct {
	Block     bool
	Reason    string
	Terminate bool
}

type AfterToolCallContext struct {
	AssistantMessage *ai.AssistantMessage
	ToolCall         ai.ToolCall
	Args             json.RawMessage
	Result           ToolResult
	IsError          bool
	Context          *Context
}

type AfterToolCallResult struct {
	Content   []ai.Content
	Details   any
	IsError   *bool
	Terminate *bool
}

type LoopConfig struct {
	Model         ai.Model
	Provider      ai.Provider
	StreamOptions ai.StreamOptions

	ConvertToLLM     func(messages []ai.Message) []ai.Message
	TransformContext func(ctx context.Context, messages []ai.Message) ([]ai.Message, error)
	// PrepareNextTurn runs only when another turn is about to start. Nil keeps the current messages.
	PrepareNextTurn func(context.Context) []ai.Message
	OnModelRequest  func(ai.Model, ai.Context, ai.StreamOptions)

	HasQueuedMessages   func() bool
	HasSteeringMessages func() bool
	GetSteeringMessages func() []ai.Message
	GetFollowUpMessages func() []ai.Message

	ToolExecution ToolExecutionMode

	BeforeToolCall func(ctx context.Context, c BeforeToolCallContext) (BeforeToolCallResult, error)
	AfterToolCall  func(ctx context.Context, c AfterToolCallContext) (*AfterToolCallResult, error)
}
