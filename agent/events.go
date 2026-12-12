package agent

import (
	"encoding/json"

	"gopi/ai"
	"gopi/protocol"
)

type Event interface {
	EventType() string
	isEvent()
}

type AgentStart struct{}

type AgentEnd struct {
	Messages []ai.Message
}

type TurnStart struct{}

type TurnEnd struct {
	Message     *ai.AssistantMessage
	ToolResults []*ai.ToolResultMessage
}

type MessageStart struct {
	Message ai.Message
}

type MessageUpdate struct {
	AssistantMessageEvent ai.Event
}

type MessageEnd struct {
	Message ai.Message
	EntryID string
}

type ToolExecutionStart struct {
	ToolCallID string
	ToolName   string
	Args       json.RawMessage
}

type ToolExecutionUpdate struct {
	ToolCallID    string
	ToolName      string
	Args          json.RawMessage
	PartialResult ToolResult
}

type ToolExecutionEnd struct {
	ToolCallID string
	ToolName   string
	Result     ToolResult
	IsError    bool
	DurationMs int64
}

func (AgentStart) EventType() string          { return protocol.AgentStart }
func (AgentEnd) EventType() string            { return protocol.AgentEnd }
func (TurnStart) EventType() string           { return protocol.TurnStart }
func (TurnEnd) EventType() string             { return protocol.TurnEnd }
func (MessageStart) EventType() string        { return protocol.MessageStart }
func (MessageUpdate) EventType() string       { return protocol.MessageUpdate }
func (MessageEnd) EventType() string          { return protocol.MessageEnd }
func (ToolExecutionStart) EventType() string  { return protocol.ToolExecutionStart }
func (ToolExecutionUpdate) EventType() string { return protocol.ToolExecutionUpdate }
func (ToolExecutionEnd) EventType() string    { return protocol.ToolExecutionEnd }

func (AgentStart) isEvent()          {}
func (AgentEnd) isEvent()            {}
func (TurnStart) isEvent()           {}
func (TurnEnd) isEvent()             {}
func (MessageStart) isEvent()        {}
func (MessageUpdate) isEvent()       {}
func (MessageEnd) isEvent()          {}
func (ToolExecutionStart) isEvent()  {}
func (ToolExecutionUpdate) isEvent() {}
func (ToolExecutionEnd) isEvent()    {}

func (e AgentStart) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type string `json:"type"`
	}{e.EventType()})
}

func (e AgentEnd) MarshalJSON() ([]byte, error) {
	msgs := e.Messages
	if msgs == nil {
		msgs = []ai.Message{}
	}
	return json.Marshal(struct {
		Type     string       `json:"type"`
		Messages []ai.Message `json:"messages"`
	}{e.EventType(), msgs})
}

func (e TurnStart) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type string `json:"type"`
	}{e.EventType()})
}

func (e TurnEnd) MarshalJSON() ([]byte, error) {
	results := e.ToolResults
	if results == nil {
		results = []*ai.ToolResultMessage{}
	}
	return json.Marshal(struct {
		Type        string                  `json:"type"`
		Message     *ai.AssistantMessage    `json:"message"`
		ToolResults []*ai.ToolResultMessage `json:"toolResults"`
	}{e.EventType(), e.Message, results})
}

func (e MessageStart) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type    string     `json:"type"`
		Message ai.Message `json:"message"`
	}{e.EventType(), e.Message})
}

func (e MessageUpdate) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type                  string   `json:"type"`
		AssistantMessageEvent ai.Event `json:"assistantMessageEvent"`
	}{e.EventType(), e.AssistantMessageEvent})
}

func (e MessageEnd) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type    string     `json:"type"`
		Message ai.Message `json:"message"`
		EntryID string     `json:"entryId,omitempty"`
	}{e.EventType(), e.Message, e.EntryID})
}

func (e ToolExecutionStart) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string          `json:"type"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		Args       json.RawMessage `json:"args"`
	}{e.EventType(), e.ToolCallID, e.ToolName, rawOrEmpty(e.Args)})
}

func (e ToolExecutionUpdate) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type          string          `json:"type"`
		ToolCallID    string          `json:"toolCallId"`
		ToolName      string          `json:"toolName"`
		Args          json.RawMessage `json:"args"`
		PartialResult ToolResult      `json:"partialResult"`
	}{e.EventType(), e.ToolCallID, e.ToolName, rawOrEmpty(e.Args), e.PartialResult})
}

func (e ToolExecutionEnd) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string     `json:"type"`
		ToolCallID string     `json:"toolCallId"`
		ToolName   string     `json:"toolName"`
		Result     ToolResult `json:"result"`
		IsError    bool       `json:"isError"`
		DurationMs int64      `json:"durationMs,omitempty"`
	}{e.EventType(), e.ToolCallID, e.ToolName, e.Result, e.IsError, e.DurationMs})
}

func rawOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}
