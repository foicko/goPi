package agent

// 对应 pi 的 packages/agent/src/types.ts。
//
//	Tool             ← AgentTool（pi 的工具是一个对象字面量，这里是带函数字段的结构体）
//	ToolResult       ← AgentToolResult
//	ToolUpdateFunc   ← AgentToolUpdateCallback
//	Context          ← AgentContext
//	LoopConfig       ← AgentLoopConfig
//	BeforeToolCall*  ← BeforeToolCallContext / BeforeToolCallResult
//	AfterToolCall*   ← AfterToolCallContext / AfterToolCallResult
//	ToolExecutionMode← ToolExecutionMode
//
// pi 的 AgentMessage 是 Message 加上应用自定义的消息类型（声明合并）。goPi 目前没有自定义消息，
// 所以整个包直接用 ai.Message；ConvertToLLM 这个钩子仍然保留，阶段 5 的压缩摘要之类可以从这里接进来。

import (
	"context"
	"encoding/json"

	"gopi/ai"
)

// ToolExecutionMode 决定同一条 assistant 消息里的多个工具调用怎么执行。
type ToolExecutionMode string

const (
	// ToolExecutionParallel：逐个准备（校验参数、审批），然后并发执行，结果按原顺序记录。pi 的默认值。
	ToolExecutionParallel ToolExecutionMode = "parallel"
	// ToolExecutionSequential：一个接一个地准备并执行。
	ToolExecutionSequential ToolExecutionMode = "sequential"
)

// ToolResult 是工具执行的结果，对应 pi 的 AgentToolResult。
//
//   - Content 交给模型看（只能是 ai.TextContent 或 ai.ImageContent）；
//   - Details 只给界面和日志用（例如 edit 的 diff、截断信息），不发给模型；
//   - IsError 让工具自己声明"这次算失败"（例如 bash 的退出码非零），但仍然有正常的输出；
//   - Terminate 是给工具的提示：如果同一批的每个工具都要求终止，循环就不再请求模型（pi 的 terminate）。
type ToolResult struct {
	Content   []ai.Content
	Details   any
	IsError   bool
	Terminate bool
}

// MarshalJSON 输出事件契约里的 {content, details?}（tool_execution_update / end 的 partialResult / result）。
// IsError 和 Terminate 不在这里出现：isError 是 tool_execution_end 自己的字段。
func (r ToolResult) MarshalJSON() ([]byte, error) {
	content := r.Content
	if content == nil {
		content = []ai.Content{} // JSON 里是 []，不是 null
	}
	return json.Marshal(struct {
		Content []ai.Content `json:"content"`
		Details any          `json:"details,omitempty"`
	}{content, r.Details})
}

// ToolUpdateFunc 是工具的流式进度回调：partial 是到目前为止的累积结果（不是增量）。
type ToolUpdateFunc func(partial ToolResult)

// Tool 是 agent 能调用的工具，对应 pi 的 AgentTool。
//
// pi 的 AgentTool 继承自 ai 层的 Tool（name / description / parameters），再加上 label 和 execute；
// 这里用嵌入 ai.Tool 表达"继承"，发给模型的定义就是 t.Tool。
type Tool struct {
	ai.Tool

	// Label 是给人看的名字（界面上显示）。
	Label string

	// PrepareArguments 在校验之前改写参数，用来兼容旧版参数格式（pi 的 prepareArguments）。可以为 nil。
	PrepareArguments func(args json.RawMessage) json.RawMessage

	// ExecutionMode 不为空时覆盖 LoopConfig.ToolExecution：只要同一批里有一个工具要求串行，整批就串行执行
	// （pi 的 executionMode）。
	ExecutionMode ToolExecutionMode

	// Execute 执行工具。args 已经按 Parameters 的 JSON Schema 校验并做过宽松的类型转换。
	//
	// 返回 error 等价于 pi 里工具抛出异常：循环把 err.Error() 变成一条 isError 的结果交给模型，
	// 所以错误信息要写给模型看（说清楚哪里错了、怎么改）。
	// ctx 被取消（用户中断）时应尽快返回；onUpdate 可以在任意 goroutine 里调用，Execute 返回后再调用会被忽略。
	Execute func(ctx context.Context, toolCallID string, args json.RawMessage, onUpdate ToolUpdateFunc) (ToolResult, error)
}

// Context 是一次运行看到的上下文，对应 pi 的 AgentContext。
//
// 新版 pi 把 system prompt 放进一条 role 为 system 的消息；goPi 的 ai.Context 仍然用单独的字段，
// 所以这里也是一个字段。
type Context struct {
	SystemPrompt string
	Messages     []ai.Message
	Tools        []*Tool
}

// BeforeToolCallContext 是 BeforeToolCall 钩子收到的信息。
type BeforeToolCallContext struct {
	AssistantMessage *ai.AssistantMessage
	ToolCall         ai.ToolCall
	Args             json.RawMessage // 校验过的参数
	Context          *Context
}

// BeforeToolCallResult 是 BeforeToolCall 的返回值。零值表示放行。
type BeforeToolCallResult struct {
	Block     bool   // 不执行，给模型一条错误结果
	Reason    string // 错误结果的文字；空时用 "Tool execution was blocked"
	Terminate bool   // 见 ToolResult.Terminate
}

// AfterToolCallContext 是 AfterToolCall 钩子收到的信息。
type AfterToolCallContext struct {
	AssistantMessage *ai.AssistantMessage
	ToolCall         ai.ToolCall
	Args             json.RawMessage
	Result           ToolResult
	IsError          bool
	Context          *Context
}

// AfterToolCallResult 是 AfterToolCall 的返回值：非 nil 的字段覆盖原结果（pi 的逐字段合并）。
type AfterToolCallResult struct {
	Content   []ai.Content
	Details   any
	IsError   *bool
	Terminate *bool
}

// LoopConfig 是循环的配置，对应 pi 的 AgentLoopConfig。
//
// pi 的 AgentLoopConfig 还继承了 SimpleStreamOptions（apiKey、reasoning……），这里把它们放进 StreamOptions。
type LoopConfig struct {
	Model    ai.Model
	Provider ai.Provider // pi 的 streamFn
	// StreamOptions 原样传给 provider（思考强度、最大 token、OnRequest……）。
	StreamOptions ai.StreamOptions
	// EmitRequestSent 为 true 时，每次请求模型前发出 RequestSent 事件（goPi 扩展，给 Inspector 用）。
	// 默认关闭：请求体包含完整的对话历史，每回合都发一遍，事件日志会很大。
	EmitRequestSent bool
	// EmitResponseRaw 为 true 时，每条 assistant 消息结束后发出 ResponseRaw 事件：provider 收到的原始流
	// （Anthropic 的 SSE 事件，goPi 扩展，给 Inspector 用）。默认关闭，理由同上：流式回复的每个片段都在里面。
	EmitResponseRaw bool

	// ConvertToLLM 把 agent 的消息转换成发给模型的消息。nil 时原样使用。
	ConvertToLLM func(messages []ai.Message) []ai.Message
	// TransformContext 在 ConvertToLLM 之前改写消息（例如裁剪、压缩）。可以为 nil。
	// 返回 error 时这一回合以一条 stopReason 为 error 的 assistant 消息结束。
	TransformContext func(ctx context.Context, messages []ai.Message) ([]ai.Message, error)
	// PrepareNextTurn runs only when another turn is about to start. Nil keeps the current messages.
	PrepareNextTurn func(context.Context) []ai.Message
	OnModelRequest  func(ai.Model, ai.Context, ai.StreamOptions)

	// GetSteeringMessages 在每个回合结束后调用，返回的消息（插话）在下一次请求模型之前注入。可以为 nil。
	GetSteeringMessages func() []ai.Message
	// GetFollowUpMessages 在循环本来要停下时调用，返回的消息（追加）会让循环再跑一轮。可以为 nil。
	GetFollowUpMessages func() []ai.Message

	// ToolExecution 为空时按并行执行（和 pi 一样）。
	ToolExecution ToolExecutionMode

	// BeforeToolCall 在参数校验之后、执行之前调用，goPi 的审批就接在这里。可以为 nil。
	// 返回 error 等价于 pi 里钩子抛出异常：这个工具调用得到一条错误结果。
	BeforeToolCall func(ctx context.Context, c BeforeToolCallContext) (BeforeToolCallResult, error)
	// AfterToolCall 在执行之后、发出 tool_execution_end 之前调用，可以改写结果。可以为 nil。
	AfterToolCall func(ctx context.Context, c AfterToolCallContext) (*AfterToolCallResult, error)
}
