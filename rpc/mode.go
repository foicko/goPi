package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/protocol"
)

type Options struct {
	PagedHistory  bool
	In            io.Reader
	Out           io.Writer
	Runner        protocol.Runner
	Host          Host
	NeedsApproval func(toolName string) bool
}

var (
	errRunning   = errors.New("session is already running; wait for it to finish or abort it")
	errNoHost    = errors.New("this RPC host cannot do that")
	errShutdown  = errors.New("RPC mode is shutting down")
	errNoPending = errors.New("no pending approval with this toolCallId")
)

var unsupported = map[string]bool{
	"cycle_model": true, "set_steering_mode": true, "set_follow_up_mode": true,
	"bash": true, "abort_bash": true, "export_html": true, "get_entries": true, "get_tree": true,
}

type mode struct {
	history *historySnapshot
	out     *writer
	host    Host
	needs   func(string) bool

	pendingCount atomic.Int64

	mu         sync.Mutex
	runner     protocol.Runner
	gate       *protocol.ApprovalGate
	running    bool
	compacting bool
	cancel     context.CancelFunc
	done       chan struct{}
	pending    map[string]chan protocol.Decision
	closing    bool

	async sync.WaitGroup
}

func Run(ctx context.Context, o Options) error {
	m := &mode{
		out:     &writer{w: o.Out},
		host:    o.Host,
		needs:   o.NeedsApproval,
		pending: map[string]chan protocol.Decision{},
	}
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
	m.shutdown()
	return err
}

func (m *mode) shutdown() {
	m.mu.Lock()
	m.closing = true
	cancel, done := m.cancel, m.done
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	m.async.Wait()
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
		c, ok := m.current().(protocol.QueueClearer)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		steering, followUp := c.ClearQueue()
		return success(id, t, map[string][]string{"steering": nonNil(steering), "followUp": nonNil(followUp)}), true

	case "new_session", "switch_session":
		return m.replaceSession(cmd), true

	// ---------------- State ----------------
	case "get_state":
		return success(id, t, m.state()), true

	// ---------------- Model ----------------
	case "set_model":
		sel, ok := m.current().(protocol.ModelSelector)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		if err := sel.SelectModel(protocol.ModelChoice{Provider: cmd.Provider, Model: cmd.ModelID}, true); err != nil {
			return fail(id, t, fmt.Errorf("Model not found: %s/%s (%w)", cmd.Provider, cmd.ModelID, err)), true
		}
		return success(id, t, sel.CurrentModel()), true
	case "get_available_models":
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		return success(id, t, map[string][]ModelInfo{"models": nonNil(m.host.AvailableModels())}), true

	// ---------------- Thinking ----------------
	case "set_thinking_level":
		sel, ok := m.current().(protocol.ModelSelector)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		if err := sel.SelectModel(protocol.ModelChoice{ThinkingLevel: cmd.Level}, true); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "cycle_thinking_level":
		return m.cycleThinkingLevel(id, t), true
	case "get_available_thinking_levels":
		return success(id, t, map[string][]string{"levels": m.thinkingLevels()}), true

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

	case "set_approval_mode":
		if cmd.Mode != "default" && cmd.Mode != "turbo" {
			return fail(id, t, errors.New(`mode must be "default" or "turbo"`)), true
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
		a, ok := m.current().(protocol.RetryAborter)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		a.AbortRetry()
		return success(id, t, nil), true

	// ---------------- Session ----------------
	case "get_session_stats":
		r, ok := m.current().(protocol.StatsReporter)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		return success(id, t, r.SessionStats()), true
	case "fork_for_edit", "fork", "clone":
		return m.fork(cmd), true
	case "get_fork_messages":
		return success(id, t, map[string]any{"messages": forkMessages(m.current())}), true
	case "get_last_assistant_text":
		return success(id, t, map[string]any{"text": lastAssistantText(m.current())}), true
	case "export_markdown":
		return success(id, t, map[string]string{"markdown": conversationMarkdown(exportMessages(m.current()))}), true
	case "set_session_archived":
		if cmd.Archived == nil {
			return fail(id, t, errors.New("archived is required")), true
		}
		runner := m.current()
		archiver, ok := runner.(protocol.SessionArchiver)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		stats, ok := runner.(protocol.StatsReporter)
		if !ok || cmd.SessionID == "" || stats.SessionStats().SessionID != cmd.SessionID {
			return fail(id, t, errors.New("会话已经切换，请重试")), true
		}
		if err := archiver.SetArchived(*cmd.Archived); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true
	case "set_session_name":
		name := strings.TrimSpace(cmd.Name)
		if name == "" {
			return fail(id, t, errors.New("Session name cannot be empty")), true
		}
		n, ok := m.current().(protocol.SessionNamer)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		if err := n.SetSessionName(name); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, nil), true

	// ---------------- Messages / commands ----------------
	case "history_page", "history_detail":
		return m.historyCommand(cmd), true
	case "get_messages":
		if reader, ok := m.current().(historyReader); ok && m.history != nil {
			entries := reader.HistoryEntries()
			messages := make([]ai.Message, 0, len(entries))
			for _, e := range entries {
				message, err := e.FullMessage()
				if err != nil {
					return fail(id, t, err), true
				}
				messages = append(messages, message)
			}
			return success(id, t, map[string]any{"messages": messages}), true
		}
		return success(id, t, map[string]any{"messages": transcript(m.current())}), true
	case "get_commands":
		var commands []protocol.Command
		if c, ok := m.current().(protocol.CommandLister); ok {
			commands = c.Commands()
		}
		return success(id, t, map[string]any{"commands": nonNil(commands)}), true

	case "approve":
		if err := m.resolve(cmd.ToolCallID, protocol.Decision(cmd.Decision)); err != nil {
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
		r, ok := m.runner.(protocol.ContextReloader)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		files, err := r.ReloadContextFiles()
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, map[string][]string{"files": nonNil(files)}), true
	case "list_sessions":
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		list, err := m.host.ListSessions(ctx)
		if err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, map[string]any{"sessions": nonNil(list)}), true
	case "delete_session":
		return m.deleteSession(ctx, id, t, cmd.SessionID), true
	}

	if unsupported[t] {
		return fail(id, t, fmt.Errorf("Command not supported by goPi: %s", t)), true
	}
	return fail(id, t, fmt.Errorf("Unknown command: %s", t)), true
}

func (m *mode) current() protocol.Runner {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runner
}

func (m *mode) setRunnerLocked(r protocol.Runner) {
	m.runner = r
	m.gate = &protocol.ApprovalGate{Needs: m.needs, Ask: m.ask}
	m.pendingCount.Store(0)
}

func (m *mode) startPrompt(text string, images []ai.ImageContent) error {
	prompt := userMessage(text, images)
	return m.start(false, func(ctx context.Context, io protocol.RunIO, r protocol.Runner) error {
		var delivered atomic.Bool
		emit := io.Emit
		io.Emit = func(ev any) {
			if start, ok := ev.(agent.MessageStart); ok && start.Message.Role() == ai.RoleUser {
				delivered.Store(true)
			}
			emit(ev)
		}
		if m.history != nil {
			phase := func(name string) {
				if ctx.Err() == nil {
					emit(map[string]string{"type": "request_phase", "phase": name})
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
		if err != nil && !delivered.Load() {
			if m.history != nil {
				emit(map[string]any{"type": "prompt_returned", "text": text, "images": images})
			} else if text != "" {
				emit(protocol.QueueUpdateEvent{Discarded: []string{text}})
			}
		}
		return err
	})
}

func (m *mode) start(compacting bool, op func(context.Context, protocol.RunIO, protocol.Runner) error) error {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return errShutdown
	}
	if m.running {
		m.mu.Unlock()
		return errRunning
	}
	m.running, m.compacting = true, compacting
	m.done = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	runner, gate := m.runner, m.gate
	m.mu.Unlock()

	go m.operate(ctx, cancel, runner, gate, op)
	return nil
}

func (m *mode) operate(ctx context.Context, cancel context.CancelFunc, r protocol.Runner, gate *protocol.ApprovalGate,
	op func(context.Context, protocol.RunIO, protocol.Runner) error) {
	defer cancel()
	err := op(ctx, protocol.RunIO{Emit: m.emit, Approve: gate.Approve(m.emit)}, r)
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
		q, ok := runner.(protocol.Queuer)
		if !ok {
			return "", nil, errRunning
		}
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
	c, ok := m.current().(protocol.Compactor)
	if !ok {
		return fail(id, t, errNoSupport(t)), true
	}
	var result protocol.CompactionEndEvent
	var opErr error
	err := m.start(true, func(ctx context.Context, io protocol.RunIO, _ protocol.Runner) error {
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
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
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

func (m *mode) ask(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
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

func (m *mode) state() SessionState {
	m.mu.Lock()
	r, running, compacting := m.runner, m.running, m.compacting
	m.mu.Unlock()
	st := SessionState{
		IsStreaming:         running && !compacting,
		IsCompacting:        compacting,
		SteeringMode:        "one-at-a-time",
		FollowUpMode:        "one-at-a-time",
		PendingMessageCount: int(m.pendingCount.Load()),
	}
	if sel, ok := r.(protocol.ModelSelector); ok {
		if c := sel.CurrentModel(); c.Model != "" {
			st.Model, st.ThinkingLevel = &c, c.ThinkingLevel
		}
	}
	var count *int
	if s, ok := r.(protocol.StatsReporter); ok {
		stats := s.SessionStats()
		count = stats.BranchMessages
		if m.history != nil {
			st.Stats = &stats
		}
		st.SessionFile, st.SessionID, st.AutoCompactionEnabled = stats.SessionFile, stats.SessionID, stats.AutoCompaction
	}
	if count != nil {
		st.MessageCount = *count
	} else {
		st.MessageCount = len(transcript(r))
	}
	if n, ok := r.(protocol.SessionNamer); ok {
		st.SessionName = n.SessionName()
	}
	if m.host != nil {
		st.ApprovalMode = m.host.ApprovalMode()
	}
	return st
}

func (m *mode) thinkingLevels() []string {
	sel, ok := m.current().(protocol.ModelSelector)
	if !ok || m.host == nil {
		return []string{string(ai.ThinkingOff)}
	}
	c := sel.CurrentModel()
	levels := m.host.ThinkingLevels(c.Provider, c.Model)
	if len(levels) == 0 {
		return []string{string(ai.ThinkingOff)}
	}
	return levels
}

func (m *mode) cycleThinkingLevel(id, t string) Response {
	sel, ok := m.current().(protocol.ModelSelector)
	if !ok {
		return fail(id, t, errNoSupport(t))
	}
	levels := m.thinkingLevels()
	if len(levels) <= 1 {
		return success(id, t, jsonNull)
	}
	cur := sel.CurrentModel().ThinkingLevel
	next := levels[0]
	for i, l := range levels {
		if l == cur {
			next = levels[(i+1)%len(levels)]
			break
		}
	}
	if err := sel.SelectModel(protocol.ModelChoice{ThinkingLevel: next}, true); err != nil {
		return fail(id, t, err)
	}
	return success(id, t, map[string]string{"level": next})
}

func (m *mode) emit(ev any) {
	if q, ok := ev.(protocol.QueueUpdateEvent); ok {
		m.pendingCount.Store(int64(len(q.Steering) + len(q.FollowUp)))
	}
	m.out.write(ev)
}

func (m *mode) reply(r Response) { m.out.write(r) }

type writer struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *writer) write(v any) {
	line, err := serializeJSONLine(v)
	if err != nil {
		line, _ = serializeJSONLine(map[string]string{"type": "marshal_error", "error": err.Error()})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.w.Write(line)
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
