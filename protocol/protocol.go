// Package protocol 定义 agent 和所有前端（Web 服务、CLI、评测）之间的两样东西：
//
//  1. 线上事件格式：agent 发出的每个事件序列化成什么 JSON、按什么顺序出现。
//     完整说明见 docs/event-contract.md；Check / CheckStream 把这些规则写成了可执行的检查，
//     testdata/*.jsonl 是合法事件流的 golden 样例。
//  2. Runner 接口：前端怎样驱动一个 agent（跑一次、取消、审批工具）。
//
// 这个包不依赖 HTTP，也不认识 agent 的内部类型：agent 的事件以 any 交出来，这里只看它们的 JSON。
// 于是用户在 agent 包里怎么设计 Go 事件类型都可以，只要 json.Marshal 的结果满足契约。
//
// 由 Claude 提供（接口 3、4），不属于学习部分；agent 包实现 Runner 并用 Check 做验收。
package protocol

import (
	"context"
	"encoding/json"
	"sync"

	"gopi/ai"
)

// 事件类型。前 10 个和 pi 的 AgentEvent（study/03-agent-loop/types.ts）同名同义。
const (
	AgentStart          = "agent_start"
	AgentEnd            = "agent_end"
	TurnStart           = "turn_start"
	TurnEnd             = "turn_end"
	MessageStart        = "message_start"
	MessageUpdate       = "message_update"
	MessageEnd          = "message_end"
	ToolExecutionStart  = "tool_execution_start"
	ToolExecutionUpdate = "tool_execution_update"
	ToolExecutionEnd    = "tool_execution_end"

	// goPi 扩展，由 agent 发出。
	RequestSent = "request_sent" // 每次请求模型前：实际发出的请求体（Inspector 用），可选

	// goPi 扩展，由运行时（server / CLI）在 RunIO.Approve 里发出，agent 不发。
	ToolApprovalRequest  = "tool_approval_request"
	ToolApprovalResolved = "tool_approval_resolved"

	// 由运行时在 Run 返回后发出，对应 pi 的 agent_settled：这一次运行彻底结束，可以接受新的 prompt。
	AgentSettled = "agent_settled"

	// 自动重试（pi 的 AgentSessionEvent 里的同名事件），由 coding.AgentSession 发出：
	// 模型请求因为临时性错误失败后，等一会儿再跑一次，界面上显示"正在重试"。
	AutoRetryStart = "auto_retry_start"
	AutoRetryEnd   = "auto_retry_end"

	// 由 server 在打开一个保存在磁盘上的会话时发出，是这个会话事件日志的第一个事件：
	// 带着恢复出来的全部消息，前端用它重建界面（pi 没有这个事件，见 docs/event-contract.md）。
	SessionLoaded = "session_loaded"
)

// Decision 是用户对一次工具调用的审批结果。
type Decision string

const (
	DecisionOnce   Decision = "once"   // 允许这一次
	DecisionAlways Decision = "always" // 本会话内这个工具都允许（运行时记住，以后不再问）
	DecisionDeny   Decision = "deny"   // 拒绝
	// DecisionAborted 只出现在 tool_approval_resolved 事件里：等待审批时运行被中断。
	// Approve 函数本身不返回它，而是返回 ctx 的错误。
	DecisionAborted Decision = "aborted"
)

// ApprovalRequest 是 agent 请求审批时交给运行时的信息。
type ApprovalRequest struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
}

// ApproveFunc 阻塞直到用户做出决定。ctx 被取消时返回 ctx.Err()（agent 应把这个工具调用当作被中断）。
type ApproveFunc func(ctx context.Context, req ApprovalRequest) (Decision, error)

// RunRequest 是一次运行的输入。
type RunRequest struct {
	// Prompt 是用户这次发的消息。agent 把它追加到自己维护的历史后面再开始循环。
	Prompt *ai.UserMessage
}

// RunIO 是运行时交给 agent 的回调。
type RunIO struct {
	// Emit 交出一个事件。event 必须能 json.Marshal 成一个带 "type" 字段的对象，并满足
	// docs/event-contract.md。Emit 同步返回，事件顺序就是调用顺序；可以并发调用（阶段 6 并行执行工具）。
	Emit func(event any)
	// Approve 在工具执行前调用（在 tool_execution_start 之后、真正执行之前，对应 pi 的
	// prepareToolCall / beforeToolCall）。为 nil 表示全部自动允许。
	Approve ApproveFunc
}

// Runner 是前端驱动 agent 的唯一入口，用户的 agent 实现它。
//
// 一个 Runner 对应一个会话，自己保存消息历史；运行时保证同一时刻最多一个 Run 在跑。
//
//   - 中断 = 取消 ctx。Run 必须尽快返回，并且仍然发出完整的事件序列
//     （每个 tool_execution_start 都有 end，每个工具调用都有 toolResult 消息，最后是 agent_end）。
//   - 模型出错不算 Run 的错误：它表现为 stopReason 为 error 的 assistant 消息，Run 返回 nil。
//     Run 只在"根本没法开始"（例如配置错误）时返回 error，这时不应该发出任何事件。
//   - 运行时在 Run 返回后发出 agent_settled，agent 不发。
//
// 阶段 6 会在 RunIO 里加上插话和追加消息的回调（对应 pi 的 getSteeringMessages / getFollowUpMessages）。
type Runner interface {
	Run(ctx context.Context, req RunRequest, io RunIO) error
}

// Envelope 是 SSE 上传输的外层：运行时给每个事件编号、打时间戳。
// ID 从 1 开始逐个加 1，就是 SSE 的 id:，断线重连时浏览器用 Last-Event-ID 告诉服务器从哪里继续。
type Envelope struct {
	ID    int64           `json:"id"`
	At    int64           `json:"at"` // Unix 毫秒
	Event json.RawMessage `json:"event"`
}

// Recorder 收集 Emit 出来的事件（序列化成 JSON），给测试用：
//
//	var rec protocol.Recorder
//	err := agent.Run(ctx, req, protocol.RunIO{Emit: rec.Emit})
//	if err := protocol.Check(rec.Events()); err != nil { t.Fatal(err) }
type Recorder struct {
	mu     sync.Mutex
	events []json.RawMessage
	errs   []error
}

// Emit 可以直接当作 RunIO.Emit。序列化失败会被记下来，由 Err 报告。
func (r *Recorder) Emit(event any) {
	data, err := json.Marshal(event)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.events = append(r.events, data)
}

// Events 返回目前收到的事件（副本）。
func (r *Recorder) Events() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]json.RawMessage(nil), r.events...)
}

// Types 返回事件类型序列，方便写断言。
func (r *Recorder) Types() []string {
	var out []string
	for _, e := range r.Events() {
		out = append(out, TypeOf(e))
	}
	return out
}

// Err 返回第一个序列化错误。
func (r *Recorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) > 0 {
		return r.errs[0]
	}
	return nil
}

// TypeOf 读出事件 JSON 的 type 字段；不是对象或没有 type 时返回 ""。
func TypeOf(event json.RawMessage) string {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(event, &head) != nil {
		return ""
	}
	return head.Type
}
