package agent

// 对应 pi 的 packages/agent/src/agent.ts：Agent 类，包在无状态的循环外面的有状态外壳。
//
//	Agent / New               ← Agent 类和它的构造函数
//	State                     ← AgentState
//	pendingMessageQueue       ← PendingMessageQueue（插话 / 追加队列）
//	Run（protocol.Runner）     ← prompt()（goPi 的入口：前端都通过 protocol.Runner 驱动 agent）
//	Continue                  ← continue()（最后一条是 assistant 时取队列里的消息接着跑）
//	Steer / FollowUp          ← steer() / followUp()
//	ClearAllQueues            ← clearAllQueues()
//	runWithLifecycle          ← runWithLifecycle（一次只跑一次、收尾）
//	createLoopConfig          ← createLoopConfig（把 Agent 的字段和队列交给循环）
//	processEvent              ← processEvents（先更新状态，再按顺序通知订阅者）
//	handleRunFailure          ← handleRunFailure（兜底）
//
// 中断：pi 用 abort() 方法取消 activeRun 的 AbortController；goPi 的中断是取消传给 Run 的 ctx
// （protocol.Runner 的约定），所以没有 Abort 方法。

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

// ErrAlreadyRunning：上一次运行还没结束又调用了 Run / Continue。
var ErrAlreadyRunning = errors.New("Agent is already processing a prompt. Use steer() or followUp() to queue messages, or wait for completion.")

// DeniedReason 是用户拒绝审批时交给模型的错误结果。
const DeniedReason = "The user denied this tool call."

// QueueMode 决定插话 / 追加队列每次取几条（pi 的 QueueMode）。
type QueueMode string

const (
	QueueOneAtATime QueueMode = "one-at-a-time" // 每个检查点只取一条，默认
	QueueAll        QueueMode = "all"           // 一次全部取出
)

// Options 是创建 Agent 的参数，对应 pi 的 AgentOptions 加 initialState。
type Options struct {
	SystemPrompt  string
	Model         ai.Model
	ThinkingLevel ai.ThinkingLevel // 空等于 off
	Tools         []*Tool
	Messages      []ai.Message // 已有的历史（例如从会话文件恢复）

	Provider ai.Provider // pi 的 streamFn
	// StreamOptions 是每次请求的基础选项；Reasoning 由 ThinkingLevel 决定，这里填的会被覆盖。
	StreamOptions   ai.StreamOptions
	EmitRequestSent bool
	EmitResponseRaw bool

	ConvertToLLM     func(messages []ai.Message) []ai.Message
	TransformContext func(ctx context.Context, messages []ai.Message) ([]ai.Message, error)
	BeforeToolCall   func(ctx context.Context, c BeforeToolCallContext) (BeforeToolCallResult, error)
	AfterToolCall    func(ctx context.Context, c AfterToolCallContext) (*AfterToolCallResult, error)
	ToolExecution    ToolExecutionMode

	SteeringMode QueueMode
	FollowUpMode QueueMode
}

// State 是 Agent 的状态快照，对应 pi 的 AgentState。
type State struct {
	SystemPrompt  string
	Model         ai.Model
	ThinkingLevel ai.ThinkingLevel
	Tools         []*Tool
	Messages      []ai.Message
	// IsStreaming 为 true 表示有一次运行正在进行。
	IsStreaming bool
	// PendingToolCalls 是已经 tool_execution_start、还没 end 的工具调用 id。
	PendingToolCalls []string
	// ErrorMessage 是最近一次出错的 assistant 消息的错误信息。
	ErrorMessage string
}

// Agent 保存一个会话的状态，并实现 protocol.Runner。可以在多个 goroutine 里使用。
type Agent struct {
	// mu 保护 state、running 和 listeners。
	mu        sync.Mutex
	state     State
	running   bool
	listeners map[int]func(Event)
	nextID    int

	// emitMu 让事件严格一个接一个地处理：并行执行工具时多个 goroutine 会同时 emit，
	// 状态更新和通知订阅者必须按同一个顺序发生（pi 是单线程，天然有序）。
	emitMu sync.Mutex

	opts      Options
	steering  pendingMessageQueue
	followUps pendingMessageQueue
}

var _ protocol.Runner = (*Agent)(nil)

// New 创建一个 Agent。
func New(opts Options) *Agent {
	if opts.ThinkingLevel == "" {
		opts.ThinkingLevel = ai.ThinkingOff
	}
	if opts.ConvertToLLM == nil {
		opts.ConvertToLLM = defaultConvertToLLM
	}
	if opts.ToolExecution == "" {
		opts.ToolExecution = ToolExecutionParallel
	}
	a := &Agent{
		opts:      opts,
		listeners: map[int]func(Event){},
		steering:  pendingMessageQueue{mode: orDefault(opts.SteeringMode)},
		followUps: pendingMessageQueue{mode: orDefault(opts.FollowUpMode)},
	}
	a.state = State{
		SystemPrompt:  opts.SystemPrompt,
		Model:         opts.Model,
		ThinkingLevel: opts.ThinkingLevel,
		Tools:         slices.Clone(opts.Tools),
		Messages:      slices.Clone(opts.Messages),
	}
	return a
}

func orDefault(m QueueMode) QueueMode {
	if m == "" {
		return QueueOneAtATime
	}
	return m
}

// defaultConvertToLLM 只保留模型认识的三种消息（pi 的 defaultConvertToLlm）。
// goPi 目前只有这三种，所以它实际上什么都不做；有了自定义消息之后，这里负责把它们过滤或转换掉。
func defaultConvertToLLM(messages []ai.Message) []ai.Message {
	out := make([]ai.Message, 0, len(messages))
	for _, m := range messages {
		switch m.Role() {
		case ai.RoleUser, ai.RoleAssistant, ai.RoleToolResult:
			out = append(out, m)
		}
	}
	return out
}

// State 返回状态的快照（切片是复制的，调用方改了也不影响 Agent）。
func (a *Agent) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.Tools = slices.Clone(s.Tools)
	s.Messages = slices.Clone(s.Messages)
	s.PendingToolCalls = slices.Clone(s.PendingToolCalls)
	return s
}

// SetModel 换模型，从下一次运行开始生效。
func (a *Agent) SetModel(m ai.Model) { a.mu.Lock(); a.state.Model = m; a.mu.Unlock() }

// SetThinkingLevel 换思考强度，从下一次运行开始生效。
func (a *Agent) SetThinkingLevel(l ai.ThinkingLevel) {
	a.mu.Lock()
	a.state.ThinkingLevel = l
	a.mu.Unlock()
}

// SetSystemPrompt 换 system prompt，从下一次运行开始生效。
func (a *Agent) SetSystemPrompt(s string) { a.mu.Lock(); a.state.SystemPrompt = s; a.mu.Unlock() }

// SetTools 换工具，从下一次运行开始生效。
func (a *Agent) SetTools(tools []*Tool) {
	a.mu.Lock()
	a.state.Tools = slices.Clone(tools)
	a.mu.Unlock()
}

// SetMessages 替换整个历史（例如从会话文件恢复、压缩之后）。运行中调用返回 ErrAlreadyRunning。
func (a *Agent) SetMessages(msgs []ai.Message) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return ErrAlreadyRunning
	}
	a.state.Messages = slices.Clone(msgs)
	return nil
}

// Reset 清空历史、错误和队列（pi 的 reset）。
func (a *Agent) Reset() error {
	if err := a.SetMessages(nil); err != nil {
		return err
	}
	a.mu.Lock()
	a.state.ErrorMessage = ""
	a.mu.Unlock()
	a.steering.clear()
	a.followUps.clear()
	return nil
}

// Subscribe 注册一个进程内的事件监听器，返回取消注册的函数（pi 的 subscribe）。
// 监听器在 emit 的 goroutine 里同步调用，处理得慢会拖慢 agent（这是有意的反压）。
// 跨进程、跨网络的前端不用它，而是用 Run 的 RunIO.Emit。
func (a *Agent) Subscribe(listener func(Event)) (unsubscribe func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.nextID
	a.nextID++
	a.listeners[id] = listener
	return func() {
		a.mu.Lock()
		delete(a.listeners, id)
		a.mu.Unlock()
	}
}

// Steer 把一条插话放进队列：当前回合结束后注入（pi 的 steer）。不在运行时调用，它会留到下一次运行。
func (a *Agent) Steer(m ai.Message) { a.steering.enqueue(m) }

// FollowUp 把一条追加消息放进队列：agent 本来要停下时注入（pi 的 followUp）。
func (a *Agent) FollowUp(m ai.Message) { a.followUps.enqueue(m) }

// ClearAllQueues 清空插话和追加两个队列（pi 的 clearAllQueues）。中断之后调用，免得没送出去的消息留到下一次运行。
func (a *Agent) ClearAllQueues() { a.steering.clear(); a.followUps.clear() }

// HasQueuedMessages 报告两个队列里是否还有消息。
func (a *Agent) HasQueuedMessages() bool { return a.steering.hasItems() || a.followUps.hasItems() }

// Run 实现 protocol.Runner：把 req.Prompt 追加到历史后面，跑一次完整的循环（pi 的 prompt）。
//
// 阻塞到运行结束。中断 = 取消 ctx。模型出错不是 Run 的错误（它是一条 stopReason 为 error 的消息）；
// Run 只在没法开始时返回 error（已经在运行、没有 prompt），这时不发任何事件。
func (a *Agent) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if req.Prompt == nil {
		return errors.New("agent: RunRequest.Prompt is nil")
	}
	prompt := *req.Prompt // 复制，不改调用方的消息
	if prompt.Timestamp == 0 {
		prompt.Timestamp = time.Now().UnixMilli()
	}
	return a.runPromptMessages(ctx, io, []ai.Message{&prompt}, false)
}

// runPromptMessages 带着新消息跑一次循环（pi 的 runPromptMessages）。skipInitialSteeringPoll 为 true 时，
// 循环开头那次"先看一眼插话队列"跳过：这些消息本身就是刚从插话队列里取出来的，再取一次会把下一条也一起带进来。
func (a *Agent) runPromptMessages(ctx context.Context, io protocol.RunIO, msgs []ai.Message, skipInitialSteeringPoll bool) error {
	return a.runWithLifecycle(ctx, io, skipInitialSteeringPoll, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		RunAgentLoop(ctx, msgs, c, cfg, emit)
		return nil
	})
}

// Continue 不加新消息，从现有历史继续（pi 的 continue）。
//
// 最后一条消息是 user 或 toolResult 时（重试），直接接着请求模型。最后一条是 assistant 时，模型已经说完了，
// 只有队列里还有消息才能继续：先取插话，没有再取追加，把它们当作新消息跑一次（AgentSession 用它处理
// "运行刚结束时才到的插话"）；队列也是空的就报错。
func (a *Agent) Continue(ctx context.Context, io protocol.RunIO) error {
	a.mu.Lock()
	msgs := a.state.Messages
	lastIsAssistant := len(msgs) > 0 && msgs[len(msgs)-1].Role() == ai.RoleAssistant
	a.mu.Unlock()
	if lastIsAssistant {
		if queued := a.steering.drain(); len(queued) > 0 {
			return a.runPromptMessages(ctx, io, queued, true)
		}
		if queued := a.followUps.drain(); len(queued) > 0 {
			return a.runPromptMessages(ctx, io, queued, false)
		}
		return errors.New("Cannot continue from message role: assistant")
	}
	return a.runWithLifecycle(ctx, io, false, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		_, err := RunAgentLoopContinue(ctx, c, cfg, emit)
		return err
	})
}

// runRecord 记录一次运行里发过哪些关键事件，给 handleRunFailure 判断该怎么收尾。
type runRecord struct {
	started, ended bool
}

// runWithLifecycle 保证同一时刻只有一次运行，并在结束时恢复状态（pi 的 runWithLifecycle）。
func (a *Agent) runWithLifecycle(ctx context.Context, io protocol.RunIO, skipInitialSteeringPoll bool, run func(context.Context, Context, LoopConfig, EmitFunc) error) (err error) {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return ErrAlreadyRunning
	}
	a.running = true
	a.state.IsStreaming = true
	a.state.ErrorMessage = ""
	snapshot := Context{
		SystemPrompt: a.state.SystemPrompt,
		Messages:     slices.Clone(a.state.Messages),
		Tools:        slices.Clone(a.state.Tools),
	}
	cfg := a.createLoopConfig(io, skipInitialSteeringPoll)
	a.mu.Unlock()

	defer a.finishRun()

	var rec runRecord
	emit := func(ev Event) { a.processEvent(ev, io.Emit, &rec) }

	// 循环本身把所有可预见的错误都变成了消息，走到 recover 说明是 bug（例如某个钩子 panic）。
	// 这时尽量把事件序列收尾，让前端不至于一直显示"运行中"。
	defer func() {
		if r := recover(); r != nil {
			err = a.handleRunFailure(fmt.Errorf("agent panic: %v", r), ctx.Err() != nil, emit, &rec)
		}
	}()

	return run(ctx, snapshot, cfg, emit)
}

// createLoopConfig 把 Agent 的配置和两个队列交给循环（pi 的 createLoopConfig）。调用时持有 a.mu。
func (a *Agent) createLoopConfig(io protocol.RunIO, skipInitialSteeringPoll bool) LoopConfig {
	steering := a.steering.drain
	if skipInitialSteeringPoll {
		// 只跳过第一次：循环只在开头和每个回合之后取插话，第一次调用就是开头那次。
		// 这个闭包只在运行循环的 goroutine 里调用，不需要锁。
		skip := true
		steering = func() []ai.Message {
			if skip {
				skip = false
				return nil
			}
			return a.steering.drain()
		}
	}
	opts := a.opts.StreamOptions
	opts.Reasoning = a.state.ThinkingLevel
	model := a.state.Model
	var prepareNextTurn func(context.Context) []ai.Message
	if io.PrepareNextTurn != nil {
		prepareNextTurn = func(ctx context.Context) []ai.Message {
			messages := io.PrepareNextTurn(ctx, model, opts.Reasoning)
			if messages != nil {
				a.mu.Lock()
				a.state.Messages = slices.Clone(messages)
				a.mu.Unlock()
			}
			return messages
		}
	}
	return LoopConfig{
		Model:               model,
		Provider:            a.opts.Provider,
		StreamOptions:       opts,
		EmitRequestSent:     a.opts.EmitRequestSent,
		EmitResponseRaw:     a.opts.EmitResponseRaw,
		ConvertToLLM:        a.opts.ConvertToLLM,
		TransformContext:    a.opts.TransformContext,
		PrepareNextTurn:     prepareNextTurn,
		OnModelRequest:      io.OnModelRequest,
		GetSteeringMessages: steering,
		GetFollowUpMessages: a.followUps.drain,
		ToolExecution:       a.opts.ToolExecution,
		BeforeToolCall:      a.beforeToolCall(io.Approve),
		AfterToolCall:       a.opts.AfterToolCall,
	}
}

// beforeToolCall 把用户配置的钩子和 RunIO.Approve（审批）串起来：先跑钩子，钩子放行了再问用户。
//
// 每个工具调用都会调用 approve；哪些工具需要真的弹窗、哪些已经"总是允许"，由运行时（CLI / server）决定，
// agent 不管。approve 返回 error（等审批时 ctx 被取消）时，prepareToolCall 会先看到 ctx 已取消，按中断处理。
func (a *Agent) beforeToolCall(approve protocol.ApproveFunc) func(context.Context, BeforeToolCallContext) (BeforeToolCallResult, error) {
	user := a.opts.BeforeToolCall
	if user == nil && approve == nil {
		return nil
	}
	return func(ctx context.Context, c BeforeToolCallContext) (BeforeToolCallResult, error) {
		if user != nil {
			res, err := user(ctx, c)
			if err != nil || res.Block {
				return res, err
			}
		}
		if approve == nil {
			return BeforeToolCallResult{}, nil
		}
		decision, err := approve(ctx, protocol.ApprovalRequest{ToolCallID: c.ToolCall.ID, ToolName: c.ToolCall.Name, Args: c.Args})
		if err != nil {
			return BeforeToolCallResult{}, err
		}
		if decision == protocol.DecisionDeny {
			return BeforeToolCallResult{Block: true, Reason: DeniedReason}, nil
		}
		return BeforeToolCallResult{}, nil
	}
}

// processEvent 先根据事件更新状态，再交给 RunIO.Emit 和进程内的订阅者（pi 的 processEvents）。
//
// 先更新状态再通知，是为了让订阅者在回调里读 State() 时，看到的已经是"这个事件之后"的状态。
func (a *Agent) processEvent(ev Event, out func(any), rec *runRecord) {
	a.emitMu.Lock()
	defer a.emitMu.Unlock()

	a.mu.Lock()
	switch e := ev.(type) {
	case AgentStart:
		rec.started = true
	case MessageEnd:
		// 只有 message_end 才写进历史：流式过程中的半截消息不进历史，中断时也不会留下残缺内容。
		a.state.Messages = append(a.state.Messages, e.Message)
	case ToolExecutionStart:
		a.state.PendingToolCalls = append(a.state.PendingToolCalls, e.ToolCallID)
	case ToolExecutionEnd:
		a.state.PendingToolCalls = slices.DeleteFunc(slices.Clone(a.state.PendingToolCalls), func(id string) bool { return id == e.ToolCallID })
	case TurnEnd:
		if e.Message != nil && e.Message.ErrorMessage != "" {
			a.state.ErrorMessage = e.Message.ErrorMessage
		}
	case AgentEnd:
		rec.ended = true
	}
	listeners := make([]func(Event), 0, len(a.listeners))
	for _, l := range a.listeners {
		listeners = append(listeners, l)
	}
	a.mu.Unlock()

	if out != nil {
		out(ev)
	}
	for _, l := range listeners {
		l(ev)
	}
}

// handleRunFailure 是最后的兜底（pi 的 handleRunFailure）：运行意外中止时，造一条失败的 assistant 消息，
// 发 message_start / message_end / turn_end / agent_end，让前端知道运行结束了。
//
// 还没发 agent_start 就失败的，什么都不发，直接返回 error（protocol.Runner 的约定）。
// 已经发过 agent_end 的，不再重复。注意：如果失败时正好有一条消息或一个工具没收尾，
// 补出来的序列不一定满足契约的每一条规则；这是 bug 路径，只求让界面停下来。
func (a *Agent) handleRunFailure(err error, aborted bool, emit EmitFunc, rec *runRecord) error {
	if !rec.started {
		return err
	}
	if rec.ended {
		return nil
	}
	a.mu.Lock()
	model := a.state.Model
	a.mu.Unlock()
	stop := ai.StopReasonError
	if aborted {
		stop = ai.StopReasonAborted
	}
	m := &ai.AssistantMessage{
		Content:      []ai.Content{ai.TextContent{Text: ""}},
		API:          model.API,
		Provider:     model.Provider,
		Model:        model.ID,
		StopReason:   stop,
		ErrorMessage: err.Error(),
		Timestamp:    time.Now().UnixMilli(),
	}
	emit(MessageStart{Message: m})
	emit(MessageEnd{Message: m})
	emit(TurnEnd{Message: m})
	emit(AgentEnd{Messages: []ai.Message{m}})
	return nil
}

// finishRun 在运行结束时恢复状态（pi 的 finishRun）。
func (a *Agent) finishRun() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = false
	a.state.IsStreaming = false
	a.state.PendingToolCalls = nil
}

// pendingMessageQueue 是插话 / 追加队列（pi 的 PendingMessageQueue）。
// Steer / FollowUp 可能在任意 goroutine 里调用（例如 HTTP 处理函数），所以带锁。
type pendingMessageQueue struct {
	mu       sync.Mutex
	mode     QueueMode
	messages []ai.Message
}

func (q *pendingMessageQueue) enqueue(m ai.Message) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = append(q.messages, m)
}

func (q *pendingMessageQueue) hasItems() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.messages) > 0
}

// drain 取出这个检查点要注入的消息：all 模式全部取出，one-at-a-time 模式只取第一条。
// 一次只取一条的好处：模型对每条插话都单独回应一次，不会把好几条混在一起处理。
func (q *pendingMessageQueue) drain() []ai.Message {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.messages)
	if n == 0 {
		return nil
	}
	if q.mode != QueueAll {
		n = 1
	}
	out := slices.Clone(q.messages[:n])
	q.messages = q.messages[n:]
	return out
}

func (q *pendingMessageQueue) clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = nil
}
