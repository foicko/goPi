package agent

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

var ErrNoQueuedMessages = errors.New("Cannot continue from message role: assistant")

var ErrAlreadyRunning = errors.New("Agent is already processing a prompt. Use steer() or followUp() to queue messages, or wait for completion.")

const DeniedReason = "The user denied this tool call."

type QueueMode string

const (
	QueueOneAtATime QueueMode = "one-at-a-time"
	QueueAll        QueueMode = "all"
)

type Options struct {
	SystemPrompt  string
	Model         ai.Model
	ThinkingLevel ai.ThinkingLevel
	Tools         []*Tool
	Messages      []ai.Message

	Provider      ai.Provider
	StreamOptions ai.StreamOptions

	ConvertToLLM     func(messages []ai.Message) []ai.Message
	TransformContext func(ctx context.Context, messages []ai.Message) ([]ai.Message, error)
	BeforeToolCall   func(ctx context.Context, c BeforeToolCallContext) (BeforeToolCallResult, error)
	AfterToolCall    func(ctx context.Context, c AfterToolCallContext) (*AfterToolCallResult, error)
	ToolExecution    ToolExecutionMode

	SteeringMode QueueMode
	FollowUpMode QueueMode
}

type State struct {
	SystemPrompt     string
	Model            ai.Model
	ThinkingLevel    ai.ThinkingLevel
	Tools            []*Tool
	Messages         []ai.Message
	IsStreaming      bool
	PendingToolCalls []string
	ErrorMessage     string
}

type Agent struct {
	mu        sync.Mutex
	state     State
	running   bool
	listeners map[int]func(Event)
	nextID    int

	emitMu sync.Mutex

	opts    Options
	queueMu sync.Mutex
	queue   []QueuedMessage
}

var _ protocol.Runner = (*Agent)(nil)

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

func (a *Agent) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.Tools = slices.Clone(s.Tools)
	s.Messages = slices.Clone(s.Messages)
	s.PendingToolCalls = slices.Clone(s.PendingToolCalls)
	return s
}

func (a *Agent) Model() ai.Model {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Model
}

func (a *Agent) SetModel(m ai.Model) { a.mu.Lock(); a.state.Model = m; a.mu.Unlock() }

func (a *Agent) SetThinkingLevel(l ai.ThinkingLevel) {
	a.mu.Lock()
	a.state.ThinkingLevel = l
	a.mu.Unlock()
}

func (a *Agent) SetSystemPrompt(s string) { a.mu.Lock(); a.state.SystemPrompt = s; a.mu.Unlock() }

func (a *Agent) SetTools(tools []*Tool) {
	a.mu.Lock()
	a.state.Tools = slices.Clone(tools)
	a.mu.Unlock()
}

func (a *Agent) SetMessages(msgs []ai.Message) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return ErrAlreadyRunning
	}
	a.state.Messages = slices.Clone(msgs)
	return nil
}

func (a *Agent) Reset() error {
	if err := a.SetMessages(nil); err != nil {
		return err
	}
	a.mu.Lock()
	a.state.ErrorMessage = ""
	a.mu.Unlock()
	a.ClearAllQueues()
	return nil
}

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

func (a *Agent) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if req.Prompt == nil {
		return errors.New("agent: RunRequest.Prompt is nil")
	}
	prompt := *req.Prompt
	if prompt.Timestamp == 0 {
		prompt.Timestamp = time.Now().UnixMilli()
	}
	return a.runPromptMessages(ctx, io, []ai.Message{&prompt}, false)
}

func (a *Agent) runPromptMessages(ctx context.Context, io protocol.RunIO, msgs []ai.Message, skipInitialSteeringPoll bool) error {
	return a.runWithLifecycle(ctx, io, skipInitialSteeringPoll, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		RunAgentLoop(ctx, msgs, c, cfg, emit)
		return nil
	})
}

func (a *Agent) Continue(ctx context.Context, io protocol.RunIO) error {
	a.mu.Lock()
	msgs := a.state.Messages
	lastIsAssistant := len(msgs) > 0 && msgs[len(msgs)-1].Role() == ai.RoleAssistant
	a.mu.Unlock()
	if lastIsAssistant {
		if queued := a.drain(false); len(queued) > 0 {
			return a.runPromptMessages(ctx, io, queued, true)
		}
		if queued := a.drain(true); len(queued) > 0 {
			return a.runPromptMessages(ctx, io, queued, false)
		}
		return ErrNoQueuedMessages
	}
	return a.runWithLifecycle(ctx, io, false, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		_, err := RunAgentLoopContinue(ctx, c, cfg, emit)
		return err
	})
}

type runRecord struct {
	started, ended bool
}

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

	defer func() {
		if r := recover(); r != nil {
			err = a.handleRunFailure(fmt.Errorf("agent panic: %v", r), ctx.Err() != nil, emit, &rec)
		}
	}()

	return run(ctx, snapshot, cfg, emit)
}

func (a *Agent) createLoopConfig(io protocol.RunIO, skipInitialSteeringPoll bool) LoopConfig {
	steering := func() []ai.Message { return a.drain(false) }
	if skipInitialSteeringPoll {
		skip := true
		steering = func() []ai.Message {
			if skip {
				skip = false
				return nil
			}
			return a.drain(false)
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
		ConvertToLLM:        a.opts.ConvertToLLM,
		TransformContext:    a.opts.TransformContext,
		PrepareNextTurn:     prepareNextTurn,
		OnModelRequest:      io.OnModelRequest,
		GetSteeringMessages: steering,
		GetFollowUpMessages: func() []ai.Message { return a.drain(true) },
		HasQueuedMessages:   a.HasQueuedMessages,
		ToolExecution:       a.opts.ToolExecution,
		BeforeToolCall:      a.beforeToolCall(io.Approve),
		AfterToolCall:       a.opts.AfterToolCall,
	}
}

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

func (a *Agent) processEvent(ev Event, out func(any), rec *runRecord) {
	a.emitMu.Lock()
	defer a.emitMu.Unlock()

	a.mu.Lock()
	switch e := ev.(type) {
	case AgentStart:
		rec.started = true
	case MessageEnd:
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

func (a *Agent) finishRun() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = false
	a.state.IsStreaming = false
	a.state.PendingToolCalls = nil
}

type QueuedMessage struct {
	Message  ai.Message
	FollowUp bool
}

func (a *Agent) Steer(m ai.Message)    { a.enqueue(QueuedMessage{Message: m}) }
func (a *Agent) FollowUp(m ai.Message) { a.enqueue(QueuedMessage{Message: m, FollowUp: true}) }

func (a *Agent) enqueue(m QueuedMessage) {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	a.queue = append(a.queue, m)
}

func (a *Agent) HasQueuedMessages() bool {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	return len(a.queue) > 0
}

func (a *Agent) QueuedMessages() []QueuedMessage {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	return slices.Clone(a.queue)
}

// ClearAllQueues returns only messages that have not been claimed for delivery.
func (a *Agent) ClearAllQueues() []QueuedMessage {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	removed := a.queue
	a.queue = nil
	return removed
}

func (a *Agent) drain(followUp bool) []ai.Message {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	mode := a.opts.SteeringMode
	if followUp {
		mode = a.opts.FollowUpMode
	}
	var batch []ai.Message
	a.queue = slices.DeleteFunc(a.queue, func(q QueuedMessage) bool {
		if q.FollowUp != followUp || (mode != QueueAll && len(batch) > 0) {
			return false
		}
		batch = append(batch, q.Message)
		return true
	})
	return batch
}
