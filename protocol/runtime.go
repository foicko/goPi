package protocol

// 运行时（CLI、Web 服务）这一侧共用的东西：运行时自己发出的三种事件，以及审批的通用逻辑。
//
// agent 只知道 RunIO.Approve 这一个函数；"这个工具要不要问""用户已经选过总是允许""弹窗前后发事件"
// 这些都是运行时的事，CLI 和 Web 只是"怎么问用户"不一样（终端里读一行 / 浏览器里弹窗等 POST），
// 所以把相同的部分写成 ApprovalGate，两边只提供 Ask。

import (
	"context"
	"encoding/json"
	"sync"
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
