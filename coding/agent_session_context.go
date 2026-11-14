package coding

// AgentSession 的上下文管理：压缩和分支。对应 pi 的 agent-session.ts：
//
//	SetCompactionSettings ← settingsManager.getCompactionSettings
//	Compact               ← compact()（手动压缩，/compact）
//	checkCompaction       ← _checkCompaction（运行结束后：超长 → 压缩并重试；超过阈值 → 压缩）
//	checkBeforePrompt     ← prompt() 里发消息前的那次检查
//	runAutoCompaction     ← _runAutoCompaction
//	Branch                ← /tree 里选中一条用户消息（navigateTree 不带摘要的情况）
//
// 什么时候压缩（pi 的三处，goPi 移植了其中两处）：
//  1. 发新消息之前（checkBeforePrompt）；
//  2. 一次运行结束之后（checkCompaction）：模型报上下文超长时压缩，然后重跑那一回合；超过阈值时只压缩；
//  3. pi 还在一次运行的两个回合之间检查（prepareNextTurn 钩子），goPi 的 agent 循环没有这个钩子，没有移植。
//     一次运行里工具结果太多、真的超长了，会走第 2 处的"超长 → 压缩 → 重试"。

import (
	"context"
	"errors"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

var (
	_ protocol.Compactor = (*AgentSession)(nil)
	_ protocol.Brancher  = (*AgentSession)(nil)
)

// ErrMessageNotFound：Branch 找不到那条用户消息（不在当前的对话路径上）。
var ErrMessageNotFound = errors.New("no user message with this timestamp on the current branch")

// SetCompactionSettings 换压缩的设置（默认是 compaction.DefaultSettings）。
func (s *AgentSession) SetCompactionSettings(c compaction.Settings) {
	s.mu.Lock()
	s.compaction = c
	s.mu.Unlock()
}

// begin / end 标记"正在运行或压缩"。
func (s *AgentSession) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return false
	}
	s.busy = true
	return true
}

func (s *AgentSession) end() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }

func (s *AgentSession) settings() compaction.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compaction
}

// summarizer 用当前的模型、思考强度和 provider 生成摘要。
func (s *AgentSession) summarizer() compaction.Summarizer {
	st := s.agent.State()
	return compaction.Summarizer{Model: st.Model, Provider: s.provider, ThinkingLevel: st.ThinkingLevel, Retry: s.retry}
}

// Compact 手动压缩（pi 的 compact，即 /compact）。customInstructions 让摘要侧重某些内容，可以为空。
// 发 compaction_start {manual} … compaction_end；没东西可压缩时 compaction_end 带错误信息。
func (s *AgentSession) Compact(ctx context.Context, customInstructions string, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	emit(io, protocol.CompactionStartEvent{Reason: protocol.CompactionManual})
	path := s.session.GetBranch("")
	p := compaction.PrepareCompaction(path, s.settings())
	if p == nil {
		msg := "Nothing to compact (session too small)"
		if len(path) > 0 && path[len(path)-1].Type == session.TypeCompaction {
			msg = "Already compacted"
		}
		emit(io, protocol.CompactionEndEvent{Reason: protocol.CompactionManual, ErrorMessage: msg})
		return nil
	}
	s.compactWith(ctx, io, p, protocol.CompactionManual, customInstructions, false)
	return nil
}

// checkBeforePrompt 发新消息前检查一次：上下文已经超过阈值就先压缩。
func (s *AgentSession) checkBeforePrompt(ctx context.Context, io protocol.RunIO) {
	st := s.agent.State()
	c := s.settings()
	if !c.Enabled || st.Model.ContextWindow <= 0 {
		return
	}
	tokens := compaction.EstimateSessionContextTokens(s.session.GetBranch("")).Tokens
	if compaction.ShouldCompact(tokens, st.Model.ContextWindow, c) {
		s.runAutoCompaction(ctx, io, protocol.CompactionThreshold, false)
	}
}

// checkCompaction 在一次运行结束后决定要不要压缩（pi 的 _checkCompaction）。返回 true 表示压缩之后要重跑这一回合。
//
//   - 被中断的不管：用户自己停的。
//   - 回复来自别的模型（中途换了模型）不管：旧模型的超长错误不代表新模型也超长。
//   - 回复比最新的压缩还早不管：那是压缩前的用量，已经过时了。
//   - 超长（模型报错，或者用量显示已经超过窗口）、或者还没到输出上限就被 length 截断：压缩。
//     回复本身失败了（不是 stop）就在压缩后重跑；但只重跑一次，再失败就报错，免得无限循环。
//   - 否则看上下文有没有超过"窗口减去预留"：超过就压缩，不重跑（这一回合已经好好完成了）。
func (s *AgentSession) checkCompaction(ctx context.Context, io protocol.RunIO, msg *ai.AssistantMessage) bool {
	c := s.settings()
	if !c.Enabled || msg.StopReason == ai.StopReasonAborted || ctx.Err() != nil {
		return false
	}
	model := s.agent.State().Model
	if msg.Provider != model.Provider || msg.Model != model.ID {
		return false
	}
	if last := s.session.LatestCompaction(); last != nil {
		if t, err := time.Parse(time.RFC3339Nano, last.Timestamp); err == nil && msg.Timestamp <= t.UnixMilli() {
			return false
		}
	}

	overflow := ai.IsContextOverflow(msg, model.ContextWindow)
	if overflow || ai.IsRecoverableLength(msg, model.MaxTokens) {
		willRetry := msg.StopReason != ai.StopReasonStop
		if !willRetry {
			return s.runAutoCompaction(ctx, io, protocol.CompactionOverflow, false)
		}
		s.mu.Lock()
		attempted := s.overflowRecoveryAttempted
		s.overflowRecoveryAttempted = true
		s.mu.Unlock()
		if attempted {
			msg := "Truncated response recovery failed after one compact-and-retry attempt."
			if overflow {
				msg = "Context overflow recovery failed after one compact-and-retry attempt. Try reducing context or switching to a larger-context model."
			}
			// pi 只发一个 compaction_end；goPi 的契约要求 start 和 end 成对，所以补一个 start。
			emit(io, protocol.CompactionStartEvent{Reason: protocol.CompactionOverflow})
			emit(io, protocol.CompactionEndEvent{Reason: protocol.CompactionOverflow, ErrorMessage: msg})
			return false
		}
		// 失败的回复从 agent 的历史里拿掉（会话文件里还在），压缩之后从它前面重新开始。
		s.dropLastAssistant(msg)
		return s.runAutoCompaction(ctx, io, protocol.CompactionOverflow, true)
	}

	if model.ContextWindow <= 0 {
		return false
	}
	var tokens int
	if msg.StopReason == ai.StopReasonError || compaction.CalculateContextTokens(msg.Usage) == 0 {
		// 出错的回复没有可信的用量：按会话估算。
		tokens = compaction.EstimateSessionContextTokens(s.session.GetBranch("")).Tokens
	} else {
		tokens = compaction.CalculateContextTokens(msg.Usage)
	}
	if compaction.ShouldCompact(tokens, model.ContextWindow, c) {
		s.runAutoCompaction(ctx, io, protocol.CompactionThreshold, false)
	}
	return false
}

// dropLastAssistant 把 msg 从 agent 的历史末尾拿掉（如果它在那里）。
func (s *AgentSession) dropLastAssistant(msg *ai.AssistantMessage) {
	if msgs := s.agent.State().Messages; len(msgs) > 0 && msgs[len(msgs)-1] == ai.Message(msg) {
		_ = s.agent.SetMessages(msgs[:len(msgs)-1])
	}
}

// runAutoCompaction 自动压缩（pi 的 _runAutoCompaction）。没什么可压缩时什么都不发、返回 false。
// 返回 true 表示压缩成功、而且要重跑失败的那一回合（willRetry）。
func (s *AgentSession) runAutoCompaction(ctx context.Context, io protocol.RunIO, reason string, willRetry bool) bool {
	p := compaction.PrepareCompaction(s.session.GetBranch(""), s.settings())
	if p == nil {
		return false
	}
	emit(io, protocol.CompactionStartEvent{Reason: reason})
	return s.compactWith(ctx, io, p, reason, "", willRetry)
}

// compactWith 生成摘要、写进会话文件、换掉 agent 的历史，最后发 compaction_end。成功且 willRetry 时返回 true。
func (s *AgentSession) compactWith(ctx context.Context, io protocol.RunIO, p *compaction.Preparation, reason, instructions string, willRetry bool) bool {
	res, err := s.summarizer().Compact(ctx, p, instructions)
	if err == nil {
		_, err = s.session.AppendCompaction(res.Summary, res.FirstKeptEntryID, res.TokensBefore, res.Details, &res.Usage)
	}
	if err == nil {
		// 之后的请求只发"摘要 + 保留的消息"：agent 的历史换成会话按压缩条目还原出来的上下文。
		msgs := s.session.BuildSessionContext().Messages
		if willRetry {
			// 会话文件里还留着那条超长失败的回复（只追加，不删）；重跑之前把它从末尾去掉，
			// 否则 agent.Continue 会拒绝"从一条 assistant 消息继续"。pi 用 context_edit 条目做同样的事。
			for len(msgs) > 0 {
				a, ok := msgs[len(msgs)-1].(*ai.AssistantMessage)
				if !ok || (a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonLength) {
					break
				}
				msgs = msgs[:len(msgs)-1]
			}
		}
		err = s.agent.SetMessages(msgs)
	}
	if err != nil {
		aborted := ctx.Err() != nil
		ev := protocol.CompactionEndEvent{Reason: reason, Aborted: aborted}
		if !aborted {
			ev.ErrorMessage = err.Error()
		}
		emit(io, ev)
		return false
	}
	emit(io, protocol.CompactionEndEvent{Reason: reason, Result: res, WillRetry: willRetry})
	return willRetry
}

// Branch 从某条用户消息重新开始（pi 的 /tree 选中一条用户消息）：叶子挪到这条消息的父条目，
// agent 的历史换成到那里为止的对话；那条消息的文字交回给前端，放进输入框让用户改了再发。
// 原来的那条路线还在会话文件里（树的另一个分支），没有删除任何东西。
//
// pi 在切换分支时还可以让模型把离开的那条路线总结一下带过来（branch_summary），goPi 没有移植。
func (s *AgentSession) Branch(userMessageTimestamp int64) (protocol.BranchResult, error) {
	s.mu.Lock()
	busy := s.busy
	s.mu.Unlock()
	if busy {
		return protocol.BranchResult{}, agent.ErrAlreadyRunning
	}
	path := s.session.GetBranch("")
	var target *session.Entry
	for i := len(path) - 1; i >= 0; i-- {
		if u, ok := path[i].Message.(*ai.UserMessage); ok && path[i].Type == session.TypeMessage && u.Timestamp == userMessageTimestamp {
			target = path[i]
			break
		}
	}
	if target == nil {
		return protocol.BranchResult{}, ErrMessageNotFound
	}
	if target.ParentID == "" {
		s.session.ResetLeaf()
	} else if err := s.session.Branch(target.ParentID); err != nil {
		return protocol.BranchResult{}, err
	}
	msgs := s.session.BuildSessionContext().Messages
	if err := s.agent.SetMessages(msgs); err != nil {
		return protocol.BranchResult{}, err
	}
	return protocol.BranchResult{Text: userText(target.Message.(*ai.UserMessage)), Messages: msgs}, nil
}

func userText(u *ai.UserMessage) string {
	var out string
	for _, c := range u.Content {
		if t, ok := c.(ai.TextContent); ok {
			out += t.Text
		}
	}
	return out
}
