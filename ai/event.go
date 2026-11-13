package ai

// EventType 是流式事件的种类，对应 pi 的 AssistantMessageEvent（study/01-ai-types/types.ts）。
//
// 一次流的顺序：start →（每个内容块：*_start → *_delta… → *_end）… → done 或 error。
// 请求还没发出去就失败时，可能直接 error，没有 start。
type EventType string

const (
	EventStart         EventType = "start"
	EventTextStart     EventType = "text_start"
	EventTextDelta     EventType = "text_delta"
	EventTextEnd       EventType = "text_end"
	EventThinkingStart EventType = "thinking_start"
	EventThinkingDelta EventType = "thinking_delta"
	EventThinkingEnd   EventType = "thinking_end"
	EventToolCallStart EventType = "toolcall_start"
	EventToolCallDelta EventType = "toolcall_delta"
	EventToolCallEnd   EventType = "toolcall_end"
	EventDone          EventType = "done"
	EventError         EventType = "error"
)

// Event 是一个流式事件。用一个扁平的结构体（而不是像 Content 那样的封闭接口），
// 因为消费方总是 switch ev.Type，而且它要原样序列化给浏览器；不同种类只用到其中几个字段。
//
// 和 pi 的区别：pi 每个事件都带 partial（正在构建的完整消息）。在 Go 里那是一个
// 生产者 goroutine 正在修改的对象，交给消费者读就是数据竞争，所以 goPi 的事件只带增量；
// 需要完整状态的一方（UI、agent）自己按事件累积，或者等 done/error 里的最终消息。
type Event struct {
	Type EventType `json:"type"`
	// ContentIndex 是这个块在 AssistantMessage.Content 里的下标（*_start/_delta/_end 有效）。
	ContentIndex int `json:"contentIndex"`
	// Delta 是本次新增的文本 / 思考 / 工具参数 JSON 片段（*_delta）。
	Delta string `json:"delta,omitempty"`
	// Content 是这个块的完整文本（text_end、thinking_end）。
	Content string `json:"content,omitempty"`
	// ToolCall：toolcall_start 时只有 ID 和 Name；toolcall_end 时是解析完参数的完整调用。
	ToolCall *ToolCall `json:"toolCall,omitempty"`
	// Reason 是结束原因（done、error）。
	Reason StopReason `json:"reason,omitempty"`
	// Message：start 时是不含内容的消息头（api、provider、model）；
	// done / error 时是最终的完整消息，此后生产者不会再修改它。
	Message *AssistantMessage `json:"message,omitempty"`
}
