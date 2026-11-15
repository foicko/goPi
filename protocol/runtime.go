package protocol

// 运行时（CLI、Web 服务）这一侧共用的东西：agent 之外发出的事件，以及审批的通用逻辑。
//
// agent 只知道 RunIO.Approve 这一个函数；"这个工具要不要问""用户已经选过总是允许""弹窗前后发事件"
// 这些都是运行时的事，CLI 和 Web 只是"怎么问用户"不一样（终端里读一行 / 浏览器里弹窗等 POST），
// 所以把相同的部分写成 ApprovalGate，两边只提供 Ask。

import (
	"context"
	"encoding/json"
	"sync"

	"gopi/ai"
)

// ToolApprovalRequestEvent：运行时开始等用户审批（契约里的 tool_approval_request）。
type ToolApprovalRequestEvent struct {
	ToolCallID string
	ToolName   string
	Args       json.RawMessage
}

func (e ToolApprovalRequestEvent) MarshalJSON() ([]byte, error) {
	args := e.Args
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return json.Marshal(struct {
		Type       string          `json:"type"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		Args       json.RawMessage `json:"args"`
	}{ToolApprovalRequest, e.ToolCallID, e.ToolName, args})
}

// ToolApprovalResolvedEvent：用户做出了决定，或者等待时被中断（Decision 为 aborted）。
type ToolApprovalResolvedEvent struct {
	ToolCallID string
	ToolName   string
	Decision   Decision
}

func (e ToolApprovalResolvedEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string   `json:"type"`
		ToolCallID string   `json:"toolCallId"`
		ToolName   string   `json:"toolName"`
		Decision   Decision `json:"decision"`
	}{ToolApprovalResolved, e.ToolCallID, e.ToolName, e.Decision})
}

// AgentSettledEvent：Run 返回之后，运行彻底结束（pi 的 agent_settled）。
// ErrorMessage 不为空、而前面没有对应的运行，表示 Run 一开始就失败了。
type AgentSettledEvent struct {
	Aborted      bool
	ErrorMessage string
}

func (e AgentSettledEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Aborted      bool   `json:"aborted"`
		ErrorMessage string `json:"errorMessage,omitempty"`
	}{AgentSettled, e.Aborted, e.ErrorMessage})
}

// AutoRetryStartEvent：第 Attempt 次重试，等 DelayMs 毫秒后开始（pi 的 auto_retry_start）。
// 发在失败的那次运行的 agent_end 之后、重试的那次运行的 agent_start 之前。
type AutoRetryStartEvent struct {
	Attempt      int
	MaxAttempts  int
	DelayMs      int64
	ErrorMessage string
}

func (e AutoRetryStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Attempt      int    `json:"attempt"`
		MaxAttempts  int    `json:"maxAttempts"`
		DelayMs      int64  `json:"delayMs"`
		ErrorMessage string `json:"errorMessage"`
	}{AutoRetryStart, e.Attempt, e.MaxAttempts, e.DelayMs, e.ErrorMessage})
}

// AutoRetryEndEvent：一轮重试结束（pi 的 auto_retry_end）。Success 为 true 表示某次重试拿到了正常的回复
// （在那条 assistant 消息的 message_end 之后马上发）；为 false 时 FinalError 说明原因
// （重试次数用完时是最后一次的错误，被中断时是 "Retry cancelled"）。Attempt 是一共重试了几次。
type AutoRetryEndEvent struct {
	Success    bool
	Attempt    int
	FinalError string
}

func (e AutoRetryEndEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string `json:"type"`
		Success    bool   `json:"success"`
		Attempt    int    `json:"attempt"`
		FinalError string `json:"finalError,omitempty"`
	}{AutoRetryEnd, e.Success, e.Attempt, e.FinalError})
}

// SessionLoadedEvent：从磁盘恢复了一个会话（goPi 扩展）。Messages 是恢复出来的全部消息，
// 前端在打开会话或切换分支时据此重建界面。
type SessionLoadedEvent struct {
	SessionID       string
	Messages        []ai.Message
	Usage           *ai.Usage
	CompactionUsage []ai.Usage
	// TaskDurations：每个任务的用时（毫秒），键是开始这个任务的用户消息的 timestamp（见 TaskTimer）。
	TaskDurations map[int64]int64
}

func (e SessionLoadedEvent) MarshalJSON() ([]byte, error) {
	msgs := e.Messages
	if msgs == nil {
		msgs = []ai.Message{}
	}
	return json.Marshal(struct {
		Type            string          `json:"type"`
		SessionID       string          `json:"sessionId"`
		Messages        []ai.Message    `json:"messages"`
		Usage           *ai.Usage       `json:"usage,omitempty"`
		CompactionUsage []ai.Usage      `json:"compactionUsage,omitempty"`
		TaskDurations   map[int64]int64 `json:"taskDurations,omitempty"`
	}{SessionLoaded, e.SessionID, msgs, e.Usage, e.CompactionUsage, e.TaskDurations})
}

// QueueUpdateEvent：插话 / 追加队列的当前内容（pi 的 queue_update，字段相同）。
// Discarded 是 goPi 加的：这次从队列里去掉、但没有送进对话的消息（运行被中断或出错结束时清空队列），
// 前端把它们放回输入框，和 pi 的 TUI 在中断时把排队的消息放回编辑器一样（restoreQueuedMessagesToEditor）。
type QueueUpdateEvent struct {
	Steering  []string
	FollowUp  []string
	Discarded []string
}

func (e QueueUpdateEvent) MarshalJSON() ([]byte, error) {
	nonNil := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	return json.Marshal(struct {
		Type      string   `json:"type"`
		Steering  []string `json:"steering"`
		FollowUp  []string `json:"followUp"`
		Discarded []string `json:"discarded,omitempty"`
	}{QueueUpdate, nonNil(e.Steering), nonNil(e.FollowUp), e.Discarded})
}

// CompactionStartEvent：开始压缩（pi 的 compaction_start）。
type CompactionStartEvent struct {
	Reason string
}

func (e CompactionStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	}{CompactionStart, e.Reason})
}

// CompactionEndEvent：压缩结束（pi 的 compaction_end）。成功时 Result 是压缩的结果（摘要、firstKeptEntryId、
// tokensBefore……）；失败时 Result 为 nil，ErrorMessage 说明原因；被中断时 Aborted 为 true。
// WillRetry 为 true 表示接下来会重试刚才因为上下文超长而失败的回合（紧跟着一次 agent_start）。
type CompactionEndEvent struct {
	Reason       string
	Result       any
	Aborted      bool
	WillRetry    bool
	ErrorMessage string
}

func (e CompactionEndEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Reason       string `json:"reason"`
		Result       any    `json:"result"`
		Aborted      bool   `json:"aborted"`
		WillRetry    bool   `json:"willRetry"`
		ErrorMessage string `json:"errorMessage,omitempty"`
	}{CompactionEnd, e.Reason, e.Result, e.Aborted, e.WillRetry, e.ErrorMessage})
}

// ApprovalGate 实现 RunIO.Approve 的通用部分：
//
//  1. Needs 说不用问的工具（例如 read），直接允许，不发事件；
//  2. 本会话里已经"总是允许"的工具，直接允许，不发事件（契约："已经总是允许的工具不发"）；
//  3. 否则发 tool_approval_request，调用 Ask 等用户，再发 tool_approval_resolved；
//     选了 always 就记住这个工具名。
//
// 一个 ApprovalGate 对应一个会话，可以被多次运行共用（"总是允许"在整个会话里有效）。
type ApprovalGate struct {
	// Needs 返回这个工具要不要问用户；nil 表示都要问。
	Needs func(toolName string) bool
	// Ask 真正去问用户，阻塞到有结果。ctx 被取消时应返回 ctx.Err()。
	Ask func(ctx context.Context, req ApprovalRequest) (Decision, error)

	mu     sync.Mutex
	always map[string]bool
}

// Approve 可以直接当作 RunIO.Approve；emit 是这次运行的 RunIO.Emit。
func (g *ApprovalGate) Approve(emit func(any)) ApproveFunc {
	return func(ctx context.Context, req ApprovalRequest) (Decision, error) {
		if g.Needs != nil && !g.Needs(req.ToolName) {
			return DecisionOnce, nil
		}
		g.mu.Lock()
		allowed := g.always[req.ToolName]
		g.mu.Unlock()
		if allowed {
			return DecisionOnce, nil
		}

		emit(ToolApprovalRequestEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Args: req.Args})
		decision, err := g.Ask(ctx, req)
		if err != nil || ctx.Err() != nil {
			emit(ToolApprovalResolvedEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Decision: DecisionAborted})
			if err == nil {
				err = ctx.Err()
			}
			return "", err
		}
		switch decision {
		case DecisionAlways:
			g.mu.Lock()
			if g.always == nil {
				g.always = map[string]bool{}
			}
			g.always[req.ToolName] = true
			g.mu.Unlock()
		case DecisionOnce, DecisionDeny:
		default:
			decision = DecisionDeny // 不认识的决定按拒绝处理：宁可多问，不能误放行
		}
		emit(ToolApprovalResolvedEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Decision: decision})
		return decision, nil
	}
}

// AlwaysAllowed 返回本会话里已经"总是允许"的工具名。
func (g *ApprovalGate) AlwaysAllowed() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for name := range g.always {
		out = append(out, name)
	}
	return out
}
