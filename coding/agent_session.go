package coding

import (
	"context"
	"errors"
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
	conflictFile              string
	overflowRecoveryAttempted bool
	// Only the active Run or Compact accesses the last ordinary model request.
	lastModelRequest *compaction.RequestSnapshot
	retryCancel      chan struct{}
	busy             bool
	titleClaimed     bool

	queueMu       sync.Mutex
	runIO         *protocol.RunIO
	queueLabels   map[*ai.UserMessage]string
	queueOriginal map[*ai.UserMessage]protocol.ReturnedPrompt
}

// Runtime contains the operations affected by per-session model settings.
// The underlying AgentSession owns all other session behavior.
type Runtime interface {
	protocol.Runner
	Core() *AgentSession
	GenerateTitle(context.Context) (string, error)
	Compact(context.Context, string, protocol.RunIO) error
	SessionStats() protocol.SessionStats
	Fork(entryID string, clone bool) (Runtime, string, error)
}

var _ Runtime = (*AgentSession)(nil)

func (s *AgentSession) Core() *AgentSession { return s }

type sessionMessage struct {
	message   ai.Message
	runPrompt *ai.UserMessage
}

func (m sessionMessage) appendTo(sm *session.Manager) (string, error) {
	if m.runPrompt != nil {
		return sm.AppendRunPrompt(m.runPrompt)
	}
	return sm.AppendMessage(m.message)
}

func NewSession(o Options, sm *session.Manager, retry ai.RetryPolicy) (*AgentSession, error) {
	if sm == nil {
		sm = session.InMemory(o.Cwd)
	}
	ctx := sm.BuildSessionContext()
	saved := o
	saved.Messages = nil
	saved.SessionID = ""
	o.Messages = ctx.Messages
	o.SessionID = sm.ID()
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
		opts := s.prompt
		s.mu.Unlock()
		s.agent.SetSystemPrompt(BuildSystemPrompt(opts))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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

// FlushPending must succeed before the host releases its reference to this session.
func (s *AgentSession) FlushPending() error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	return s.flushPending()
}

func (s *AgentSession) prepareOperation() error {
	if s.conflictFile != "" {
		return fmt.Errorf("请打开冲突副本 %s 或切换会话", s.conflictFile)
	}
	return s.flushPending()
}

func (s *AgentSession) hydrateContext() error {
	hydrated, err := s.session.HydrateContext()
	if err != nil {
		return err
	}
	if hydrated {
		return s.agent.SetMessages(s.session.BuildSessionContext().Messages)
	}
	return nil
}

func (s *AgentSession) flushPending() error {
	for len(s.unsaved) > 0 {
		if _, err := s.unsaved[0].appendTo(s.session); err != nil {
			if errors.Is(err, session.ErrChanged) {
				return s.saveConflict()
			}
			return fmt.Errorf("仍有会话记录未保存，已保留当前会话。请检查文件权限或其他进程的写入冲突：%w", err)
		}
		s.unsaved[0] = sessionMessage{}
		s.unsaved = s.unsaved[1:]
	}
	s.unsaved = nil
	return nil
}

// Keep the live session identity stable until the host explicitly switches.
func (s *AgentSession) saveConflict() error {
	branch, err := s.session.CreateBranchedSession(s.session.LeafID())
	if err != nil {
		return fmt.Errorf("无法保存冲突副本，已保留待写记录：%w", err)
	}
	for _, record := range s.unsaved {
		if _, err = record.appendTo(branch); err != nil {
			return fmt.Errorf("未能保存冲突副本，已保留待写记录：%w", errors.Join(err, session.Delete(branch.File())))
		}
	}
	s.unsaved = nil
	s.conflictFile = branch.File()
	_, _ = branch.AppendSessionInfo("冲突恢复 · " + s.session.SessionName())
	return fmt.Errorf("会话已被其他进程修改，未保存消息已另存至 %s。请从会话列表打开该副本或切换会话", s.conflictFile)
}

func (s *AgentSession) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	s.mu.Lock()
	s.lastAssistant, s.persistErr = nil, nil
	s.mu.Unlock()
	if err := s.prepareOperation(); err != nil {
		return err
	}
	if err := s.hydrateContext(); err != nil {
		return err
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
			s.mu.Lock()
			record := sessionMessage{message: end.Message}
			if startsRun {
				record.runPrompt, _ = end.Message.(*ai.UserMessage)
				startsRun = false
			}
			if s.persistErr == nil {
				id, err := record.appendTo(s.session)
				if err != nil {
					s.persistErr = err
					cancel()
				} else if end.Message.Role() == ai.RoleUser {
					end.EntryID = id
					ev = end
				}
			}
			if s.persistErr != nil {
				s.unsaved = append(s.unsaved, record)
			}
			s.mu.Unlock()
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
	if err := ctx.Err(); err != nil {
		return err
	}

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
		// ClearQueue can win the race with a late continuation.
		if err := s.agent.Continue(ctx, io); err != nil && !errors.Is(err, agent.ErrNoQueuedMessages) {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if errors.Is(s.persistErr, session.ErrChanged) {
		return s.saveConflict()
	}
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
	if !policy.Enabled || s.retryAttempt >= policy.MaxRetries {
		s.mu.Unlock()
		return false
	}
	attempt := s.retryAttempt + 1
	s.mu.Unlock()
	delay, ok := ai.AssistantRetryDelay(policy, attempt, msg)
	if !ok || !s.omitAttempt(msg) {
		return false
	}
	cancelled := make(chan struct{})
	s.mu.Lock()
	s.retryAttempt = attempt
	s.retryCancel = cancelled
	s.mu.Unlock()

	errMsg := msg.ErrorMessage
	if errMsg == "" {
		errMsg = "Unknown error"
	}
	emit(io, protocol.AutoRetryStartEvent{Attempt: attempt, MaxAttempts: policy.MaxRetries, DelayMs: delay.Milliseconds(), ErrorMessage: errMsg})

	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	case <-cancelled:
	}
	s.mu.Lock()
	retry := s.retryCancel != nil && ctx.Err() == nil
	s.retryCancel = nil
	s.mu.Unlock()
	if !retry {
		s.finishCancelledRetry(io)
	}
	return retry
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
