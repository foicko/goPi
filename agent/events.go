package agent

// 对应 pi 的 packages/agent/src/types.ts 末尾的 AgentEvent 联合类型。
//
// pi 用 TS 的可辨识联合（{type: "agent_start"} | {type: "turn_end", ...} | …）；
// Go 没有联合类型，用和 ai 包的内容块一样的办法：一个带私有方法的"密封"接口 Event，
// 每种事件一个结构体，MarshalJSON 时补上 "type" 字段。消费者用 type switch 区分：
//
//	switch e := ev.(type) {
//	case agent.MessageEnd:   ... e.Message ...
//	case agent.ToolExecutionEnd: ...
//	}
//
// JSON 形状就是线上事件契约（docs/event-contract.md），所以这些结构体可以直接交给 RunIO.Emit。
// 和 pi 的进程内事件相比只有一处不同：MessageUpdate 不带 partial 消息，只带增量（ai.Event），
// 这正是 pi 的 JSON 模式（json-event.ts 的 toJsonEvent）在线上做的瘦身。

import (
	"encoding/json"

	"gopi/ai"
	"gopi/protocol"
)

// Event 是 agent 发出的事件。只有本包里的类型实现它。
type Event interface {
	EventType() string
	isEvent()
}

// AgentStart：一次运行开始。
type AgentStart struct{}

// AgentEnd：一次运行结束。Messages 是本次运行新增的全部消息，按顺序。
type AgentEnd struct {
	Messages []ai.Message
}

// TurnStart：一个回合开始。回合 = 一条 assistant 回复 + 它的工具调用和结果。
type TurnStart struct{}

// TurnEnd：一个回合结束。Message 是这回合 assistant 消息的最终版，ToolResults 是这回合的工具结果。
type TurnEnd struct {
	Message     *ai.AssistantMessage
	ToolResults []*ai.ToolResultMessage
}

// MessageStart：任何消息开始。assistant 消息此时只有消息头（content 为空）。
type MessageStart struct {
	Message ai.Message
}

// MessageUpdate：assistant 消息流式输出中的一个块事件（text_* / thinking_* / toolcall_*）。
type MessageUpdate struct {
	AssistantMessageEvent ai.Event
}

// MessageEnd：消息的最终权威版本。
type MessageEnd struct {
	Message ai.Message
}

// ToolExecutionStart：开始处理一个工具调用（参数校验和审批都在这之后）。
type ToolExecutionStart struct {
	ToolCallID string
	ToolName   string
	Args       json.RawMessage
}

// ToolExecutionUpdate：工具的流式进度，PartialResult 是到目前为止的累积结果。
type ToolExecutionUpdate struct {
	ToolCallID    string
	ToolName      string
	Args          json.RawMessage
	PartialResult ToolResult
}

// ToolExecutionEnd：工具处理完毕。DurationMs 为 0 表示工具没有真正执行（参数无效、被拒绝、被中断）。
type ToolExecutionEnd struct {
	ToolCallID string
	ToolName   string
	Result     ToolResult
	IsError    bool
	DurationMs int64
}

// ResponseRaw（goPi 扩展）：一次请求收到的原始流，在这条 assistant 消息的 message_end 之后发出，给 Inspector 用。
// Turn 和同一次请求的 RequestSent.Turn 相同。Events 是 provider 通过 StreamOptions.OnRawEvent 交出来的
// 每个事件（Anthropic 是 SSE 的 event 名和 data 行；HTTP 出错时是 http_error 和响应体）。
// 太长时只保留前面的部分，Truncated 为 true。
type ResponseRaw struct {
	Turn      int
	Provider  string
	Events    []RawEvent
	Truncated bool
}

// RawEvent 是原始流里的一个事件。
type RawEvent struct {
	Event string `json:"event"`
	Data  string `json:"data"`
}

// RequestSent（goPi 扩展）：每次请求模型之前，实际发出的请求体，给 Inspector 用。
// Turn 是本次运行里的第几次请求，从 1 开始。
type RequestSent struct {
	Turn     int
	Provider string
	Body     json.RawMessage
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
func (RequestSent) EventType() string         { return protocol.RequestSent }
func (ResponseRaw) EventType() string         { return protocol.ResponseRaw }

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
func (RequestSent) isEvent()         {}
func (ResponseRaw) isEvent()         {}

// 下面是各事件的 JSON。每个都先写 "type"，字段名和 docs/event-contract.md 一致。
// 切片字段在 nil 时输出 []：契约要求 toolResults / messages 是数组，不能是 null。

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
	}{e.EventType(), e.Message})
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

func (e RequestSent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type     string          `json:"type"`
		Turn     int             `json:"turn"`
		Provider string          `json:"provider"`
		Body     json.RawMessage `json:"body"`
	}{e.EventType(), e.Turn, e.Provider, rawOrEmpty(e.Body)})
}

func (e ResponseRaw) MarshalJSON() ([]byte, error) {
	events := e.Events
	if events == nil {
		events = []RawEvent{}
	}
	return json.Marshal(struct {
		Type      string     `json:"type"`
		Turn      int        `json:"turn"`
		Provider  string     `json:"provider"`
		Events    []RawEvent `json:"events"`
		Truncated bool       `json:"truncated,omitempty"`
	}{e.EventType(), e.Turn, e.Provider, events, e.Truncated})
}

// rawOrEmpty 防止空的 RawMessage 让 json.Marshal 报错（空字节串不是合法 JSON）。
func rawOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}
