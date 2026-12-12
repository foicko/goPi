package coding

import (
	"context"
	"fmt"
	"sync"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

type AgentSession struct {
	agent         *agent.Agent
	session       *session.Manager
	retry         ai.RetryPolicy
	provider      ai.Provider
	compaction    compaction.Settings
	prompt        SystemPromptOptions
	opts          Options
	loadResources func() Resources
	skills        []Skill
	templates     []PromptTemplate

	mu                        sync.Mutex
	retryAttempt              int
	lastAssistant             *ai.AssistantMessage
	recordedModel             session.ModelRef
	recordedThinking          string
	persistErr                error
	unsaved                   []sessionMessage
	overflowRecoveryAttempted bool
	// Only the active Run or Compact accesses the last ordinary model request.
	lastModelRequest *compaction.RequestSnapshot
	retryCancel      chan struct{}
	busy             bool

	queueMu sync.Mutex
	runIO   *protocol.RunIO
	queued  []queuedMessage
}

var _ protocol.Runner = (*AgentSession)(nil)

type sessionMessage struct {
	message   ai.Message
	runPrompt *ai.UserMessage
}

func (m sessionMessage) appendTo(sm *session.Manager) error {
	if m.runPrompt != nil {
		_, err := sm.AppendRunPrompt(m.runPrompt)
		return err
	}
	_, err := sm.AppendMessage(m.message)
	return err
}

func NewSession(o Options, sm *session.Manager, retry ai.RetryPolicy) (*AgentSession, error) {
	if sm == nil {
		sm = session.InMemory(o.Cwd)
	}
	ctx := sm.BuildSessionContext()
	saved := o
	saved.Messages = nil
	o.Messages = ctx.Messages
	a, prompt, err := newAgent(o, newSessionMessageTool(sm))
	if err != nil {
		return nil, err
	}
	s := &AgentSession{agent: a, session: sm, retry: retry, provider: o.Provider, compaction: compaction.DefaultSettings,
		prompt: prompt, opts: saved, loadResources: o.LoadResources, skills: o.Skills, templates: o.PromptTemplates,
		recordedThinking: ctx.ThinkingLevel}
	if ctx.Model != nil {
		s.recordedModel = *ctx.Model
	}
	return s, nil
}

func (s *AgentSession) Agent() *agent.Agent { return s.agent }

func (s *AgentSession) Session() *session.Manager { return s.session }

func (s *AgentSession) History() session.History { return s.session.History() }

func (s *AgentSession) SessionUsage() (ai.Usage, []ai.Usage) { return s.session.Usage() }

func (s *AgentSession) TaskDurations() map[int64]int64 { return s.session.TaskDurations() }

func (s *AgentSession) Transcript() []ai.Message { return s.session.Transcript() }

func (s *AgentSession) HistoryEntries() []session.HistoryEntry { return s.session.HistoryEntries() }

func (s *AgentSession) ReloadContextFiles() ([]string, error) {
	if !s.begin() {
		return nil, agent.ErrAlreadyRunning
	}
	defer s.end()
	if s.loadResources != nil {
		r := s.loadResources()
		s.mu.Lock()
		s.prompt.ContextFiles, s.prompt.Skills = r.ContextFiles, r.Skills
		s.prompt.Preamble, s.prompt.CustomPrompt, s.prompt.AppendSystemPrompt = r.Preamble, r.SystemPrompt, r.AppendSystemPrompt
		s.skills, s.templates = r.Skills, r.PromptTemplates
		s.mu.Unlock()
		s.agent.SetSystemPrompt(BuildSystemPrompt(s.prompt))
	}
	paths := make([]string, 0, len(s.prompt.ContextFiles))
	for _, file := range s.prompt.ContextFiles {
		paths = append(paths, file.Path)
	}
	return paths, nil
}

func (s *AgentSession) ApplySystemPrompt(preamble, custom, appendText string) {
	s.mu.Lock()
	s.prompt.Preamble = preamble
	s.prompt.CustomPrompt = custom
	s.prompt.AppendSystemPrompt = appendText
	opts := s.prompt
	s.mu.Unlock()
	s.agent.SetSystemPrompt(BuildSystemPrompt(opts))
}

func (s *AgentSession) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	s.mu.Lock()
	s.lastAssistant, s.persistErr = nil, nil
	s.mu.Unlock()
	for len(s.unsaved) > 0 {
		if err := s.unsaved[0].appendTo(s.session); err != nil {
			return fmt.Errorf("上次的会话记录仍无法保存，请检查目录权限或重新打开会话：%w", err)
		}
		s.unsaved = s.unsaved[1:]
	}
	if err := s.recordSettings(); err != nil {
		return err
	}
	if req.Prompt != nil {
		req.Prompt = s.prepareUserMessage(req.Prompt)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := io.Emit
	startsRun := true
	io.Emit = func(ev any) {
		if end, ok := ev.(agent.MessageEnd); ok {
			record := sessionMessage{message: end.Message}
			if startsRun {
				record.runPrompt, _ = end.Message.(*ai.UserMessage)
				startsRun = false
			}
			if s.persistErr != nil {
				s.unsaved = append(s.unsaved, record)
			} else {
				if err := record.appendTo(s.session); err != nil {
					s.persistErr = err
					s.unsaved = append(s.unsaved, record)
					cancel()
				}
			}
		}
		if output != nil {
			output(ev)
		}
	}
	observeRequest := io.OnModelRequest
	io.OnModelRequest = func(model ai.Model, conv ai.Context, opts ai.StreamOptions) {
		s.lastModelRequest = compaction.SnapshotRequest(model, conv, opts)
		if observeRequest != nil {
			observeRequest(model, conv, opts)
		}
	}
	io.PrepareNextTurn = func(ctx context.Context, model ai.Model, reasoning ai.ThinkingLevel) []ai.Message {
		return s.compactBeforeNextTurn(ctx, io, model, reasoning)
	}

	unsubscribe := s.agent.Subscribe(func(ev agent.Event) { s.handleEvent(ev, io) })
	defer unsubscribe()
	s.openQueue(io)
	defer s.closeQueue(ctx, true)

	s.checkBeforePrompt(ctx, io)

	if err := s.agent.Run(ctx, req, io); err != nil {
		return err
	}
	for {
		for s.handlePostAgentRun(ctx, io) {
			if err := s.agent.Continue(ctx, io); err != nil {
				return err
			}
		}
		if s.closeQueue(ctx, false) {
			break
		}
		if err := s.agent.Continue(ctx, io); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.persistErr != nil {
		return fmt.Errorf("本轮会话未完整保存。已有的工具操作可能已生效，继续发送时会先尝试补写记录：%w", s.persistErr)
	}
	return nil
}

func (s *AgentSession) handleEvent(ev agent.Event, io protocol.RunIO) {
	if start, ok := ev.(agent.MessageStart); ok {
		if start.Message.Role() == ai.RoleUser {
			s.mu.Lock()
			s.overflowRecoveryAttempted = false
			s.mu.Unlock()
		}
		s.dequeue(start.Message, io)
		return
	}
	end, ok := ev.(agent.MessageEnd)
	if !ok {
		return
	}
	a, ok := end.Message.(*ai.AssistantMessage)
	if !ok {
		return
	}
	s.mu.Lock()
	s.lastAssistant = a
	if a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonLength {
		s.overflowRecoveryAttempted = false
	}
	succeeded := a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonAborted && s.retryAttempt > 0
	attempt := s.retryAttempt
	if succeeded {
		s.retryAttempt = 0
	}
	s.mu.Unlock()
	if succeeded && io.Emit != nil {
		io.Emit(protocol.AutoRetryEndEvent{Success: true, Attempt: attempt})
	}
}

func (s *AgentSession) recordSettings() error {
	st := s.agent.State()
	model := session.ModelRef{Provider: st.Model.Provider, ModelID: st.Model.ID}
	s.mu.Lock()
	defer s.mu.Unlock()
	if model != s.recordedModel {
		if _, err := s.session.AppendModelChange(model.Provider, model.ModelID); err != nil {
			return err
		}
		s.recordedModel = model
	}
	if level := string(st.ThinkingLevel); level != s.recordedThinking {
		if _, err := s.session.AppendThinkingLevelChange(level); err != nil {
			return err
		}
		s.recordedThinking = level
	}
	return nil
}

func (s *AgentSession) handlePostAgentRun(ctx context.Context, io protocol.RunIO) bool {
	s.mu.Lock()
	msg := s.lastAssistant
	s.lastAssistant = nil
	s.mu.Unlock()
	if ctx.Err() != nil {
		s.finishCancelledRetry(io)
		return false
	}
	if msg == nil {
		return false
	}
	if s.isRetryableError(msg) && s.prepareRetry(ctx, io, msg) {
		return true
	}
	if ctx.Err() != nil {
		s.finishCancelledRetry(io)
		return false
	}
	s.mu.Lock()
	attempt := s.retryAttempt
	failed := msg.StopReason == ai.StopReasonError && attempt > 0
	if failed {
		s.retryAttempt = 0
	}
	s.mu.Unlock()
	if failed {
		emit(io, protocol.AutoRetryEndEvent{Success: false, Attempt: attempt, FinalError: msg.ErrorMessage})
	}
	return s.checkCompaction(ctx, io, msg)
}

func (s *AgentSession) isRetryableError(m *ai.AssistantMessage) bool {
	if ai.IsContextOverflow(m, s.agent.Model().ContextWindow) {
		return false
	}
	return ai.IsRetryableAssistantError(m)
}

func (s *AgentSession) prepareRetry(ctx context.Context, io protocol.RunIO, msg *ai.AssistantMessage) bool {
	s.mu.Lock()
	policy := s.retry
	s.mu.Unlock()
	if !policy.Enabled {
		return false
	}
	s.mu.Lock()
	if s.retryAttempt >= policy.MaxRetries {
		s.mu.Unlock()
		return false
	}
	attempt := s.retryAttempt + 1
	s.mu.Unlock()
	delay, ok := ai.AssistantRetryDelay(policy, attempt, msg)
	if !ok || !s.omitAttempt(msg) {
		return false
	}
	s.mu.Lock()
	s.retryAttempt = attempt
	s.mu.Unlock()

	errMsg := msg.ErrorMessage
	if errMsg == "" {
		errMsg = "Unknown error"
	}
	emit(io, protocol.AutoRetryStartEvent{Attempt: attempt, MaxAttempts: policy.MaxRetries, DelayMs: delay.Milliseconds(), ErrorMessage: errMsg})

	cancelled := make(chan struct{})
	s.mu.Lock()
	s.retryCancel = cancelled
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.retryCancel = nil
		s.mu.Unlock()
	}()
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		s.finishCancelledRetry(io)
		return false
	case <-cancelled:
		s.finishCancelledRetry(io)
		return false
	}
}

func (s *AgentSession) omitAttempt(msg *ai.AssistantMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.persistErr != nil {
		return false
	}
	s.persistErr = s.session.OmitAttempt(msg)
	if s.persistErr == nil {
		s.persistErr = s.agent.SetMessages(s.session.BuildSessionContext().Messages)
	}
	return s.persistErr == nil
}

func (s *AgentSession) finishCancelledRetry(io protocol.RunIO) {
	s.mu.Lock()
	attempt := s.retryAttempt
	s.retryAttempt = 0
	s.mu.Unlock()
	if attempt > 0 {
		emit(io, protocol.AutoRetryEndEvent{Success: false, Attempt: attempt, FinalError: "Retry cancelled"})
	}
}

func emit(io protocol.RunIO, ev any) {
	if io.Emit != nil {
		io.Emit(ev)
	}
}
