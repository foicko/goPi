package coding

// AgentSession：agent + 会话文件 + 自动重试 + 压缩 + 分支。
// 对应 pi 的 packages/coding-agent/src/core/agent-session.ts 的 AgentSession 类里的一部分：
//
//	AgentSession / NewAgentSession ← AgentSession 类和 sdk.ts 的 createAgentSession（从会话恢复历史）
//	Run（protocol.Runner）          ← prompt() 加 _handlePostAgentRun 的重试循环
//	handleEvent                     ← _handleAgentEvent 里"持久化"和"重试计数归零"的部分
//	recordSettings                  ← setModel / setThinkingLevel 里写 model_change / thinking_level_change 的部分
//	handlePostAgentRun              ← _handlePostAgentRun
//	prepareRetry                    ← _prepareRetry
//	finishCancelledRetry            ← _finishCancelledRetry
//	isRetryableError                ← _isRetryableError
//	omitAttempt                     ← _omitRecoveryAttempt（写 context_edit，再按会话重建 agent 的历史）
//	ReloadContextFiles              ← reload() 里重新加载资源（AGENTS.md、技能、提示词模板）、重建 system prompt 的部分
//	SessionUsage                    ← getSessionStats 的用量部分
//	（压缩和分支在 agent_session_context.go，插话和追加在 agent_session_queue.go）
//
// pi 的 AgentSession 是个大类（三千多行），把扩展、压缩、分支摘要、bash 命令、队列显示……都放在一起。
// goPi 移植了其中这些事：消息写进会话文件、临时性错误的自动重试、上下文压缩、从某条消息开分支、插话和追加的队列、
// 展开技能和提示词模板（agent_session_input.go）、会话的名字 / 统计 / fork / 自动压缩和重试的开关（agent_session_manage.go）。
//
// 分层：agent 包只管循环，不知道文件，也不知道重试；server 和 CLI 只知道 protocol.Runner。
// AgentSession 夹在中间，它本身也是一个 protocol.Runner，所以 server 和 CLI 不用改就能用上这两件事。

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

// AgentSession 包住一个 agent.Agent 和一个 session.Manager，实现 protocol.Runner。
// 和 agent.Agent 一样，同一时刻只能有一次 Run。
type AgentSession struct {
	agent      *agent.Agent
	session    *session.Manager
	retry      ai.RetryPolicy
	provider   ai.Provider // 压缩时生成摘要用（和 agent 用同一个）
	compaction compaction.Settings
	prompt     SystemPromptOptions
	// opts 是创建时的参数（不含历史），fork 出新会话时用同样的参数再建一个。
	opts          Options
	loadResources func() Resources
	// skills / templates 是展开 /skill:名字 和 /模板名 用的（ReloadContextFiles 会更新）。
	skills    []Skill
	templates []PromptTemplate

	mu sync.Mutex
	// retryAttempt 是当前这一轮重试已经重试了几次（pi 的 _retryAttempt）；0 表示没在重试。
	retryAttempt int
	// lastAssistant 是这次运行里最后一条 assistant 消息（pi 的 _lastAssistantMessage），运行结束后看它要不要重试。
	lastAssistant *ai.AssistantMessage
	// recorded 是会话文件里最后记下的模型和思考强度，变了才写新的 model_change / thinking_level_change。
	recordedModel    session.ModelRef
	recordedThinking string
	// persistErr 是这次运行里第一次写会话文件失败的错误。
	persistErr error
	// unsaved 是没能写进会话文件的消息（按顺序）。写失败时本次运行被取消，下次 Run 先补写它们，
	// 补写成功前不允许压缩和分支。pi 的 appendMessage 失败直接抛异常；goPi 选择不丢消息。
	unsaved []sessionMessage
	// overflowRecoveryAttempted：已经因为上下文超长压缩并重试过一次（pi 的 _overflowRecoveryAttempted）。
	// 再超长就不再试了，免得"压缩 → 还是超长 → 再压缩"无限循环。拿到一条正常的回复后清零。
	overflowRecoveryAttempted bool
	// Only the active Run or Compact accesses the last ordinary model request.
	lastModelRequest *compaction.RequestSnapshot
	// retryCancel 在等待重试时不为 nil，AbortRetry 关闭它（pi 的 _retryAbortController）。
	retryCancel chan struct{}
	// busy：Run 或 Compact 正在进行。server 已经保证同一时刻只有一个，这里再防一次（Branch 要检查它）。
	busy bool

	// 插话 / 追加（agent_session_queue.go）。runIO 是当前这次 Run 的 RunIO，nil 表示不在运行，
	// 这时 Steer / FollowUp 返回 ErrNotRunning。queued 是界面上显示的排队消息。
	queueMu sync.Mutex
	runIO   *protocol.RunIO
	queued  []queuedMessage
}

var _ protocol.Runner = (*AgentSession)(nil)

// sessionMessage 是 goPi 扩展，补写消息时保留最初的运行边界。
type sessionMessage struct {
	message   ai.Message
	runPrompt *ai.UserMessage
}

// appendTo 对应 pi 的 appendMessage，并保存 goPi 的运行边界。
func (m sessionMessage) appendTo(sm *session.Manager) error {
	if m.runPrompt != nil {
		_, err := sm.AppendRunPrompt(m.runPrompt)
		return err
	}
	_, err := sm.AppendMessage(m.message)
	return err
}

// NewSession 创建编码 agent，并用 sm 里保存的历史恢复它（pi 的 createAgentSession：
// "existingSession = sessionManager.buildSessionContext()"，再把消息交给 agent）。
// o.Messages 会被会话里的消息替换。sm 为 nil 时用一个不写文件的内存会话。retry 为零值时不自动重试。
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
	// pi 恢复会话时也会恢复当时的模型和思考强度。goPi 不这样做：模型和思考强度来自全局设置
	// （cmd/gopi 的 settingsRunner 在每次运行前设置），所以恢复的会话用的是现在的设置，换了的话
	// recordSettings 会在下一次运行前写一条 model_change。
	return s, nil
}

// Agent 返回里面的 agent（换模型、看状态用）。
func (s *AgentSession) Agent() *agent.Agent { return s.agent }

// Session 返回会话管理器。
func (s *AgentSession) Session() *session.Manager { return s.session }

// SessionUsage 实现 protocol.UsageReporter（pi 的 getSessionStats）：恢复会话时让 Inspector 显示之前的用量。
func (s *AgentSession) SessionUsage() (ai.Usage, []ai.Usage) { return s.session.Usage() }

// TaskDurations 实现 protocol.TaskTimer（goPi 扩展）：当前路径上每个任务的用时（见 session.Manager.TaskDurations）。
func (s *AgentSession) TaskDurations() map[int64]int64 { return s.session.TaskDurations() }

// Transcript 实现 protocol.TranscriptReader：界面要显示的完整历史（见 session.Manager.Transcript）。
func (s *AgentSession) Transcript() []ai.Message { return s.session.Transcript() }

func (s *AgentSession) HistoryEntries() []session.HistoryEntry { return s.session.HistoryEntries() }

func (s *AgentSession) HistoryImage(id string, part int) (ai.ImageContent, bool) {
	return s.session.HistoryImage(id, part)
}

// ReloadContextFiles 重新读取说明文件、技能、提示词模板和自定义 / 追加的 system prompt，并重建 system prompt
// （pi 的 reload 中资源重载的部分）。
// 返回读到的说明文件路径。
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

// ApplySystemPrompt 更新当前会话的系统提示词部分并重建 system prompt（用于设置页切换 system-prompts/*.md 后在下次 Run 生效）。
func (s *AgentSession) ApplySystemPrompt(preamble, custom, appendText string) {
	s.mu.Lock()
	s.prompt.Preamble = preamble
	s.prompt.CustomPrompt = custom
	s.prompt.AppendSystemPrompt = appendText
	opts := s.prompt
	s.mu.Unlock()
	s.agent.SetSystemPrompt(BuildSystemPrompt(opts))
}

// Run 实现 protocol.Runner：跑一次 agent，消息随时写进会话文件；最后一条回复是临时性错误时，
// 等一会儿用 Continue 再跑一次，最多 retry.MaxRetries 次（pi 的 prompt + _handlePostAgentRun）。
//
// 事件顺序（docs/event-contract.md 规则 25–27）：失败的运行照常 agent_end，然后 auto_retry_start，
// 然后重试的那次运行 agent_start … agent_end；所有重试都在同一次 Run 里，运行时最后只发一个 agent_settled。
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
	// 展开 /skill:名字 和 /模板名、缩放图片（pi 的 _preparePrompt）。会话文件里记的是展开之后的消息，和 pi 一样。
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

	// 订阅 agent 的进程内事件：它在 io.Emit 之后调用（agent.processEvent 先发给运行时，再通知订阅者），
	// 所以这里补发的 auto_retry_end 一定排在触发它的 message_end 后面。
	unsubscribe := s.agent.Subscribe(func(ev agent.Event) { s.handleEvent(ev, io) })
	defer unsubscribe()
	// 从这里起可以插话和追加；Run 返回前一定关上（出错提前返回时强制关上，丢掉的消息告诉前端）。
	s.openQueue(io)
	defer s.closeQueue(ctx, true)

	// 发新消息之前先看一眼：上下文已经超过阈值的话，先压缩再发（pi 在 prompt 之前也检查一次）。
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
		// 运行结束了，但队列里还有消息（插话在最后一个检查点之后才到）：接着跑一次把它们送进去。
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
		// 对话本身已经完成了，但没能完整保存：用 Run 的返回值告诉运行时，界面上会显示出来。
		return fmt.Errorf("本轮会话未完整保存。已有的工具操作可能已生效，继续发送时会先尝试补写记录：%w", s.persistErr)
	}
	return nil
}

// handleEvent 处理 agent 的每个事件（pi 的 _handleAgentEvent 里和这里相关的部分）：
//   - 用户消息的 message_start：如果是排队的插话 / 追加，从显示的队列里去掉（dequeue）；
//   - 用户消息开始时重置超长恢复次数（pi 的 _handleAgentEvent）；
//   - assistant 消息正常结束、而且正在重试：这一轮重试成功了，发 auto_retry_end，计数归零。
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
	// pi 的条件是 stopReason !== "error"，被中断（aborted）的也算成功。goPi 不算：中断之后
	// handlePostAgentRun 会发 "Retry cancelled"，界面上看到的是"重试被取消"，而不是"重试成功"。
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

// recordSettings 在运行开始前，把和上次记录不同的模型、思考强度写进会话文件
// （pi 在 setModel / setThinkingLevel 时写；goPi 的设置在运行前才交给 agent，所以在这里比较）。
// 这样以后回看会话文件，能知道每段对话是哪个模型、什么强度下产生的。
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

// handlePostAgentRun 在一次运行结束后决定要不要再跑一次（pi 的 _handlePostAgentRun）。返回 true 表示重试：
// 临时性错误的退避重试，或者上下文超长时压缩之后的重试。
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
	// 还在重试、而这次又失败了，并且不再重试（次数用完，或者这次的错误不是临时性的）：这一轮重试以失败告终。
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

// isRetryableError 判断要不要退避重试（pi 的 _isRetryableError）。上下文超长不算：它要压缩，
// 同样的请求再发一次还是超长（checkCompaction 处理它）。
func (s *AgentSession) isRetryableError(m *ai.AssistantMessage) bool {
	if ai.IsContextOverflow(m, s.agent.State().Model.ContextWindow) {
		return false
	}
	return ai.IsRetryableAssistantError(m)
}

// prepareRetry 准备第 n 次重试：发 auto_retry_start，把失败的回复从 agent 的历史里拿掉，按指数退避等待
// （pi 的 _prepareRetry）。返回 false 表示不重试（没开启、次数用完、等待时被中断）。
func (s *AgentSession) prepareRetry(ctx context.Context, io protocol.RunIO, msg *ai.AssistantMessage) bool {
	s.mu.Lock()
	policy := s.retry
	s.mu.Unlock()
	if !policy.Enabled {
		return false
	}
	s.mu.Lock()
	if s.retryAttempt >= policy.MaxRetries {
		// 保留已经用掉的次数，handlePostAgentRun 接着发失败的 auto_retry_end。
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

	// 等待可以被中断：用户在等待期间点了中断，就不再重试；只取消重试（AbortRetry）时，这次运行以那条错误结束。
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

// omitAttempt 对应 pi 的 _omitRecoveryAttempt，以持久记录重建重试上下文。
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

// finishCancelledRetry：重试被中断了，如果正在重试就发 auto_retry_end（pi 的 _finishCancelledRetry）。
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
