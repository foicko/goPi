package coding

import (
	"errors"
	"unicode/utf8"

	"gopi/agent"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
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

// Cwd is the workspace directory the session's tools run in.
func (s *AgentSession) Cwd() string {
	if s.opts.Env != nil {
		return s.opts.Env.Cwd()
	}
	if s.opts.Cwd != "" {
		return s.opts.Cwd
	}
	return s.session.Cwd()
}

func (s *AgentSession) SessionName() string { return s.session.SessionName() }

func (s *AgentSession) SetSessionName(name string) error {
	_, err := s.session.AppendSessionInfo(name)
	return err
}

func (s *AgentSession) SetArchived(archived bool) error {
	_, err := s.session.AppendArchived(archived)
	return err
}

func (s *AgentSession) SessionStats() protocol.SessionStats {
	st, path := s.session.StatsWithBranch()
	count, compactions := 0, 0
	for _, e := range path {
		if e.HasMessage() {
			count++
		}
		if e.Type == session.TypeCompaction {
			compactions++
		}
	}
	est := compaction.EstimateSessionContextTokens(path)
	system := s.systemTokens()
	if est.LastUsageIndex < 0 && est.Tokens > 0 {
		// Without a reported usage the estimate covers messages only.
		est.Tokens += system
	}
	s.mu.Lock()
	autoCompaction, autoRetry, reserve := s.compaction.Enabled, s.retry.Enabled, s.compaction.ReserveTokens
	s.mu.Unlock()
	return protocol.SessionStats{
		BranchMessages: count,
		SessionFile:    st.SessionFile, SessionID: st.SessionID,
		UserMessages: st.UserMessages, AssistantMessages: st.AssistantMessages,
		ToolCalls: st.ToolCalls, ToolResults: st.ToolResults, TotalMessages: st.TotalMessages,
		Tokens: st.Tokens, ContextTokens: est.Tokens, ContextWindow: s.agent.Model().ContextWindow,
		SystemTokens: system, ReserveTokens: reserve, Compactions: compactions,
		AutoCompaction: autoCompaction, AutoRetry: autoRetry,
	}
}

// systemTokens estimates the fixed part of every request: about four
// characters per token for prose and three for JSON schemas.
func (s *AgentSession) systemTokens() int {
	st := s.agent.State()
	n := utf8.RuneCountInString(st.SystemPrompt) / 4
	for _, t := range st.Tools {
		n += (len(t.Name) + len(t.Description) + len(t.Parameters)) / 3
	}
	return n
}

func (s *AgentSession) Fork(entryID string, clone bool) (Runtime, string, error) {
	if !s.begin() {
		return nil, "", agent.ErrAlreadyRunning
	}
	defer s.end()
	if err := s.prepareOperation(); err != nil {
		return nil, "", err
	}
	leaf, text := s.session.LeafID(), ""
	if clone {
		if leaf == "" {
			return nil, "", errors.New("Cannot clone session: no current entry selected")
		}
	} else {
		target, parent := s.session.BranchUser(entryID)
		if target == nil {
			return nil, "", ErrMessageNotFound
		}
		leaf, text = parent, userText(target)
	}
	sm, err := s.session.CreateBranchedSession(leaf)
	if err != nil {
		return nil, "", err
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
		return nil, "", err
	}
	ns.SetCompactionSettings(comp)
	return ns, text, nil
}
