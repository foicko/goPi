package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding"
	"gopi/protocol"
	"gopi/session"
)

type residentListHost interface {
	ListSessionsWithResident(ctx context.Context, active *session.Manager) ([]SessionSummary, error)
}

type Options struct {
	PagedHistory         bool
	In                   io.Reader
	Out                  io.Writer
	Runner               coding.Runtime
	Host                 Host
	NeedsApproval        func(protocol.ApprovalRequest) bool
	AllowSessionApproval bool
}

var (
	errRunning   = errors.New("session is already running; wait for it to finish or abort it")
	errNoHost    = errors.New("this RPC host cannot do that")
	errShutdown  = errors.New("RPC mode is shutting down")
	errNoPending = errors.New("no pending approval with this toolCallId")
	errNoAsk     = errors.New("no pending question with this toolCallId")
)

// titleHost is an optional Host part that enables generated session titles.
type titleHost interface {
	SessionTitles() bool
}

var unsupported = map[string]bool{
	"cycle_model": true, "set_steering_mode": true, "set_follow_up_mode": true,
	"bash": true, "abort_bash": true, "export_html": true, "get_entries": true, "get_tree": true,
}

type mode struct {
	history              *historySnapshot
	out                  *writer
	host                 Host
	needs                func(protocol.ApprovalRequest) bool
	allowSessionApproval bool
	sessionApproval      string

	pendingCount atomic.Int64

	mu         sync.Mutex
	runner     coding.Runtime
	gate       *protocol.ApprovalGate
	running    bool
	compacting bool
	cancel     context.CancelFunc
	done       chan struct{}
	pending    map[string]chan protocol.Decision
	questions  map[string]chan protocol.Answer
	closing    bool

	async         sync.WaitGroup
	discovery     context.Context
	stopDiscovery context.CancelFunc
	titles        context.Context
	stopTitles    context.CancelFunc
}

func Run(ctx context.Context, o Options) error {
	if o.Runner == nil {
		return errors.New("RPC requires a session")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := newWriter(o.Out, cancel)
	m := &mode{
		out:                  output,
		host:                 o.Host,
		needs:                o.NeedsApproval,
		allowSessionApproval: o.AllowSessionApproval,
		pending:              map[string]chan protocol.Decision{},
		questions:            map[string]chan protocol.Answer{},
	}
	m.titles, m.stopTitles = context.WithCancel(context.Background())
	defer func() { m.stopTitles() }()
	if o.PagedHistory {
		m.history = &historySnapshot{}
	}
	m.loadSessionLocked(o.Runner)

	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		readErr <- readJSONLines(o.In, func(line []byte) {
			select {
			case lines <- append([]byte(nil), line...):
			case <-ctx.Done():
			}
		})
	}()

	var err error
loop:
	for {
		select {
		case line := <-lines:
			m.line(ctx, line)
		case err = <-readErr:
			break loop
		case <-ctx.Done():
			break loop // Ctrl+C / SIGTERM
		}
	}
	return errors.Join(err, m.prepareClose(true), output.finish())
}

// The command reader stays paused until all previously submitted work settles.
func (m *mode) prepareClose(cancelRunning bool) error {
	m.mu.Lock()
	if m.running && !cancelRunning {
		m.mu.Unlock()
		return errRunning
	}
	m.closing = true
	cancel, done := m.cancel, m.done
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	if m.stopDiscovery != nil {
		m.stopDiscovery()
		m.stopDiscovery = nil
		m.discovery = nil
	}
	m.mu.Lock()
	if m.stopTitles != nil {
		m.stopTitles()
	}
	m.mu.Unlock()
	m.async.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.titles, m.stopTitles = context.WithCancel(context.Background())
	m.closing = false
	return m.runner.Core().FlushPending()
}

func (m *mode) line(ctx context.Context, line []byte) {
	var cmd Command
	if err := json.Unmarshal(line, &cmd); err != nil {
		m.reply(fail("", "parse", fmt.Errorf("Failed to parse command: %w", err)))
		return
	}
	if resp, ok := m.handle(ctx, cmd); ok {
		m.reply(resp)
	}
}

func (m *mode) handle(ctx context.Context, cmd Command) (resp Response, ok bool) {
	id, t := cmd.ID, cmd.Type
	switch t {
	case "get_settings", "set_defaults", "put_provider", "delete_provider", "discover_models", "list_system_prompts":
		return m.settings(ctx, cmd)
	// ---------------- Prompting ----------------
	case "prompt":
		behavior := cmd.StreamingBehavior
		if behavior != "" && behavior != "steer" && behavior != "followUp" {
			return fail(id, t, fmt.Errorf("streamingBehavior must be \"steer\" or \"followUp\", got %q", behavior)), true
		}
		if behavior == "" {
			if err := m.startPrompt(cmd.Message, cmd.Images); err != nil {
				if errors.Is(err, errRunning) {
					err = errors.New("Agent is already processing. Specify streamingBehavior ('steer' or 'followUp') to queue the message.")
				}
				return fail(id, t, err), true
			}
			return success(id, t, map[string]string{"disposition": "started"}), true
		}
		return m.submit(ctx, cmd, behavior == "followUp")
	case "steer":
		return m.submit(ctx, cmd, false)
	case "follow_up":
		return m.submit(ctx, cmd, true)

	case "prepare_close":
		if cmd.CheckOnly {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !m.running {
				if err := m.runner.Core().FlushPending(); err != nil {
					return fail(id, t, err), true
				}
			}
			return success(id, t, nil), true
		}
		if err := m.prepareClose(cmd.CancelRunning); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true

	case "abort":
		m.mu.Lock()
		cancel, done := m.cancel, m.done
		m.mu.Unlock()
		if cancel == nil {
			return success(id, t, nil), true
		}
		cancel()
		m.later(func() Response { <-done; return success(id, t, nil) })
		return Response{}, false

	case "clear_queue":
		steering, followUp := m.session().ClearQueue()
		return success(id, t, map[string][]string{"steering": nonNil(steering), "followUp": nonNil(followUp)}), true

	case "new_session", "switch_session":
		return m.replaceSession(cmd), true

	// ---------------- State ----------------
	case "get_state":
		return success(id, t, m.state()), true

	// ---------------- Model ----------------
	case "set_model", "set_thinking_level", "cycle_thinking_level", "get_available_thinking_levels":
		return m.modelCommand(cmd), true
	case "get_available_models":
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		return success(id, t, map[string][]ModelInfo{"models": nonNil(m.host.AvailableModels())}), true

	// ---------------- Compaction ----------------
	case "compact":
		return m.compact(id, t, cmd.CustomInstructions)
	case "set_auto_compaction", "set_auto_retry":
		if cmd.Enabled == nil {
			return fail(id, t, errors.New("enabled must be a boolean")), true
		}
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		set := m.host.SetAutoCompaction
		if t == "set_auto_retry" {
			set = m.host.SetAutoRetry
		}
		if err := set(m.current(), *cmd.Enabled); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true

	case "manage_session":
		return m.manageSession(ctx, cmd), true
	case "set_session_approval":
		if err := m.setSessionApproval(cmd.SessionID, cmd.Mode); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "set_approval_mode":
		if !validApprovalMode(cmd.Mode) {
			return fail(id, t, errors.New(`mode must be "default", "auto_edit" or "turbo"`)), true
		}
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		if err := m.host.SetApprovalMode(cmd.Mode); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true

	// ---------------- Retry ----------------
	case "abort_retry":
		m.session().AbortRetry()
		return success(id, t, nil), true

	// ---------------- Session ----------------
	case "get_session_stats":
		return success(id, t, m.current().SessionStats()), true
	case "fork_for_edit", "fork", "clone":
		return m.fork(cmd), true
	case "get_fork_messages":
		return success(id, t, map[string]any{"messages": forkMessages(m.current())}), true
	case "get_last_assistant_text":
		return success(id, t, map[string]any{"text": lastAssistantText(m.current())}), true
	case "export_markdown":
		return success(id, t, map[string]string{"markdown": conversationMarkdown(m.session().Session().Transcript())}), true
	case "set_session_archived":
		if cmd.Archived == nil {
			return fail(id, t, errors.New("archived is required")), true
		}
		m.mu.Lock()
		core := m.runner.Core()
		if cmd.SessionID == "" || core.Session().ID() != cmd.SessionID {
			m.mu.Unlock()
			return fail(id, t, errors.New("会话已经切换，请重试")), true
		}
		err := core.SetArchived(*cmd.Archived)
		m.mu.Unlock()
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "set_session_name":
		name := strings.TrimSpace(cmd.Name)
		if name == "" {
			return fail(id, t, errors.New("Session name cannot be empty")), true
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if err := m.runner.Core().SetSessionName(name); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true

	// ---------------- Messages / commands ----------------
	case "history_page", "history_detail":
		return m.historyCommand(cmd), true
	case "get_messages":
		messages, err := m.session().Session().FullTranscript()
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, map[string]any{"messages": nonNil(messages)}), true
	case "get_commands":
		return success(id, t, map[string]any{"commands": nonNil(m.session().Commands())}), true

	case "approve":
		if err := m.resolve(cmd.ToolCallID, protocol.Decision(cmd.Decision)); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "answer":
		if err := m.answer(cmd.ToolCallID, protocol.Answer{Text: strings.TrimSpace(cmd.Answer), Skipped: cmd.Skip}); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "branch":
		return m.branch(id, t, cmd.EntryID), true
	case "reload_context":
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.running {
			return fail(id, t, errRunning), true
		}
		files, err := m.runner.Core().ReloadContextFiles()
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, map[string][]string{"files": nonNil(files)}), true
	case "list_sessions":
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		m.later(func() Response {
			list, err := m.listSessions(ctx)
			if err != nil {
				return fail(id, t, err)
			}
			return success(id, t, map[string]any{"sessions": nonNil(list)})
		})
		return Response{}, false
	case "delete_session":
		return m.deleteSession(ctx, id, t, cmd.SessionID), true
	}

	if unsupported[t] {
		return fail(id, t, fmt.Errorf("Command not supported by goPi: %s", t)), true
	}
	return fail(id, t, fmt.Errorf("Unknown command: %s", t)), true
}

func (m *mode) current() coding.Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runner
}

func (m *mode) session() *coding.AgentSession { return m.current().Core() }

func (m *mode) listSessions(ctx context.Context) ([]SessionSummary, error) {
	if rh, ok := m.host.(residentListHost); ok {
		return rh.ListSessionsWithResident(ctx, m.session().Session())
	}
	return m.host.ListSessions(ctx)
}

func (m *mode) setRunnerLocked(r coding.Runtime) {
	m.runner = r
	m.resetApprovalLocked("")
	m.pendingCount.Store(0)
}

func (m *mode) startPrompt(text string, images []ai.ImageContent) error {
	prompt := userMessage(text, images)
	_, err := m.start(false, func(ctx context.Context, io protocol.RunIO, r coding.Runtime) error {
		var delivered, answered atomic.Bool
		emit := io.Emit
		io.Emit = func(ev any) {
			if start, ok := ev.(agent.MessageStart); ok && start.Message.Role() == ai.RoleUser {
				delivered.Store(true)
			}
			if end, ok := ev.(agent.MessageEnd); ok {
				if msg, ok := end.Message.(*ai.AssistantMessage); ok {
					answered.Store(msg.StopReason != ai.StopReasonError && msg.StopReason != ai.StopReasonAborted)
				}
			}
			emit(ev)
		}
		if m.history != nil {
			phase := func(name string) {
				if ctx.Err() == nil {
					emit(map[string]string{"type": protocol.RequestPhase, "phase": name})
				}
			}
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
				GetConn: func(string) { phase("connecting") },
				WroteRequest: func(info httptrace.WroteRequestInfo) {
					if info.Err == nil {
						phase("waiting")
					}
				},
			})
		}
		err := r.Run(ctx, protocol.RunRequest{Prompt: prompt}, io)
		if err == nil && ctx.Err() == nil && delivered.Load() && answered.Load() {
			m.maybeTitle(r)
		}
		if err != nil && !delivered.Load() {
			if m.history != nil {
				emit(map[string]any{"type": protocol.PromptReturned, "text": text, "images": images})
			} else if text != "" {
				emit(protocol.QueueUpdateEvent{Discarded: []string{text}})
			}
		}
		return err
	})
	return err
}

func (m *mode) start(compacting bool, op func(context.Context, protocol.RunIO, coding.Runtime) error) (<-chan struct{}, error) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return nil, errShutdown
	}
	if m.running {
		m.mu.Unlock()
		return nil, errRunning
	}
	m.running, m.compacting = true, compacting
	done := make(chan struct{})
	m.done = done
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	runner, gate := m.runner, m.gate
	m.mu.Unlock()

	go m.operate(ctx, cancel, runner, gate, op)
	return done, nil
}

func (m *mode) operate(ctx context.Context, cancel context.CancelFunc, r coding.Runtime, gate *protocol.ApprovalGate,
	op func(context.Context, protocol.RunIO, coding.Runtime) error) {
	defer cancel()
	err := op(protocol.WithAsk(ctx, m.ask), protocol.RunIO{Emit: m.emit, Approve: gate.Approve(m.emit)}, r)
	settled := protocol.AgentSettledEvent{Aborted: ctx.Err() != nil}
	if err != nil {
		settled.ErrorMessage = err.Error()
	}
	m.mu.Lock()
	// Publish settlement before a waiting prompt can start a new run.
	m.running, m.compacting, m.cancel = false, false, nil
	m.emit(settled)
	close(m.done)
	m.mu.Unlock()
}

func (m *mode) submit(ctx context.Context, cmd Command, followUp bool) (Response, bool) {
	id, t := cmd.ID, cmd.Type
	disposition, wait, err := m.trySubmit(cmd.Message, cmd.Images, followUp)
	if wait == nil {
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, map[string]string{"disposition": disposition}), true
	}
	m.later(func() Response {
		for wait != nil {
			select {
			case <-wait:
			case <-ctx.Done():
				return fail(id, t, errShutdown)
			}
			disposition, wait, err = m.trySubmit(cmd.Message, cmd.Images, followUp)
		}
		if err != nil {
			return fail(id, t, err)
		}
		return success(id, t, map[string]string{"disposition": disposition})
	})
	return Response{}, false
}

func (m *mode) trySubmit(text string, images []ai.ImageContent, followUp bool) (disposition string, wait <-chan struct{}, err error) {
	for {
		m.mu.Lock()
		running, done, runner := m.running, m.done, m.runner
		m.mu.Unlock()
		if !running {
			err := m.startPrompt(text, images)
			if errors.Is(err, errRunning) {
				continue
			}
			return "started", nil, err
		}
		q := runner.Core()
		if followUp {
			err = q.FollowUp(text, images)
		} else {
			err = q.Steer(text, images)
		}
		if errors.Is(err, protocol.ErrNotRunning) {
			return "", done, nil
		}
		return "queued", nil, err
	}
}

func (m *mode) compact(id, t, instructions string) (Response, bool) {
	var result protocol.CompactionEndEvent
	var opErr error
	done, err := m.start(true, func(ctx context.Context, io protocol.RunIO, c coding.Runtime) error {
		emit := io.Emit
		io.Emit = func(ev any) {
			if end, ok := ev.(protocol.CompactionEndEvent); ok {
				result = end
			}
			emit(ev)
		}
		opErr = c.Compact(ctx, instructions, io)
		return opErr
	})
	if err != nil {
		return fail(id, t, err), true
	}
	m.later(func() Response {
		<-done
		switch {
		case opErr != nil:
			return fail(id, t, opErr)
		case result.Result == nil:
			msg := result.ErrorMessage
			if msg == "" {
				msg = "Compaction aborted"
			}
			return fail(id, t, errors.New(msg))
		}
		return success(id, t, result.Result)
	})
	return Response{}, false
}

func (m *mode) later(f func() Response) {
	m.async.Add(1)
	go func() {
		defer m.async.Done()
		m.reply(f())
	}()
}

func (m *mode) waitApproval(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
	ch := make(chan protocol.Decision, 1)
	m.mu.Lock()
	m.pending[req.ToolCallID] = ch
	m.mu.Unlock()
	select {
	case d := <-ch:
		return d, nil
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.pending, req.ToolCallID)
		m.mu.Unlock()
		return "", ctx.Err()
	}
}

func (m *mode) resolve(toolCallID string, d protocol.Decision) error {
	switch d {
	case protocol.DecisionOnce, protocol.DecisionAlways, protocol.DecisionDeny:
	default:
		return errors.New("decision must be once, always or deny")
	}
	m.mu.Lock()
	ch, ok := m.pending[toolCallID]
	delete(m.pending, toolCallID)
	m.mu.Unlock()
	if !ok {
		return errNoPending
	}
	ch <- d
	return nil
}

// ask parks a tool's question until the client sends answer.
func (m *mode) ask(ctx context.Context, toolCallID, toolName string, q protocol.Question) (protocol.Answer, error) {
	ch := make(chan protocol.Answer, 1)
	m.mu.Lock()
	m.questions[toolCallID] = ch
	m.mu.Unlock()
	m.emit(protocol.UserQuestionEvent{ToolCallID: toolCallID, ToolName: toolName, Question: q})
	select {
	case a := <-ch:
		m.emit(protocol.UserQuestionResolvedEvent{ToolCallID: toolCallID, ToolName: toolName, Answer: a.Text, Skipped: a.Skipped})
		return a, nil
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.questions, toolCallID)
		m.mu.Unlock()
		m.emit(protocol.UserQuestionResolvedEvent{ToolCallID: toolCallID, ToolName: toolName, Aborted: true})
		return protocol.Answer{}, ctx.Err()
	}
}

func (m *mode) answer(toolCallID string, a protocol.Answer) error {
	if a.Text == "" && !a.Skipped {
		return errors.New("answer must not be empty; send skip to decline")
	}
	m.mu.Lock()
	ch, ok := m.questions[toolCallID]
	delete(m.questions, toolCallID)
	m.mu.Unlock()
	if !ok {
		return errNoAsk
	}
	ch <- a
	return nil
}

// maybeTitle names an untitled session in the background after its first
// delivered prompt. A title that arrives after a rename or a session switch
// is dropped.
func (m *mode) maybeTitle(r coding.Runtime) {
	core := r.Core()
	th, ok := m.host.(titleHost)
	if !ok || !th.SessionTitles() || core.SessionName() != "" || !core.ClaimTitle() {
		return
	}
	m.mu.Lock()
	ctx := m.titles
	if ctx == nil {
		m.mu.Unlock()
		return
	}
	m.async.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.async.Done()
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		title, err := r.GenerateTitle(ctx)
		if err != nil {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.runner.Core() != core || core.SessionName() != "" {
			return
		}
		if core.SetSessionName(title) == nil {
			m.emit(protocol.SessionRenamedEvent{SessionID: core.Session().ID(), Name: title})
		}
	}()
}

func (m *mode) state() SessionState {
	m.mu.Lock()
	r, running, compacting, approval := m.runner, m.running, m.compacting, m.sessionApproval
	m.mu.Unlock()
	st := SessionState{
		SessionApproval:     approval,
		IsStreaming:         running && !compacting,
		IsCompacting:        compacting,
		SteeringMode:        "one-at-a-time",
		FollowUpMode:        "one-at-a-time",
		PendingMessageCount: int(m.pendingCount.Load()),
	}
	stats := r.SessionStats()
	st.Model = stats.Model
	if st.Model != nil {
		st.ThinkingLevel = st.Model.ThinkingLevel
	}
	if m.history != nil {
		st.Stats = &stats
	}
	st.SessionFile, st.SessionID, st.AutoCompactionEnabled = stats.SessionFile, stats.SessionID, stats.AutoCompaction
	st.MessageCount = stats.BranchMessages
	st.SessionName = r.Core().SessionName()
	if m.host != nil {
		st.ApprovalMode = m.host.ApprovalMode()
	}
	return st
}

func (m *mode) modelCommand(cmd Command) Response {
	id, t := cmd.ID, cmd.Type
	sel, ok := m.current().(protocol.ModelSelector)
	if !ok && t != "get_available_thinking_levels" {
		return fail(id, t, errNoSupport(t))
	}
	switch t {
	case "set_model":
		if err := sel.SelectModel(protocol.ModelChoice{Provider: cmd.Provider, Model: cmd.ModelID}, true); err != nil {
			return fail(id, t, fmt.Errorf("Model not found: %s/%s (%w)", cmd.Provider, cmd.ModelID, err))
		}
		return success(id, t, sel.CurrentModel())
	case "set_thinking_level":
		if err := sel.SelectModel(protocol.ModelChoice{ThinkingLevel: cmd.Level}, true); err != nil {
			return fail(id, t, err)
		}
		return success(id, t, nil)
	}
	var levels []string
	var current protocol.ModelChoice
	if ok && m.host != nil {
		current = sel.CurrentModel()
		levels = m.host.ThinkingLevels(current.Provider, current.Model)
	}
	if len(levels) == 0 {
		levels = []string{string(ai.ThinkingOff)}
	}
	if t == "get_available_thinking_levels" {
		return success(id, t, map[string][]string{"levels": levels})
	}
	if len(levels) <= 1 {
		return success(id, t, jsonNull)
	}
	next := levels[(slices.Index(levels, current.ThinkingLevel)+1)%len(levels)]
	if err := sel.SelectModel(protocol.ModelChoice{ThinkingLevel: next}, true); err != nil {
		return fail(id, t, err)
	}
	return success(id, t, map[string]string{"level": next})
}

func (m *mode) emit(ev any) {
	if q, ok := ev.(protocol.QueueUpdateEvent); ok {
		m.pendingCount.Store(int64(len(q.Steering) + len(q.FollowUp)))
		if m.history != nil && len(q.Returned) > 0 {
			for _, draft := range q.Returned {
				m.out.write(map[string]any{"type": protocol.PromptReturned, "text": draft.Text, "images": draft.Images})
			}
			q.Discarded = nil
			ev = q
		}
	}
	m.out.write(ev)
}

func (m *mode) reply(r Response) { m.out.write(r) }

// A stalled peer must not hold the session lock. Bound queued bytes and
// fail the connection on overflow rather than silently dropping events.
func newWriter(out io.Writer, cancel context.CancelFunc) *writer {
	w := &writer{w: out, lines: make(chan []byte, 4096), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(w.done)
		for line := range w.lines {
			n, err := out.Write(line)
			w.pending.Add(-int64(len(line)))
			if err == nil && n != len(line) {
				err = io.ErrShortWrite
			}
			if err != nil {
				w.fail(err)
				return
			}
		}
	}()
	return w
}

func (w *writer) fail(err error) {
	w.once.Do(func() { w.err = err; w.cancel() })
}
func (w *writer) finish() error {
	w.mu.Lock()
	w.closed = true
	close(w.lines)
	w.mu.Unlock()
	select {
	case <-w.done:
		return w.err
	case <-time.After(5 * time.Second):
		return errors.New("RPC output did not drain")
	}
}

type writer struct {
	closed  bool
	lines   chan []byte
	done    chan struct{}
	pending atomic.Int64
	cancel  context.CancelFunc
	once    sync.Once
	err     error
	mu      sync.Mutex
	w       io.Writer
}

func (w *writer) write(v any) {
	line, err := serializeJSONLine(v)
	if err != nil {
		line, _ = serializeJSONLine(map[string]string{"type": "marshal_error", "error": err.Error()})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if w.lines == nil {
		_, w.err = w.w.Write(line)
		return
	}
	if w.pending.Add(int64(len(line))) <= 128<<20 {
		select {
		case w.lines <- line:
			return
		default:
		}
	}
	w.pending.Add(-int64(len(line)))
	w.fail(errors.New("RPC output queue full"))
}

func success(id, command string, data any) Response {
	return Response{ID: id, Type: "response", Command: command, Success: true, Data: data}
}

func fail(id, command string, err error) Response {
	return Response{ID: id, Type: "response", Command: command, Success: false, Error: err.Error()}
}

func errNoSupport(command string) error {
	return fmt.Errorf("this session does not support %s", command)
}

func userMessage(text string, images []ai.ImageContent) *ai.UserMessage {
	m := &ai.UserMessage{Timestamp: time.Now().UnixMilli()}
	if text != "" || len(images) == 0 {
		m.Content = append(m.Content, ai.TextContent{Text: text})
	}
	for _, img := range images {
		m.Content = append(m.Content, img)
	}
	return m
}

func textOf(content []ai.Content) string {
	var b strings.Builder
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
