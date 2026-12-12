// 【RPC 模式】本文件属于 2026-12-10 移植的 RPC 模式（分支 rpc-mode，回退点是标签 pre-rpc-mode）。
//
// Package rpc 移植 pi 的 RPC 模式（packages/coding-agent/src/modes/rpc/rpc-mode.ts）：
// 把 agent 当成一个长期运行的子进程，宿主程序（IDE 插件、桌面端界面……）往它的 stdin 写 JSONL 命令，
// 从 stdout 读回应和事件。pi 的文档是 packages/coding-agent/docs/rpc.md，goPi 的用法见 docs/rpc.md。
//
//	Run            ← runRpcMode
//	(*mode).handle ← handleCommand（按命令类型分派）
//	(*mode).line   ← handleInputLine（解析一行、出错时回 parse 错误）
//	(*mode).emit   ← session.subscribe 里的 output(toJsonEvent(event))
//	(*mode).shutdown ← shutdown
//
// RPC 一次处理一个会话操作，Run 返回后发送 agent_settled；需要审批时等待宿主回复。
//
// 和 pi 的差别（有意的）：
//   - 事件写出去时和 pi 一样是事件对象本身，一行一个。
//   - goPi 有工具审批：需要审批时发 tool_approval_request 事件，客户端用 approve 命令回复。
//   - 启动时、以及换了会话（new_session / switch_session / fork / clone / branch）之后，先发一个
//     session_loaded 事件，带着当前会话的全部消息：客户端可以重建会话状态，
//     不需要另外调用 get_messages（pi 没有这个事件）。
//   - steer / follow_up 在空闲时直接开始一次运行（disposition 为 "started"）；
//     pi 在空闲时也把它们排进队列，等下一次 prompt。
//   - 进程级的事情（信号、stdout 背压、扩展请求的关机）按 Go 的方式处理，见 Run 和 writer。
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
	"gopi/session"
)

// Options 是 RPC 模式的输入。
type Options struct {
	PagedHistory bool
	In           io.Reader // 命令从这里读（通常是 os.Stdin）
	Out          io.Writer // 回应和事件写到这里（通常是 os.Stdout）；只放协议记录，日志一律写 stderr
	// Runner 是一开始的会话。
	Runner protocol.Runner
	// Host 创建、切换会话，读写设置；可以为 nil（测试）。
	Host Host
	// NeedsApproval 决定一个工具调用要不要问客户端；nil 表示都要问（和 protocol.ApprovalGate 一样）。
	// 它在每次工具调用时调用，所以可以读当前的设置（Turbo 模式）。
	NeedsApproval func(toolName string) bool
}

var (
	errRunning   = errors.New("session is already running; wait for it to finish or abort it")
	errNoHost    = errors.New("this RPC host cannot do that")
	errShutdown  = errors.New("RPC mode is shutting down")
	errNoPending = errors.New("no pending approval with this toolCallId")
)

// unsupported 是 pi 有、goPi 没有实现的命令（见 types.go 开头）。
var unsupported = map[string]bool{
	"cycle_model": true, "set_steering_mode": true, "set_follow_up_mode": true,
	"bash": true, "abort_bash": true, "export_html": true, "get_entries": true, "get_tree": true,
}

// mode 是一次 RPC 模式运行的全部状态（pi 的 runRpcMode 里那些闭包变量）。
type mode struct {
	history *historySnapshot
	out     *writer
	host    Host
	needs   func(string) bool

	// pendingCount 是插话 + 追加队列里的消息数，从 queue_update 事件里记下来（get_state 的 pendingMessageCount）。
	// 用原子变量而不是 mu：emit 会在持有 mu 时被调用（agent_settled、session_loaded）。
	pendingCount atomic.Int64

	mu         sync.Mutex
	runner     protocol.Runner
	gate       *protocol.ApprovalGate // 一个会话一个："总是允许"只在这个会话里有效
	running    bool                   // 有一个操作（Run 或 Compact）在进行
	compacting bool                   // 进行中的操作是手动压缩
	cancel     context.CancelFunc
	done       chan struct{} // 当前操作结束（agent_settled 发出）时关闭
	pending    map[string]chan protocol.Decision
	closing    bool // 正在关机：不再开始新的操作

	async sync.WaitGroup // 还没回复的异步命令（abort、compact、等运行结束的插话）
}

// Run 对应 pi 的 runRpcMode：发出第一个 session_loaded，然后一行一行地处理命令，直到 stdin 关闭（EOF）或 ctx 被取消。
// 退出前中断正在进行的操作，并等它收尾（事件序列完整、会话文件写完），再等所有异步命令回复完。
//
// 返回 nil 表示正常结束（stdin 关闭或 ctx 取消）；读 stdin 出错时返回那个错误。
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
	m.setRunnerLocked(o.Runner)
	m.emit(m.loadedEvent(o.Runner))

	// 读 stdin 放在单独的 goroutine 里：Read 没法被取消，ctx 被取消时主循环直接走，不等它。
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		readErr <- readJSONLines(o.In, func(line []byte) {
			// 复制一份：读取器会复用缓冲区。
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
			// 命令按到达顺序同步处理（prompt 之后紧跟的 steer 一定看到 prompt 已经开始），
			// 只有需要等待的命令（abort、compact……）把"等待 + 回复"放进 goroutine。
			m.line(ctx, line)
		case err = <-readErr:
			break loop // stdin 关闭（pi 的 process.stdin.on("end", shutdown)）
		case <-ctx.Done():
			break loop // Ctrl+C / SIGTERM
		}
	}
	m.shutdown()
	return err
}

// shutdown 对应 pi 的 shutdown：不再接受新操作，中断正在进行的操作并等它发出 agent_settled，
// 再等异步命令把回应写完。和 pi 不同，这里不 os.Exit，由调用方返回退出码。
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

// line 对应 pi 的 handleInputLine：解析一行 JSON，交给 handle；解析失败回 command 为 "parse" 的错误。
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

// handle 对应 pi 的 handleCommand：按命令类型分派。ok 为 false 表示回应会在之后由 goroutine 发出
// （pi 里 prompt 返回 undefined、之后再 output 的写法）。
func (m *mode) handle(ctx context.Context, cmd Command) (resp Response, ok bool) {
	id, t := cmd.ID, cmd.Type
	if isSettingsCommand(t) {
		return m.settings(ctx, cmd)
	}
	switch t {
	// ---------------- Prompting ----------------
	case "prompt":
		behavior := cmd.StreamingBehavior
		if behavior != "" && behavior != "steer" && behavior != "followUp" {
			return fail(id, t, fmt.Errorf("streamingBehavior must be \"steer\" or \"followUp\", got %q", behavior)), true
		}
		if behavior == "" {
			// pi：运行中发 prompt 又没说是插话还是追加，就报错。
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
		// pi：中断当前操作，等会话空闲了再回复。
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

	case "new_session":
		// pi 的 parentSession 参数（记下"从哪个会话来"）goPi 不支持，忽略。
		return m.replaceSession(id, t, func() (protocol.Runner, error) {
			if m.host == nil {
				return nil, errNoHost
			}
			return m.host.NewSession()
		}, map[string]bool{"cancelled": false})

	// ---------------- State ----------------
	case "get_state":
		return success(id, t, m.state()), true

	// ---------------- Model ----------------
	case "set_model":
		sel, ok := m.current().(protocol.ModelSelector)
		if !ok {
			return fail(id, t, errNoSupport(t)), true
		}
		// persist：和 pi 的 setModel 一样，换的模型也成为新会话的默认值。
		if err := sel.SelectModel(protocol.ModelChoice{Provider: cmd.Provider, Model: cmd.ModelID}, true); err != nil {
			return fail(id, t, fmt.Errorf("Model not found: %s/%s (%w)", cmd.Provider, cmd.ModelID, err)), true
		}
		return success(id, t, sel.CurrentModel()), true
	case "get_available_models":
		if m.host == nil {
			return fail(id, t, errNoHost), true
		}
		return success(id, t, map[string][]ModelInfo{"models": nonNilModels(m.host.AvailableModels())}), true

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

	case "set_approval_mode": // goPi：桌面端输入栏的审批模式菜单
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
	case "switch_session":
		if strings.TrimSpace(cmd.SessionPath) == "" {
			return fail(id, t, errors.New("sessionPath is required")), true
		}
		return m.replaceSession(id, t, func() (protocol.Runner, error) {
			if m.host == nil {
				return nil, errNoHost
			}
			return m.host.SwitchSession(cmd.SessionPath)
		}, map[string]bool{"cancelled": false})
	case "fork_for_edit":
		return m.forkForEdit(id, t, cmd.EditTimestamp), true
	case "fork", "clone":
		return m.fork(id, t, cmd.EntryID, t == "clone"), true
	case "get_fork_messages":
		return success(id, t, map[string]any{"messages": forkMessages(m.current())}), true
	case "get_last_assistant_text":
		return success(id, t, map[string]any{"text": lastAssistantText(m.current())}), true
	case "export_markdown":
		messages := []ai.Message{}
		if reader, ok := m.current().(historyReader); ok {
			for _, entry := range reader.HistoryEntries() {
				messages = append(messages, entry.Message)
			}
		} else {
			messages = transcript(m.current())
		}
		return success(id, t, map[string]string{"markdown": conversationMarkdown(messages)}), true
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
		if commands == nil {
			commands = []protocol.Command{}
		}
		return success(id, t, map[string]any{"commands": commands}), true

	// ---------------- goPi 自己加的命令 ----------------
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
		if list == nil {
			list = []SessionSummary{}
		}
		return success(id, t, map[string]any{"sessions": list}), true
	case "delete_session":
		return m.deleteSession(ctx, id, t, cmd.SessionID), true
	}

	if unsupported[t] {
		return fail(id, t, fmt.Errorf("Command not supported by goPi: %s", t)), true
	}
	return fail(id, t, fmt.Errorf("Unknown command: %s", t)), true
}

// ---------------------------------------------------------------------------
// 运行生命周期：Prompt / Compact / operate / Abort（写法来自已归档的 server/session.go）
// ---------------------------------------------------------------------------

// current 返回当前会话的 Runner。
func (m *mode) current() protocol.Runner {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runner
}

// setRunnerLocked 换成另一个会话：新的 Runner、新的审批门（"总是允许"不带到别的会话）。
// 调用时持有 m.mu（启动时还没有别的 goroutine，不持有也可以）。
func (m *mode) setRunnerLocked(r protocol.Runner) {
	m.runner = r
	m.gate = &protocol.ApprovalGate{Needs: m.needs, Ask: m.ask}
	m.pendingCount.Store(0)
}

// startPrompt 开始一次运行并立刻返回（pi 的 session.prompt 在 preflight 成功后就回复 "started"）。
// 已经有操作在进行时返回 errRunning。
func (m *mode) startPrompt(text string, images []ai.ImageContent) error {
	prompt := userMessage(text, images)
	return m.start(false, func(ctx context.Context, io protocol.RunIO, r protocol.Runner) error {
		// started 只确认 RPC 已受理。配置或写盘预检失败时，把尚未进入会话的草稿退回。
		var delivered atomic.Bool
		emit := io.Emit
		io.Emit = func(ev any) {
			if start, ok := ev.(agent.MessageStart); ok && start.Message.Role() == ai.RoleUser {
				delivered.Store(true)
			}
			emit(ev)
		}
		// 仅桌面端订阅连接阶段；不发送地址、请求头或密钥。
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

// start 开始一个操作（Run 或 Compact），在自己的 goroutine 里进行，结束后发 agent_settled。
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
	// ctx 不从任何命令派生：只有 abort 和关机能取消它。
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	runner, gate := m.runner, m.gate
	m.mu.Unlock()

	go m.operate(ctx, cancel, runner, gate, op)
	return nil
}

// operate 对应 server.Session.operate：跑一个操作，然后在同一把锁里把 running 置回 false 并发出 agent_settled，
// 这样客户端收到 agent_settled 后马上发的下一条 prompt 不会被拒绝（契约规则 23）。
func (m *mode) operate(ctx context.Context, cancel context.CancelFunc, r protocol.Runner, gate *protocol.ApprovalGate,
	op func(context.Context, protocol.RunIO, protocol.Runner) error) {
	defer cancel()
	err := op(ctx, protocol.RunIO{Emit: m.emit, Approve: gate.Approve(m.emit)}, r)
	settled := protocol.AgentSettledEvent{Aborted: ctx.Err() != nil}
	if err != nil {
		settled.ErrorMessage = err.Error()
	}
	m.mu.Lock()
	m.running, m.compacting, m.cancel = false, false, nil
	m.emit(settled)
	close(m.done)
	m.mu.Unlock()
}

// submit 处理插话 / 追加（steer、follow_up，以及带 streamingBehavior 的 prompt），和 server.Session.queue 的逻辑相同：
//   - 没有在运行：就是一条普通的 prompt，开始一次运行（disposition "started"，goPi 的做法）；
//   - 在运行：交给 Runner 的队列（"queued"）；
//   - 运行"刚好在结束"（Runner 返回 ErrNotRunning）：等这次操作结束再试一次。这一步要等，
//     所以放进 goroutine，回应之后再发（ok 为 false）。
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

// trySubmit 试一次 submit。wait 不为 nil 表示要等这个 channel 关闭（当前操作结束）后再试。
func (m *mode) trySubmit(text string, images []ai.ImageContent, followUp bool) (disposition string, wait <-chan struct{}, err error) {
	for {
		m.mu.Lock()
		running, done, runner := m.running, m.done, m.runner
		m.mu.Unlock()
		if !running {
			err := m.startPrompt(text, images)
			if errors.Is(err, errRunning) {
				continue // 另一个 goroutine 抢先开始了一次运行：这次就排进它的队列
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

// compact 对应 pi 的 compact 命令：等压缩做完再回复，data 是压缩结果（pi 的 CompactionResult）。
// 压缩是一个单独的操作：发 compaction_start / compaction_end，最后是 agent_settled。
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
		<-done // done 关闭之前 operate 已经写完了 result 和 opErr（channel 的关闭建立了先后关系）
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

// later 在 goroutine 里等待，然后写出回应。关机时 Run 会等所有这样的 goroutine 结束。
func (m *mode) later(f func() Response) {
	m.async.Add(1)
	go func() {
		defer m.async.Done()
		m.reply(f())
	}()
}

// ---------------------------------------------------------------------------
// 审批（goPi）：和 server.Session 的 ask / Resolve 一样，只是回复来自 approve 命令
// ---------------------------------------------------------------------------

// ask 是 ApprovalGate 的 Ask：登记一个等待中的审批，阻塞到客户端发来 approve 或运行被中断。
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

// resolve 把客户端的审批决定交给正在等待的工具调用。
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
	ch <- d // 带 1 个缓冲，不会阻塞
	return nil
}

// ---------------------------------------------------------------------------
// 换会话：new_session / switch_session / fork / clone / branch
// ---------------------------------------------------------------------------

// replaceSession 在空闲时换成 open 打开的会话，并发出 session_loaded。
// 整个过程持有 m.mu：换会话很快（读一个文件），这样也不会有一条 prompt 插到中间。
func (m *mode) replaceSession(id, t string, open func() (protocol.Runner, error), data any) (Response, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning), true
	}
	r, err := open()
	if err != nil {
		return fail(id, t, err), true
	}
	m.setRunnerLocked(r)
	m.emit(m.loadedEvent(r))
	return success(id, t, data), true
}

// fork 对应 pi 的 fork / clone 命令：分出一个新会话并切换过去。已保存的原会话可通过 switch_session 打开。
// fork 的 entryId 是一条用户消息的条目 ID（get_fork_messages 给出），回应里的 text 是那条消息的文字。
func (m *mode) fork(id, t, entryID string, clone bool) Response {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning)
	}
	f, ok := m.runner.(protocol.Forker)
	if !ok {
		return fail(id, t, errNoSupport(t))
	}
	var ts int64
	if !clone {
		var err error
		if ts, err = userMessageTimestamp(m.runner, entryID); err != nil {
			return fail(id, t, err)
		}
	}
	res, err := f.Fork(ts, clone)
	if err != nil {
		return fail(id, t, err)
	}
	m.setRunnerLocked(res.Runner)
	m.emit(m.loadedEvent(res.Runner))
	if clone {
		return success(id, t, map[string]bool{"cancelled": false})
	}
	return success(id, t, map[string]any{"text": res.Text, "cancelled": false})
}

// branch（goPi 的重新编辑命令）：在同一个会话文件里从某条用户消息重新开始，之后的内容不再是当前路线。
// 回应里的 text 是那条消息的文字，客户端放回输入框；之后发出 session_loaded。
func (m *mode) branch(id, t, entryID string) Response {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning)
	}
	b, ok := m.runner.(protocol.Brancher)
	if !ok {
		return fail(id, t, errNoSupport(t))
	}
	ts, err := userMessageTimestamp(m.runner, entryID)
	if err != nil {
		return fail(id, t, err)
	}
	res, err := b.Branch(ts)
	if err != nil {
		return fail(id, t, err)
	}
	m.emit(m.loadedEvent(m.runner))
	return success(id, t, map[string]string{"text": res.Text})
}

// ---------------------------------------------------------------------------
// 查询
// ---------------------------------------------------------------------------

// state 对应 pi 的 get_state。
func (m *mode) state() SessionState {
	m.mu.Lock()
	r, running, compacting := m.runner, m.running, m.compacting
	m.mu.Unlock()
	st := SessionState{
		IsStreaming:  running && !compacting,
		IsCompacting: compacting,
		// goPi 的插话 / 追加模式在创建会话时定下（agent.Options），都是 pi 的默认值 one-at-a-time，RPC 不能改。
		SteeringMode:        "one-at-a-time",
		FollowUpMode:        "one-at-a-time",
		PendingMessageCount: int(m.pendingCount.Load()),
		MessageCount:        len(transcript(r)),
	}
	if sel, ok := r.(protocol.ModelSelector); ok {
		if c := sel.CurrentModel(); c.Model != "" {
			st.Model, st.ThinkingLevel = &c, c.ThinkingLevel
		}
	}
	if s, ok := r.(protocol.StatsReporter); ok {
		stats := s.SessionStats()
		st.SessionFile, st.SessionID, st.AutoCompactionEnabled = stats.SessionFile, stats.SessionID, stats.AutoCompaction
	}
	if n, ok := r.(protocol.SessionNamer); ok {
		st.SessionName = n.SessionName()
	}
	if m.host != nil {
		st.ApprovalMode = m.host.ApprovalMode()
	}
	return st
}

// thinkingLevels 是当前模型可选的思考强度。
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

// cycleThinkingLevel 对应 pi 的 cycle_thinking_level：换到下一个可选的思考强度；只有一个可选时回 data: null。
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

// historyReader 是 Runner 可选实现的接口：当前路线上显示的消息和它们的会话条目 ID（session.HistoryEntries）。
type historyReader interface {
	HistoryEntries() []session.HistoryEntry
}

// forkMessage 是 get_fork_messages 的一项（pi 的 getUserMessagesForForking）。
type forkMessage struct {
	EntryID string `json:"entryId"`
	Text    string `json:"text"`
}

// forkMessages 列出当前路线上可以作为 fork / branch 起点的用户消息。
func forkMessages(r protocol.Runner) []forkMessage {
	out := []forkMessage{}
	h, ok := r.(historyReader)
	if !ok {
		return out
	}
	for _, e := range h.HistoryEntries() {
		u, ok := e.Message.(*ai.UserMessage)
		if !ok {
			continue
		}
		if _, isSummary := session.SummaryOf(u); !isSummary { // 压缩摘要也是一条 user 消息，不能当起点
			out = append(out, forkMessage{EntryID: e.ID, Text: textOf(u.Content)})
		}
	}
	return out
}

// userMessageTimestamp 把条目 ID 换成那条用户消息的 timestamp：goPi 的 Forker / Brancher 按 timestamp 找消息
// RPC 沿用 pi 的条目 ID，在这里转换。
func userMessageTimestamp(r protocol.Runner, entryID string) (int64, error) {
	if entryID == "" {
		return 0, errors.New("entryId is required")
	}
	if h, ok := r.(historyReader); ok {
		for _, e := range h.HistoryEntries() {
			if u, ok := e.Message.(*ai.UserMessage); ok && e.ID == entryID {
				return u.Timestamp, nil
			}
		}
	}
	return 0, fmt.Errorf("Entry not found: %s", entryID)
}

// transcript 是界面要显示的全部消息（pi 的 session.messages）。
func transcript(r protocol.Runner) []ai.Message {
	if t, ok := r.(protocol.TranscriptReader); ok {
		if msgs := t.Transcript(); msgs != nil {
			return msgs
		}
	}
	return []ai.Message{}
}

// lastAssistantText 对应 pi 的 getLastAssistantText：最后一条有文字的 assistant 消息的文字；没有时为 nil（JSON 的 null）。
func lastAssistantText(r protocol.Runner) *string {
	msgs := transcript(r)
	for i := len(msgs) - 1; i >= 0; i-- {
		a, ok := msgs[i].(*ai.AssistantMessage)
		if !ok {
			continue
		}
		if text := textOf(a.Content); text != "" {
			return &text
		}
	}
	return nil
}

// loadedEvent 生成 session_loaded（和 server.Session.loadedEvent 相同，多一个会话 ID）。
func (m *mode) loadedEvent(r protocol.Runner) any {
	var ev protocol.SessionLoadedEvent
	if reader, ok := r.(historyReader); ok && m.history != nil {
		m.history.entries = reader.HistoryEntries()
		ev.Messages = make([]ai.Message, len(m.history.entries))
		for i, e := range m.history.entries {
			ev.Messages[i] = e.Message
		}
	} else {
		if m.history != nil {
			m.history.entries = nil
		}
		ev.Messages = transcript(r)
	}
	var file string
	if s, ok := r.(protocol.StatsReporter); ok {
		stats := s.SessionStats()
		ev.SessionID, file = stats.SessionID, stats.SessionFile
	}
	if reporter, ok := r.(protocol.UsageReporter); ok {
		usage, compactions := reporter.SessionUsage()
		ev.Usage = &usage
		ev.CompactionUsage = compactions
	}
	if timer, ok := r.(protocol.TaskTimer); ok {
		ev.TaskDurations = timer.TaskDurations()
	}
	if h := m.history; h != nil {
		h.id++
		h.messages, h.durations = ev.Messages, ev.TaskDurations
		page := h.page(len(h.messages))
		page["type"] = protocol.SessionLoaded
		page["sessionId"] = ev.SessionID
		page["sessionFile"] = file
		page["usage"] = ev.Usage
		return page
	}
	return ev
}

// ---------------------------------------------------------------------------
// 输出
// ---------------------------------------------------------------------------

// emit 是交给 agent 的 RunIO.Emit：把事件写成一行。它可能在持有 m.mu 时被调用，所以自己不拿 m.mu。
func (m *mode) emit(ev any) {
	if q, ok := ev.(protocol.QueueUpdateEvent); ok {
		m.pendingCount.Store(int64(len(q.Steering) + len(q.FollowUp)))
	}
	m.out.write(ev)
}

// reply 写一条回应。
func (m *mode) reply(r Response) { m.out.write(r) }

// writer 把记录一行一行地写出去。agent 并行执行工具时事件来自多个 goroutine，加锁保证每行完整。
//
// 背压：写 stdout 的管道满了时 Write 会阻塞，于是 agent 的 Emit 也阻塞，agent 自然就慢下来
// （pi 要专门等 waitForRawStdoutBackpressure，Go 的阻塞写天然就是这样）。
type writer struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *writer) write(v any) {
	line, err := serializeJSONLine(v)
	if err != nil {
		// 序列化失败说明代码有 bug；写一个能看出问题的事件，比让整个进程崩溃好。
		line, _ = serializeJSONLine(map[string]string{"type": "marshal_error", "error": err.Error()})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.w.Write(line) // 客户端关了 stdout 时写会失败；那时也没有人可以告诉了，读 stdin 很快会遇到 EOF
}

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

func success(id, command string, data any) Response {
	return Response{ID: id, Type: "response", Command: command, Success: true, Data: data}
}

func fail(id, command string, err error) Response {
	return Response{ID: id, Type: "response", Command: command, Success: false, Error: err.Error()}
}

func errNoSupport(command string) error {
	return fmt.Errorf("this session does not support %s", command)
}

// userMessage 组成用户消息：文字在前，图片在后（只有图片时不放空的文字块），和 server 的 userMessage 相同。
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

// textOf 拼起内容块里的文字。
func textOf(content []ai.Content) string {
	var b strings.Builder
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilModels(s []ModelInfo) []ModelInfo {
	if s == nil {
		return []ModelInfo{}
	}
	return s
}
func (m *mode) deleteSession(ctx context.Context, id, t, sessionID string) Response {
	if sessionID == "" {
		return fail(id, t, errors.New("sessionId is required"))
	}
	if m.host == nil {
		return fail(id, t, errNoHost)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var replacement protocol.Runner
	if stats, ok := m.runner.(protocol.StatsReporter); ok && stats.SessionStats().SessionID == sessionID {
		if m.running {
			return fail(id, t, errRunning)
		}
		var err error
		replacement, err = m.host.NewSession()
		if err != nil {
			return fail(id, t, err)
		}
	}
	if err := m.host.DeleteSession(ctx, sessionID); err != nil {
		return fail(id, t, err)
	}
	if replacement != nil {
		m.setRunnerLocked(replacement)
		m.emit(m.loadedEvent(replacement))
	}
	return success(id, t, nil)
}
