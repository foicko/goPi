package server

// 会话运行时：一个会话 = 一个 protocol.Runner + 一份事件日志 + 若干订阅者。
//
// 对应 pi 的哪些部分：
//   - Agent 类（agent.ts）里"运行生命周期"的那一半：一次只跑一次（running）、中断（取消 ctx）、
//     运行结束后发 agent_settled；
//   - rpc-mode.ts 的命令分派：prompt 不等运行结束就返回（这里是 202），运行中再 prompt 报错（409）；
//   - permission-gate 扩展的审批：发出请求事件，挂起，等同一个 id 的回复（这里是 POST /approve）。
// 下面这些 pi 没有（pi 一个进程只服务一个 stdio 客户端），是 goPi 为 Web 加的：
//   - 事件日志：每个事件编号（Envelope.ID 从 1 开始），断线重连时按 Last-Event-ID 补发；
//   - 扇出：一个会话可以有多个订阅者（多个浏览器标签页），每个订阅者一个带缓冲的 channel；
//     订阅者读得太慢、缓冲满了，就断开它（它会带着 Last-Event-ID 重连，从日志里补齐）。
//     这样一个卡住的浏览器标签页永远拖不慢 agent。
//   - 从磁盘打开的会话，事件日志的第一个事件是 session_loaded（带着恢复出来的消息）。
//     事件日志本身不存盘：消息（会话文件）才是持久的，事件只是"消息是怎么一点点生成的"过程，
//     重启之后不需要重放这个过程，前端从 session_loaded 的消息直接画出结果。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

// subscriberBuffer 是每个订阅者的缓冲事件数。流式输出时每秒可能有几百个 message_update。
const subscriberBuffer = 1024

// 事件日志的内存上限（goPi 扩展，pi 没有事件日志）：
//   - request_sent / response_raw 只留最近 diagnosticCount 个、合计不超过 diagnosticBudget 字节，
//     更早的换成 {"omitted": true} 的占位事件（id 不变，重放时序号仍连续）；
//   - 一次操作结束后，日志超过 replayEventLimit 个事件或比上次快照多出 replayBudget 字节，
//     就整个换成一个 session_loaded 快照（TranscriptReader），重连的浏览器从快照重建。
const (
	diagnosticBudget = 8 << 20
	diagnosticCount  = 32
	replayBudget     = 16 << 20
	replayEventLimit = 8192
)

var (
	errRunning      = errors.New("session is already running; wait for it to finish or abort it")
	errNoPending    = errors.New("no pending approval with this toolCallId")
	errNotSupported = errors.New("this session does not support the operation")
)

// Session 是一个会话。所有方法都可以在多个 goroutine 里调用。
type Session struct {
	ID        string
	CreatedAt time.Time

	runner protocol.Runner
	gate   *protocol.ApprovalGate

	mu              sync.Mutex
	loaded          bool
	title           string
	archived        bool
	updatedAt       time.Time // 最后一次发消息的时间，列表按它排序
	log             []sessionEnvelope
	diagnostics     []int
	diagnosticBytes int
	logBytes        int
	snapshotBytes   int
	lastEventID     int64
	subs            map[chan sessionEnvelope]struct{}
	runCheckpoint   sessionEnvelope
	running         bool
	cancel          context.CancelFunc
	// done 在当前操作结束（running 变回 false、agent_settled 发出）时关闭。Queue 用它等"刚好在结束"的那次运行。
	done chan struct{}
	// pending 是正在等用户决定的审批：toolCallId → 接收决定的 channel。
	pending map[string]chan protocol.Decision
	lastAt  int64
}

type sessionEnvelope struct {
	protocol.Envelope
	isSnapshot     bool
	legacySnapshot *protocol.SessionLoadedEvent
}

// newSession 创建会话运行时。loaded 为 true 表示这是从磁盘打开的会话：先发一个 session_loaded，
// 带着恢复出来的消息，让前端（包括之后重连的）能从第 1 个事件开始还原界面。
func newSession(st StoredSession, needs func(string) bool, loaded bool) *Session {
	s := &Session{
		ID:        st.ID,
		CreatedAt: st.CreatedAt,
		runner:    st.Runner,
		loaded:    loaded,
		title:     st.Title,
		archived:  st.Archived,
		updatedAt: st.UpdatedAt,
		subs:      map[chan sessionEnvelope]struct{}{},
		pending:   map[string]chan protocol.Decision{},
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}
	if s.updatedAt.IsZero() {
		s.updatedAt = s.CreatedAt
	}
	s.gate = &protocol.ApprovalGate{Needs: needs, Ask: s.ask}
	if loaded {
		s.emit(s.loadedEvent(st.History))
		s.snapshotBytes = s.logBytes
	}
	return s
}

// SessionInfo 是会话列表和 GET /api/sessions/{id} 返回的摘要。
type SessionInfo struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Archived    bool   `json:"archived,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	Running     bool   `json:"running"`
	LastEventID int64  `json:"lastEventId"`
	// Model 是这个会话下一次运行会用的模型（runner 实现 protocol.ModelSelector 时才有）。
	Model *protocol.ModelChoice `json:"model,omitempty"`
}

// evictable 报告这个会话现在能不能从内存缓存里卸载：不在运行、没有活跃 SSE 订阅者，
// 并且已经落盘（从磁盘打开的，或者至少产生过事件）。新建后还没发过消息的空会话不卸载，免得再访问时 404。
func (s *Session) evictable() bool {
	if !s.mu.TryLock() {
		return false
	}
	defer s.mu.Unlock()
	return !s.running && len(s.subs) == 0 && (s.loaded || s.lastEventID > 0)
}

// Info 返回会话的摘要。
func (s *Session) Info() SessionInfo {
	var model *protocol.ModelChoice
	if sel, ok := s.runner.(protocol.ModelSelector); ok { // runner 有自己的锁，不在 s.mu 里调用
		if c := sel.CurrentModel(); c.Model != "" {
			model = &c
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionInfo{ID: s.ID, Title: s.title, Archived: s.archived, CreatedAt: s.CreatedAt.UnixMilli(), UpdatedAt: s.updatedAt.UnixMilli(), Running: s.running, LastEventID: s.lastEventID, Model: model}
}

// SetArchived 更新会话的归档状态；如果 runner 支持 protocol.SessionArchiver，同步写入会话文件。
func (s *Session) SetArchived(archived bool) error {
	if a, ok := s.runner.(protocol.SessionArchiver); ok {
		if err := a.SetArchived(archived); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.archived = archived
	s.mu.Unlock()
	return nil
}

// Running 报告会话当前是否在运行。
func (s *Session) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// CloseSubscribers 断开这个会话的所有 SSE 订阅者（删除会话前调用）。
func (s *Session) CloseSubscribers() {
	s.mu.Lock()
	for ch := range s.subs {
		delete(s.subs, ch)
		close(ch)
	}
	s.mu.Unlock()
}

// SelectModel 让这个会话改用别的模型或思考强度（见 protocol.ModelSelector），运行中也可以改，下一次运行生效。
func (s *Session) SelectModel(c protocol.ModelChoice, persist bool) error {
	sel, ok := s.runner.(protocol.ModelSelector)
	if !ok {
		return errNotSupported
	}
	return sel.SelectModel(c, persist)
}

// Prompt 开始一次运行并立即返回；运行在自己的 goroutine 里进行，和发起请求的 HTTP 连接无关。
// 已经在运行时返回 errRunning（pi 的 RPC 模式在这种情况下也报错，要求明确说是插话还是追加）。
// images 是一起发的图片（可以为 nil），runner 负责缩放。
func (s *Session) Prompt(text string, images []ai.ImageContent) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errRunning
	}
	s.running = true
	s.updatedAt = time.Now()
	if s.title == "" {
		s.title = clipTitle(text)
	}
	ctx, cancel := s.startLocked()
	s.mu.Unlock()

	prompt := userMessage(text, images)
	go s.operate(ctx, cancel, func(ctx context.Context, io protocol.RunIO) error {
		return s.runner.Run(ctx, protocol.RunRequest{Prompt: prompt}, io)
	})
	return nil
}

// Compact 手动压缩上下文（pi 的 /compact），和 Prompt 一样在自己的 goroutine 里进行、可以被 Abort 中断，
// 结束后发 agent_settled。Runner 不支持压缩时返回 errNotSupported。
func (s *Session) Compact(instructions string) error {
	c, ok := s.runner.(protocol.Compactor)
	if !ok {
		return errNotSupported
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errRunning
	}
	ctx, cancel := s.startLocked()
	s.mu.Unlock()
	go s.operate(ctx, cancel, func(ctx context.Context, io protocol.RunIO) error {
		return c.Compact(ctx, instructions, io)
	})
	return nil
}

// startLocked 标记一次操作开始，返回它的 ctx。调用时持有 s.mu，并且 running 为 false。
// ctx 不从 HTTP 请求派生：请求很快就返回了，运行还要继续。只有 Abort 能取消它。
func (s *Session) startLocked() (context.Context, context.CancelFunc) {
	s.runCheckpoint = s.windowCheckpoint()
	s.running = true
	s.done = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	return ctx, cancel
}

// Queue 在运行中插话（followUp 为 false）或追加（为 true）一条消息（pi 的 RPC 命令 steer / follow_up）。
// 返回 queued 表示消息进了队列；没有在运行时它就是一条普通的 prompt，开始一次新的运行（queued 为 false）。
//
// 运行"刚好在结束"时（AgentSession 已经关上了队列，但 operate 还没把 running 置回 false），Runner 返回
// ErrNotRunning：等这次操作结束（done 关闭）再来一遍，那时就会走 prompt。手动压缩进行中也是这样，
// 消息等压缩结束后作为 prompt 发出。ctx 是 HTTP 请求的 ctx，客户端断开就不等了。
func (s *Session) Queue(ctx context.Context, followUp bool, text string, images []ai.ImageContent) (queued bool, err error) {
	return s.queue(followUp, text, images, func(done <-chan struct{}) error { return waitForRun(ctx, done) })
}

func (s *Session) queue(followUp bool, text string, images []ai.ImageContent, wait func(<-chan struct{}) error) (queued bool, err error) {
	q, ok := s.runner.(protocol.Queuer)
	for {
		s.mu.Lock()
		running, done := s.running, s.done
		s.mu.Unlock()
		if !running {
			err := s.Prompt(text, images)
			if errors.Is(err, errRunning) {
				continue // 另一个请求抢先开始了一次运行：这次就排进它的队列
			}
			return false, err
		}
		if !ok {
			return false, errRunning
		}
		if followUp {
			err = q.FollowUp(text, images)
		} else {
			err = q.Steer(text, images)
		}
		if !errors.Is(err, protocol.ErrNotRunning) {
			return err == nil, err
		}
		if err := wait(done); err != nil {
			return false, err
		}
	}
}

func waitForRun(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// userMessage 组成用户消息：文字在前，图片在后（只有图片时不放空的文字块）。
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

// ClearQueue 清空插话 / 追加队列，返回清掉的文字（pi 的 RPC 命令 clear_queue）。runner 不支持时 errNotSupported。
func (s *Session) ClearQueue() (steering, followUp []string, err error) {
	c, ok := s.runner.(protocol.QueueClearer)
	if !ok {
		return nil, nil, errNotSupported
	}
	steering, followUp = c.ClearQueue()
	return steering, followUp, nil
}

// AbortRetry 取消正在等待的自动重试（pi 的 abort_retry）。返回有没有正在等待的重试。
func (s *Session) AbortRetry() (bool, error) {
	a, ok := s.runner.(protocol.RetryAborter)
	if !ok {
		return false, errNotSupported
	}
	return a.AbortRetry(), nil
}

// SetName 给会话起名字（pi 的 set_session_name）。名字也成为列表里的标题；清除名字时标题回到第一条消息。
func (s *Session) SetName(name string) error {
	n, ok := s.runner.(protocol.SessionNamer)
	if !ok {
		return errNotSupported
	}
	if err := n.SetSessionName(name); err != nil {
		return err
	}
	// 先问 runner、再拿 s.mu（和 Info 一样：不在 s.mu 里调用 runner，免得两边的锁交叉）。
	title := strings.TrimSpace(n.SessionName())
	if title == "" {
		title = s.firstMessageTitle()
	}
	s.mu.Lock()
	s.title = title
	s.mu.Unlock()
	return nil
}

// firstMessageTitle 是没有名字时的标题：第一条用户消息的第一行。
func (s *Session) firstMessageTitle() string {
	if r, ok := s.runner.(protocol.TranscriptReader); ok {
		for _, m := range r.Transcript() {
			if u, ok := m.(*ai.UserMessage); ok {
				for _, c := range u.Content {
					if t, ok := c.(ai.TextContent); ok {
						return clipTitle(t.Text)
					}
				}
			}
		}
	}
	return ""
}

// Stats 返回会话统计（pi 的 get_session_stats）。
func (s *Session) Stats() (protocol.SessionStats, error) {
	r, ok := s.runner.(protocol.StatsReporter)
	if !ok {
		return protocol.SessionStats{}, errNotSupported
	}
	return r.SessionStats(), nil
}

// Commands 返回可用的斜杠命令（pi 的 get_commands）；runner 不支持时是空列表。
func (s *Session) Commands() []protocol.Command {
	if c, ok := s.runner.(protocol.CommandLister); ok {
		return c.Commands()
	}
	return []protocol.Command{}
}

// Fork 从这个会话分出一个新会话（见 protocol.Forker）。运行中不行（errRunning）。
func (s *Session) Fork(userMessageTimestamp int64, clone bool) (protocol.ForkResult, error) {
	f, ok := s.runner.(protocol.Forker)
	if !ok {
		return protocol.ForkResult{}, errNotSupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return protocol.ForkResult{}, errRunning
	}
	return f.Fork(userMessageTimestamp, clone)
}

// Branch 从某条用户消息重新开始（见 protocol.Brancher），返回那条消息的文字。
// 成功后发一个 session_loaded，带着分支之后的全部消息：前端据此重建界面（原来的那条路线不再显示）。
// 整个过程持有 s.mu：分支只是改内存里的指针，很快；这样也不会有一条 prompt 插到中间。
func (s *Session) Branch(userMessageTimestamp int64) (string, error) {
	b, ok := s.runner.(protocol.Brancher)
	if !ok {
		return "", errNotSupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return "", errRunning
	}
	res, err := b.Branch(userMessageTimestamp)
	if err != nil {
		return "", err
	}
	s.emitLocked(s.loadedEvent(res.Messages))
	return res.Text, nil
}

// loadedEvent 生成 session_loaded，runner 能报告用量时一起带上（Inspector 的用量面板从它起算），
// 能报告任务用时时也带上（对话里每个任务后面的"用时"）。
func (s *Session) loadedEvent(messages []ai.Message) protocol.SessionLoadedEvent {
	ev := protocol.SessionLoadedEvent{SessionID: s.ID, Messages: messages}
	if reporter, ok := s.runner.(protocol.UsageReporter); ok {
		usage, compactions := reporter.SessionUsage()
		ev.Usage = &usage
		ev.CompactionUsage = compactions
	}
	if timer, ok := s.runner.(protocol.TaskTimer); ok {
		ev.TaskDurations = timer.TaskDurations()
	}
	return ev
}

// ReloadContextFiles 在空闲时让 runner 重新读取项目说明文件，返回读到的文件路径（见 protocol.ContextReloader）。
func (s *Session) ReloadContextFiles() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil, errRunning
	}
	r, ok := s.runner.(protocol.ContextReloader)
	if !ok {
		return nil, errNotSupported
	}
	return r.ReloadContextFiles()
}

// operate 跑一次操作（Run 或 Compact），结束后发 agent_settled。
func (s *Session) operate(ctx context.Context, cancel context.CancelFunc, op func(context.Context, protocol.RunIO) error) {
	defer cancel()
	err := op(ctx, protocol.RunIO{Emit: s.emit, Approve: s.gate.Approve(s.emit)})
	settled := protocol.AgentSettledEvent{Aborted: ctx.Err() != nil}
	if err != nil {
		settled.ErrorMessage = err.Error()
	}
	// 在同一把锁里把 running 置回 false 并发出 agent_settled：
	//   - 前端收到 settled 立刻发下一条 prompt，不会被 409 拒绝；
	//   - 新一次运行的 agent_start 也不可能插到这个 settled 前面（契约规则 23）。
	s.mu.Lock()
	s.running = false
	s.runCheckpoint = sessionEnvelope{}
	s.cancel = nil
	s.emitLocked(settled)
	if err == nil && (len(s.log) > replayEventLimit || s.logBytes-s.snapshotBytes > replayBudget) {
		if reader, ok := s.runner.(protocol.TranscriptReader); ok {
			snapshot := s.encodeEvent(s.loadedEvent(reader.Transcript()))
			snapshot.ID, snapshot.At = s.lastEventID, s.lastAt
			if snapshot.isSnapshot {
				s.log = []sessionEnvelope{snapshot}
				s.logBytes = len(snapshot.Event)
				s.snapshotBytes = len(snapshot.Event)
				s.diagnostics = nil
				s.diagnosticBytes = 0
			}
		}
	}
	close(s.done)
	s.mu.Unlock()
}

// Abort 中断当前的运行（取消它的 ctx）。没有在运行时什么都不做。
// 和 pi 的 abort 一样只是"发出信号"：agent 会把事件序列收尾，最后发 agent_settled {aborted: true}。
func (s *Session) Abort() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Resolve 把用户对某个工具调用的审批决定交给正在等待的 agent。
func (s *Session) Resolve(toolCallID string, d protocol.Decision) error {
	switch d {
	case protocol.DecisionOnce, protocol.DecisionAlways, protocol.DecisionDeny:
	default:
		return errors.New("decision must be once, always or deny")
	}
	s.mu.Lock()
	ch, ok := s.pending[toolCallID]
	if ok {
		delete(s.pending, toolCallID)
	}
	s.mu.Unlock()
	if !ok {
		return errNoPending
	}
	ch <- d // 带 1 个缓冲，不会阻塞
	return nil
}

// ask 是 ApprovalGate 的 Ask：登记一个等待中的审批，阻塞到用户 POST /approve 或运行被中断。
func (s *Session) ask(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
	ch := make(chan protocol.Decision, 1)
	s.mu.Lock()
	s.pending[req.ToolCallID] = ch
	s.mu.Unlock()
	select {
	case d := <-ch:
		return d, nil
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, req.ToolCallID)
		s.mu.Unlock()
		return "", ctx.Err()
	}
}

// emit 给事件编号、记进日志、发给每个订阅者。它是 RunIO.Emit，agent 和审批都通过它发事件。
func (s *Session) emit(ev any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked(ev)
}

// emitLocked 是 emit 的实现，调用时必须持有 s.mu。
func (s *Session) emitLocked(ev any) {
	env := s.encodeEvent(ev)
	data := env.Event
	// at 不能倒退（契约规则 22）：系统时钟被往回调时，沿用上一个时间。
	at := max(time.Now().UnixMilli(), s.lastAt)
	s.lastAt = at
	s.lastEventID++
	env.ID, env.At = s.lastEventID, at
	s.log = append(s.log, env)
	s.logBytes += len(data)
	switch protocol.TypeOf(data) {
	case protocol.RequestSent, protocol.ResponseRaw:
		s.diagnostics = append(s.diagnostics, len(s.log)-1)
		s.diagnosticBytes += len(data)
		for s.diagnosticBytes > diagnosticBudget || len(s.diagnostics) > diagnosticCount {
			index := s.diagnostics[0]
			s.diagnostics = s.diagnostics[1:]
			old := &s.log[index]
			s.diagnosticBytes -= len(old.Event)
			s.logBytes -= len(old.Event)
			if protocol.TypeOf(old.Event) == protocol.RequestSent {
				old.Event = json.RawMessage(`{"type":"request_sent","body":{"omitted":true},"omitted":true}`)
			} else {
				old.Event = json.RawMessage(`{"type":"response_raw","events":[],"omitted":true}`)
			}
			s.logBytes += len(old.Event)
			if index == len(s.log)-1 {
				env = *old
			}
		}
	}
	for ch := range s.subs {
		select {
		case ch <- env:
		default:
			// 缓冲满了：断开这个订阅者。关闭 channel 让 SSE 处理函数结束响应，浏览器会自动重连。
			delete(s.subs, ch)
			close(ch)
		}
	}
}

func (s *Session) encodeEvent(event any) sessionEnvelope {
	loaded, isSnapshot := event.(protocol.SessionLoadedEvent)
	if isSnapshot {
		if data, ok := s.historySnapshot(loaded); ok {
			return sessionEnvelope{Envelope: protocol.Envelope{Event: data}, isSnapshot: true, legacySnapshot: &loaded}
		}
	}
	data, err := json.Marshal(event)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"type": "marshal_error", "error": err.Error()})
	}
	return sessionEnvelope{Envelope: protocol.Envelope{Event: data}, isSnapshot: isSnapshot && err == nil}
}

// windowCheckpoint represents the persisted history before an operation or
// at an idle subscription, with the same sequence as the last covered event.
func (s *Session) windowCheckpoint() sessionEnvelope {
	if _, ok := s.runner.(historyReader); !ok {
		return sessionEnvelope{}
	}
	data, _ := s.historySnapshot(s.loadedEvent(nil))
	at := max(s.lastAt, s.CreatedAt.UnixMilli())
	return sessionEnvelope{Envelope: protocol.Envelope{ID: s.lastEventID, At: at, Event: data}, isSnapshot: len(data) > 0}
}

// subscribe 返回 ID 大于 after 的历史事件，以及之后新事件的 channel。
// 取历史和登记订阅在同一把锁里完成，所以既不会漏掉事件，也不会重复。
// unsubscribe 可以多次调用。
func (s *Session) subscribe(after int64, window bool) (backlog []sessionEnvelope, events <-chan sessionEnvelope, unsubscribe func()) {
	ch := make(chan sessionEnvelope, subscriberBuffer)
	s.mu.Lock()
	if after < 0 {
		after = 0
	}
	if window && (after == 0 || after > s.lastEventID) {
		checkpoint := s.runCheckpoint
		if !s.running {
			checkpoint = s.windowCheckpoint()
		}
		if len(checkpoint.Event) > 0 {
			backlog = append(backlog, checkpoint)
			after = checkpoint.ID
		}
	}
	if len(s.log) > 0 && after < s.lastEventID {
		start := max(int64(0), after-s.log[0].ID+1)
		backlog = append(backlog, s.log[start:]...)
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return backlog, ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// clipTitle 用第一条消息的第一行（最多 60 个字符）当会话标题。
func clipTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	r := []rune(line)
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return line
}
