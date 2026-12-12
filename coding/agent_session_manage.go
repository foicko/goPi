package coding

import (
	"errors"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

var (
	_ protocol.RetryAborter    = (*AgentSession)(nil)
	_ protocol.SessionNamer    = (*AgentSession)(nil)
	_ protocol.SessionArchiver = (*AgentSession)(nil)
	_ protocol.StatsReporter   = (*AgentSession)(nil)
	_ protocol.Forker          = (*AgentSession)(nil)
)

func (s *AgentSession) SetAutoCompactionEnabled(on bool) {
	s.mu.Lock()
	s.compaction.Enabled = on
	s.mu.Unlock()
}

func (s *AgentSession) SetAutoRetryEnabled(on bool) {
	s.mu.Lock()
	s.retry.Enabled = on
	s.mu.Unlock()
}

func (s *AgentSession) AbortRetry() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retryCancel == nil {
		return false
	}
	close(s.retryCancel)
	s.retryCancel = nil
	return true
}

func (s *AgentSession) SessionName() string { return s.session.SessionName() }

func (s *AgentSession) SetSessionName(name string) error {
	_, err := s.session.AppendSessionInfo(name)
	return err
}

func (s *AgentSession) Archived() bool { return s.session.Archived() }

func (s *AgentSession) SetArchived(archived bool) error {
	_, err := s.session.AppendArchived(archived)
	return err
}

func (s *AgentSession) SessionStats() protocol.SessionStats {
	st, path := s.session.StatsWithBranch()
	count := 0
	for _, e := range path {
		if e.HasMessage() {
			count++
		}
	}
	est := compaction.EstimateSessionContextTokens(path)
	s.mu.Lock()
	autoCompaction, autoRetry, reserve := s.compaction.Enabled, s.retry.Enabled, s.compaction.ReserveTokens
	s.mu.Unlock()
	return protocol.SessionStats{
		BranchMessages: &count,
		SessionFile:    st.SessionFile, SessionID: st.SessionID,
		UserMessages: st.UserMessages, AssistantMessages: st.AssistantMessages,
		ToolCalls: st.ToolCalls, ToolResults: st.ToolResults, TotalMessages: st.TotalMessages,
		Tokens: st.Tokens, ContextTokens: est.Tokens, ContextWindow: s.agent.Model().ContextWindow,
		ReserveTokens: reserve, AutoCompaction: autoCompaction, AutoRetry: autoRetry,
	}
}

func (s *AgentSession) Fork(userMessageTimestamp int64, clone bool) (protocol.ForkResult, error) {
	if !s.begin() {
		return protocol.ForkResult{}, agent.ErrAlreadyRunning
	}
	defer s.end()
	if len(s.unsaved) > 0 {
		return protocol.ForkResult{}, errors.New("请先继续会话以补写上次未保存的记录")
	}
	leaf, text := s.session.LeafID(), ""
	if clone {
		if leaf == "" {
			return protocol.ForkResult{}, errors.New("Cannot clone session: no current entry selected")
		}
	} else {
		target := findUserEntry(s.session.GetBranch(""), userMessageTimestamp)
		if target == nil {
			return protocol.ForkResult{}, ErrMessageNotFound
		}
		leaf, text = target.ParentID, userText(target.Message.(*ai.UserMessage))
	}
	sm, err := s.session.CreateBranchedSession(leaf)
	if err != nil {
		return protocol.ForkResult{}, err
	}
	opts := s.opts
	s.mu.Lock()
	opts.ContextFiles, opts.Skills, opts.PromptTemplates = s.prompt.ContextFiles, s.skills, s.templates
	opts.Preamble, opts.SystemPrompt, opts.AppendSystemPrompt = s.prompt.Preamble, s.prompt.CustomPrompt, s.prompt.AppendSystemPrompt
	retry, comp := s.retry, s.compaction
	s.mu.Unlock()
	st := s.agent.State()
	opts.Model, opts.ThinkingLevel = st.Model, st.ThinkingLevel
	ns, err := NewSession(opts, sm, retry)
	if err != nil {
		return protocol.ForkResult{}, err
	}
	ns.SetCompactionSettings(comp)
	return protocol.ForkResult{Runner: ns, SessionID: sm.ID(), Title: forkTitle(sm), History: sm.Transcript(), Text: text}, nil
}

func findUserEntry(path []*session.Entry, ts int64) *session.Entry {
	for i := len(path) - 1; i >= 0; i-- {
		if u, ok := path[i].Message.(*ai.UserMessage); ok && path[i].Type == session.TypeMessage && u.Timestamp == ts {
			return path[i]
		}
	}
	return nil
}

func forkTitle(sm *session.Manager) string {
	if name := sm.SessionName(); name != "" {
		return name
	}
	for _, m := range sm.Transcript() {
		if u, ok := m.(*ai.UserMessage); ok {
			line, _, _ := strings.Cut(strings.TrimSpace(userText(u)), "\n")
			return line
		}
	}
	return ""
}
