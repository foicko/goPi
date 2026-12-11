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
// 什么时候压缩：
//  1. 发新消息之前（checkBeforePrompt）；
//  2. 一次运行结束之后（checkCompaction）：模型报上下文超长时压缩，然后重跑那一回合；超过阈值时只压缩；
//  3. 工具结果写入会话之后、下一回合开始之前（compactBeforeNextTurn）。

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
var ErrMessageNotFound = protocol.ErrBranchMessageNotFound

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
	return s.summarizerFor(st.Model, st.ThinkingLevel)
}

func (s *AgentSession) summarizerFor(model ai.Model, reasoning ai.ThinkingLevel) compaction.Summarizer {
	s.mu.Lock()
	retry := s.retry
	s.mu.Unlock()
	return compaction.Summarizer{
		Model: model, Provider: s.provider, ThinkingLevel: reasoning,
		Retry: retry, LastRequest: s.lastModelRequest,
	}
}

// Compact 手动压缩（pi 的 compact，即 /compact）。customInstructions 让摘要侧重某些内容，可以为空。
// 发 compaction_start {manual} … compaction_end；没东西可压缩时 compaction_end 带错误信息。
func (s *AgentSession) Compact(ctx context.Context, customInstructions string, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	if len(s.unsaved) > 0 {
		return errors.New("请先继续会话以补写上次未保存的记录")
	}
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
	if p := s.prepareThresholdCompaction(st.Model); p != nil {
		emit(io, protocol.CompactionStartEvent{Reason: protocol.CompactionThreshold})
		s.compactWith(ctx, io, p, protocol.CompactionThreshold, "", false)
	}
}

func (s *AgentSession) prepareThresholdCompaction(model ai.Model) *compaction.Preparation {
	c := s.settings()
	if !c.Enabled || model.ContextWindow <= 0 {
		return nil
	}
	path := s.session.GetBranch("")
	tokens := compaction.EstimateSessionContextTokens(path).Tokens
	if compaction.ShouldCompact(tokens, model.ContextWindow, c) {
		return compaction.PrepareCompaction(path, c)
	}
	return nil
}

func (s *AgentSession) compactBeforeNextTurn(ctx context.Context, io protocol.RunIO, model ai.Model, reasoning ai.ThinkingLevel) []ai.Message {
	p := s.prepareThresholdCompaction(model)
	if p == nil {
		return nil
	}
	const reason = protocol.CompactionThreshold
	emit(io, protocol.CompactionStartEvent{Reason: reason})
	res, err := s.compactAndAppend(ctx, s.summarizerFor(model, reasoning), p, "")
	emitCompactionEnd(ctx, io, reason, res, err, false)
	if err != nil {
		return nil
	}
	return s.session.BuildSessionContext().Messages
}

// checkCompaction 在一次运行结束后决定要不要压缩（pi 的 _checkCompaction）。返回 true 表示压缩之后要重跑这一回合。
//
//   - 被中断的不管：用户自己停的。
//   - 回复来自别的模型（中途换了模型）不管：旧模型的超长错误不代表新模型也超长。
//   - 回复比最新的压缩还早不管：那是压缩前的用量，已经过时了（pi 的 assistantIsFromBeforeCompaction）。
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
		if !s.omitAttempt(msg) {
			return false
		}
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

// runAutoCompaction 自动压缩（pi 的 _runAutoCompaction）。没什么可压缩时什么都不发、返回 false。
// 返回 true 表示压缩成功、而且要重跑失败的那一回合（willRetry）。
func (s *AgentSession) runAutoCompaction(ctx context.Context, io protocol.RunIO, reason string, willRetry bool) bool {
	p := compaction.PrepareCompaction(s.session.GetBranch(""), s.settings())
	if p == nil {
		if reason == protocol.CompactionOverflow && willRetry {
			emit(io, protocol.CompactionStartEvent{Reason: reason})
			emit(io, protocol.CompactionEndEvent{Reason: reason, ErrorMessage: "没有可压缩的前文。请缩短输入或选择上下文窗口更大的模型。"})
		}
		return false
	}
	emit(io, protocol.CompactionStartEvent{Reason: reason})
	return s.compactWith(ctx, io, p, reason, "", willRetry)
}

// compactWith 生成摘要、写进会话文件、换掉 agent 的历史，最后发 compaction_end。成功且 willRetry 时返回 true。
func (s *AgentSession) compactWith(ctx context.Context, io protocol.RunIO, p *compaction.Preparation, reason, instructions string, willRetry bool) bool {
	res, err := s.compactAndAppend(ctx, s.summarizer(), p, instructions)
	if err == nil {
		// 之后的请求只发"摘要 + 保留的消息"：agent 的历史换成会话按压缩条目还原出来的上下文。
		err = s.agent.SetMessages(s.session.BuildSessionContext().Messages)
	}
	emitCompactionEnd(ctx, io, reason, res, err, willRetry)
	return err == nil && willRetry
}

func (s *AgentSession) compactAndAppend(ctx context.Context, summarizer compaction.Summarizer, p *compaction.Preparation, instructions string) (compaction.Result, error) {
	res, err := summarizer.Compact(ctx, p, instructions)
	if err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	_, err = s.session.AppendCompaction(res.Summary, res.FirstKeptEntryID, res.TokensBefore, res.Details, &res.Usage)
	return res, err
}

func emitCompactionEnd(ctx context.Context, io protocol.RunIO, reason string, res compaction.Result, err error, willRetry bool) {
	if err != nil {
		aborted := ctx.Err() != nil
		ev := protocol.CompactionEndEvent{Reason: reason, Aborted: aborted}
		if !aborted {
			ev.ErrorMessage = err.Error()
		}
		emit(io, ev)
		return
	}
	emit(io, protocol.CompactionEndEvent{Reason: reason, Result: res, WillRetry: willRetry})
}

// Branch 从某条用户消息重新开始（pi 的 /tree 选中一条用户消息）：叶子挪到这条消息的父条目，
// agent 的历史换成到那里为止的对话；那条消息的文字交回给前端，放进输入框让用户改了再发。
// 原来的那条路线还在会话文件里（树的另一个分支），没有删除任何东西。
//
// pi 在切换分支时还可以让模型把离开的那条路线总结一下带过来（branch_summary），goPi 没有移植。
func (s *AgentSession) Branch(userMessageTimestamp int64) (protocol.BranchResult, error) {
	if !s.begin() {
		return protocol.BranchResult{}, agent.ErrAlreadyRunning
	}
	defer s.end()
	if len(s.unsaved) > 0 {
		return protocol.BranchResult{}, errors.New("请先继续会话以补写上次未保存的记录")
	}
	target := findUserEntry(s.session.GetBranch(""), userMessageTimestamp)
	if target == nil {
		return protocol.BranchResult{}, ErrMessageNotFound
	}
	if target.ParentID == "" {
		s.session.ResetLeaf()
	} else if err := s.session.Branch(target.ParentID); err != nil {
		return protocol.BranchResult{}, err
	}
	state := s.session.BuildSessionContext()
	if err := s.agent.SetMessages(state.Messages); err != nil {
		return protocol.BranchResult{}, err
	}
	s.recordedModel = session.ModelRef{}
	if state.Model != nil {
		s.recordedModel = *state.Model
	}
	s.recordedThinking = state.ThinkingLevel
	return protocol.BranchResult{Text: userText(target.Message.(*ai.UserMessage)), Messages: s.session.Transcript()}, nil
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
