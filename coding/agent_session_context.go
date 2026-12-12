package coding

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

var ErrMessageNotFound = protocol.ErrBranchMessageNotFound

func (s *AgentSession) SetCompactionSettings(c compaction.Settings) {
	s.mu.Lock()
	s.compaction = c
	s.mu.Unlock()
}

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
			emit(io, protocol.CompactionStartEvent{Reason: protocol.CompactionOverflow})
			emit(io, protocol.CompactionEndEvent{Reason: protocol.CompactionOverflow, ErrorMessage: msg})
			return false
		}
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
		tokens = compaction.EstimateSessionContextTokens(s.session.GetBranch("")).Tokens
	} else {
		tokens = compaction.CalculateContextTokens(msg.Usage)
	}
	if compaction.ShouldCompact(tokens, model.ContextWindow, c) {
		s.runAutoCompaction(ctx, io, protocol.CompactionThreshold, false)
	}
	return false
}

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

func (s *AgentSession) compactWith(ctx context.Context, io protocol.RunIO, p *compaction.Preparation, reason, instructions string, willRetry bool) bool {
	res, err := s.compactAndAppend(ctx, s.summarizer(), p, instructions)
	if err == nil {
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
