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
	"errors"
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
	ResponseRaw = "response_raw" // assistant 消息结束后：这次请求收到的原始流（Inspector 用），可选

	// goPi 扩展，由运行时（server / CLI）在 RunIO.Approve 里发出，agent 不发。
	ToolApprovalRequest  = "tool_approval_request"
	ToolApprovalResolved = "tool_approval_resolved"

	// 由运行时在 Run 返回后发出，对应 pi 的 agent_settled：这一次运行彻底结束，可以接受新的 prompt。
	AgentSettled = "agent_settled"

	// 自动重试（pi 的 AgentSessionEvent 里的同名事件），由 coding.AgentSession 发出：
	// 模型请求因为临时性错误失败后，等一会儿再跑一次，界面上显示"正在重试"。
	AutoRetryStart = "auto_retry_start"
	AutoRetryEnd   = "auto_retry_end"

	// 由 server 在打开一个保存在磁盘上的会话时发出（事件日志的第一个事件），或者在分支之后发出：
	// 带着当前的全部消息，前端用它重建界面（pi 没有这个事件，见 docs/event-contract.md）。
	SessionLoaded = "session_loaded"

	// 压缩上下文（pi 的 AgentSessionEvent 里的同名事件），由 coding.AgentSession 发出。
	CompactionStart = "compaction_start"
	CompactionEnd   = "compaction_end"

	// 插话 / 追加队列变了（pi 的 queue_update），由 coding.AgentSession 发出：消息进队列、被送进对话、
	// 或者因为中断被丢掉时各发一次，带着两个队列现在的全部内容，界面据此显示"等待送出"的消息。
	QueueUpdate = "queue_update"
)

// 压缩的原因（pi 的 reason）。
const (
	CompactionManual    = "manual"    // 用户点了"压缩"
	CompactionThreshold = "threshold" // 上下文超过了"窗口减去预留"
	CompactionOverflow  = "overflow"  // 模型报"上下文超长"，压缩后重试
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
	// PrepareNextTurn optionally replaces the context after turn_end and before the next turn_start.
	// A nil result keeps the existing messages.
	PrepareNextTurn func(context.Context, ai.Model, ai.ThinkingLevel) []ai.Message
	// OnModelRequest observes the ordinary request after agent-side context conversion.
	OnModelRequest func(ai.Model, ai.Context, ai.StreamOptions)
}

// Compactor 是可以手动压缩上下文的 Runner（coding.AgentSession 实现它）。运行时保证调用时没有 Run 在跑。
// 它和 Run 一样发事件：compaction_start … compaction_end，运行时在它返回后发 agent_settled。
type Compactor interface {
	Compact(ctx context.Context, customInstructions string, io RunIO) error
}

// Brancher 是可以"从某条用户消息重新开始"的 Runner（coding.AgentSession 实现它）。
// 用户消息用它的 timestamp 指明（前端从事件里拿到的消息只有这个能当 id 用）。pi 在 AgentSession 里用
// "消息 → 条目 ID"的旁表（_entryIdsByMessage）找条目，不改消息类型；goPi 的旁表就是会话路径本身：按 timestamp 在路径上找。
// 分支之后，那条消息和它之后的内容不再是当前的对话，但还留在会话文件里。
type Brancher interface {
	Branch(userMessageTimestamp int64) (BranchResult, error)
}

// ErrBranchMessageNotFound：当前对话路径上没有这个 timestamp 的用户消息（服务端据此回 404）。
var ErrBranchMessageNotFound = errors.New("no user message with this timestamp on the current branch")

// Queuer 是运行中可以插话、追加消息的 Runner（coding.AgentSession 实现它；pi 的 steer / followUp）。
//
//   - Steer（插话）：当前回合的工具执行完之后、下一次请求模型之前送进对话；
//   - FollowUp（追加）：agent 本来要停下时送进对话，让它接着处理。
//
// 只在 Run 进行中可以调用；不在运行（还没开始，或者刚刚结束）时返回 ErrNotRunning，
// 调用方应该把它当作一条普通的 prompt 再发。
type Queuer interface {
	// images 是一起发的图片（可以为 nil），和 RunRequest.Prompt 里的一样，Runner 负责缩放。
	Steer(text string, images []ai.ImageContent) error
	FollowUp(text string, images []ai.ImageContent) error
}

// QueueClearer 清空插话 / 追加队列，返回清掉的文字（pi 的 clearQueue，前端把它们放回输入框）。
// 不在运行时返回两个空列表。
type QueueClearer interface {
	ClearQueue() (steering, followUp []string)
}

// RetryAborter 取消正在等待的自动重试（pi 的 abortRetry）：这次运行以那条错误结束，而不是被中断。
// 没有在等重试时返回 false。
type RetryAborter interface {
	AbortRetry() bool
}

// SessionNamer 读写会话的名字（pi 的 setSessionName / getSessionName）。名字记在会话文件里（session_info 条目），
// 会话列表用它当标题；空字符串表示清除名字。
type SessionNamer interface {
	SessionName() string
	SetSessionName(name string) error
}

// SessionStats 是整个会话的统计（pi 的 SessionStats）。goPi 没有价格表，所以没有费用。
type SessionStats struct {
	SessionFile       string   `json:"sessionFile,omitempty"`
	SessionID         string   `json:"sessionId"`
	UserMessages      int      `json:"userMessages"`
	AssistantMessages int      `json:"assistantMessages"`
	ToolCalls         int      `json:"toolCalls"`
	ToolResults       int      `json:"toolResults"`
	TotalMessages     int      `json:"totalMessages"`
	Tokens            ai.Usage `json:"tokens"`
	// ContextTokens / ContextWindow 是当前上下文的估计大小和模型的窗口（pi 的 contextUsage）；窗口未知时为 0。
	ContextTokens int `json:"contextTokens"`
	ContextWindow int `json:"contextWindow"`
	// ReserveTokens 是压缩设置的 reserveTokens：上下文超过 ContextWindow-ReserveTokens 时自动压缩。
	// goPi 增加的字段（pi 的 SessionStats 没有），让 Inspector 能画出自动压缩的阈值。
	ReserveTokens  int  `json:"reserveTokens"`
	AutoCompaction bool `json:"autoCompaction"`
	AutoRetry      bool `json:"autoRetry"`
}

// StatsReporter 提供 SessionStats（pi 的 getSessionStats）。
type StatsReporter interface {
	SessionStats() SessionStats
}

// Command 是消息开头可以写的一个斜杠命令（pi 的 get_commands）：提示词模板（/名字）或技能（/skill:名字）。
type Command struct {
	Name         string `json:"name"` // 不带开头的 /，例如 "review"、"skill:pdf"
	Description  string `json:"description"`
	Source       string `json:"source"` // "prompt" 或 "skill"
	ArgumentHint string `json:"argumentHint,omitempty"`
	Path         string `json:"path"`
}

// CommandLister 列出可用的斜杠命令。
type CommandLister interface {
	Commands() []Command
}

// ForkResult 是 Fork 的结果：一个新的会话。
type ForkResult struct {
	Runner    Runner
	SessionID string
	Title     string
	History   []ai.Message // 新会话的全部消息（运行时用它发 session_loaded）
	Text      string       // fork 时那条用户消息的文字（clone 时为空），前端放回输入框
}

// Forker 从当前会话分出一个新会话（pi 的 fork / clone）：
//   - clone 为 false：新会话只有指定的用户消息之前的内容，那条消息的文字交给前端，改一改再发；
//   - clone 为 true：复制当前的整条对话。
//
// 原会话不变。和 Brancher 的区别：Branch 在同一个会话文件里换一条路线，Fork 得到一个独立的会话。
// 运行时保证调用时没有 Run 在跑。
type Forker interface {
	Fork(userMessageTimestamp int64, clone bool) (ForkResult, error)
}

// ErrNotRunning 是 Queuer 在没有运行时返回的错误。
var ErrNotRunning = errors.New("not running")

// BranchResult 是分支的结果。
type BranchResult struct {
	Text     string       // 那条用户消息的文字，前端放回输入框，用户改一改再发
	Messages []ai.Message // 分支之后的全部消息（运行时用它发 session_loaded）
}

// UsageReporter 提供整个会话的用量，包括不在当前路径上、或已经不发给模型的消息（pi 的 getSessionStats）。
// 运行时用它给 session_loaded 填 usage / compactionUsage。
type UsageReporter interface {
	SessionUsage() (total ai.Usage, compactions []ai.Usage)
}

// TaskTimer 提供当前路径上每个任务的用时（goPi 扩展）：键是开始任务的用户消息的 timestamp，值是毫秒。
// 运行时用它给 session_loaded 填 taskDurations，恢复的会话也能显示"用时"。
type TaskTimer interface {
	TaskDurations() map[int64]int64
}

// TranscriptReader 返回界面要显示的完整历史。事件日志太长时，运行时用它生成一个 session_loaded 快照，
// 丢掉旧事件（goPi 扩展，pi 没有事件日志）。
type TranscriptReader interface {
	Transcript() []ai.Message
}

// ContextReloader 在空闲时重新读取 AGENTS.md / CLAUDE.md 并重建 system prompt（pi 的 /reload 里重载资源的部分）。
type ContextReloader interface {
	ReloadContextFiles() ([]string, error)
}

// SessionArchiver 读写会话的归档状态（goPi 扩展）。
type SessionArchiver interface {
	Archived() bool
	SetArchived(archived bool) error
}

// ModelChoice 是一个会话用的模型：服务商 ID、模型 ID、思考强度（已经按模型能力调整过）。
// Label 是显示用的名字（"DeepSeek · deepseek-flash"）。
type ModelChoice struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
	Label         string `json:"label,omitempty"`
}

// ModelSelector 是每个会话可以单独选模型的 Runner（pi 的 AgentSession.setModel / setThinkingLevel）。
// 选择从下一次运行开始生效，正在进行的运行不受影响。SelectModel 里 Provider 和 Model 为空表示只改思考强度，
// ThinkingLevel 为空表示不改；persist 为 true 时同时存成新会话的默认值（pi 的 options.persist）。
type ModelSelector interface {
	CurrentModel() ModelChoice
	SelectModel(c ModelChoice, persist bool) error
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
