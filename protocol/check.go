package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"gopi/ai"
)

// Check 检查一次 Run 发出的事件序列（从 agent_start 到 agent_end）是否满足契约。
// 运行时插入的审批事件也可以混在里面一起检查。返回的错误指出第几个事件（从 0 起）违反了哪条规则。
//
// 规则和 docs/event-contract.md 的"顺序规则"一节一一对应。
func Check(events []json.RawMessage) error {
	// checker 是一个状态机：每喂一个事件，先检查"在当前状态下这个事件合不合法"，再更新状态。
	// 状态分三层，和事件的嵌套结构一致：运行（started/ended）→ 回合（turn）→ 消息（open）。
	c := newChecker()
	for i, raw := range events {
		if err := c.step(raw); err != nil {
			return fmt.Errorf("event #%d (%s): %w", i, TypeOf(raw), err)
		}
	}
	if !c.ended {
		return fmt.Errorf("after %d events: missing agent_end", len(events))
	}
	return nil
}

// CheckStream 检查运行时写到 SSE 的完整事件流：一行一个 Envelope（JSONL）。
// 除了每次运行内部的规则，还检查 id 连续、时间戳不倒退、每次运行后紧跟一个 agent_settled（规则 22–23），
// session_loaded 的位置（规则 24）、自动重试事件的位置（规则 25–27）、压缩事件的位置（规则 28–29）和队列（规则 30）。
func CheckStream(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var (
		line   int
		prevID int64
		prevAt int64
		run    *checker // 当前运行；nil 表示两次运行之间
		ended  bool     // 当前运行已发出 agent_end，等待 agent_settled（或者重试）

		// 自动重试的状态。一轮重试从第一个 auto_retry_start 开始，到 auto_retry_end 结束；
		// 中间可能有好几次运行（每次重试一次）。
		lastStop     ai.StopReason // 当前运行最后一个 turn_end 的 stopReason
		retrying     bool          // 一轮重试正在进行
		attempt      int           // 最近一次 auto_retry_start 的 attempt
		waitingRetry bool          // 发了 auto_retry_start，还没开始重试的那次运行
		prevOKEnd    bool          // 上一个事件是一条正常结束的 assistant 消息的 message_end

		// 一次"操作"是运行时的一次 Run 或 Compact：从第一个事件到 agent_settled。
		opActive bool
		// 压缩的状态：compacting 表示发了 compaction_start、还没 end；waitingCompactRetry 表示
		// compaction_end 说了 willRetry，下一个事件必须是重跑那一回合的 agent_start。
		compacting          bool
		compactReason       string
		waitingCompactRetry bool

		// queued：最近一个 queue_update 里还有排队的消息。这时一次运行结束后可以直接开始下一次运行
		// （插话 / 追加在上一次运行快结束时才到，AgentSession 用 Continue 把它们送进去）。
		queued bool
	)
	fail := func(id int64, typ, format string, args ...any) error {
		return fmt.Errorf("line %d (id %d, %s): %s", line, id, typ, fmt.Sprintf(format, args...))
	}
	for sc.Scan() {
		line++
		if len(sc.Bytes()) == 0 {
			continue
		}
		var env Envelope
		if err := json.Unmarshal(sc.Bytes(), &env); err != nil {
			return fmt.Errorf("line %d: invalid envelope: %w", line, err)
		}
		typ := TypeOf(env.Event)
		switch {
		case env.ID < 1:
			return fail(env.ID, typ, "id must start at 1")
		case prevID != 0 && env.ID != prevID+1:
			return fail(env.ID, typ, "id must follow %d", prevID)
		case env.At < prevAt:
			return fail(env.ID, typ, "timestamp went backwards")
		case typ == "":
			return fail(env.ID, typ, "event has no type")
		}
		prevID, prevAt = env.ID, env.At
		wasOKEnd := prevOKEnd
		prevOKEnd = false

		// 下面几种事件不属于任何一次运行（agent 不发它们），所以在交给 checker 之前单独处理。
		switch typ {
		case SessionLoaded:
			var ev struct {
				Messages []json.RawMessage `json:"messages"`
			}
			json.Unmarshal(env.Event, &ev)
			switch {
			case env.ID != 1 && (run != nil || opActive):
				// 分支之后也会发 session_loaded，但只能在两次操作之间（没有运行、没有压缩的时候）。
				return fail(env.ID, typ, "session_loaded must be the first event or come between operations")
			case ev.Messages == nil:
				return fail(env.ID, typ, "missing messages")
			}
			continue

		case QueueUpdate:
			var ev struct {
				Steering *[]string `json:"steering"`
				FollowUp *[]string `json:"followUp"`
			}
			json.Unmarshal(env.Event, &ev)
			if ev.Steering == nil || ev.FollowUp == nil {
				return fail(env.ID, typ, "missing steering or followUp")
			}
			queued = len(*ev.Steering)+len(*ev.FollowUp) > 0
			continue

		case CompactionStart:
			var ev struct {
				Reason string `json:"reason"`
			}
			json.Unmarshal(env.Event, &ev)
			switch {
			case compacting:
				return fail(env.ID, typ, "compactions do not nest")
			case ev.Reason != CompactionManual && ev.Reason != CompactionThreshold && ev.Reason != CompactionOverflow:
				return fail(env.ID, typ, "unknown reason %q", ev.Reason)
			case waitingRetry || retrying || (run != nil && !ended && (run.turn != nil || run.messageEnds == 0 || ev.Reason != CompactionThreshold)):
				return fail(env.ID, typ, "compaction_start must come between turns (threshold only), after agent_end, or between runs")
			case waitingCompactRetry:
				return fail(env.ID, typ, "expected agent_start after compaction_end with willRetry")
			}
			compacting, compactReason, opActive = true, ev.Reason, true
			continue

		case CompactionEnd:
			var ev struct {
				Reason    string          `json:"reason"`
				Result    json.RawMessage `json:"result"`
				WillRetry bool            `json:"willRetry"`
				Aborted   *bool           `json:"aborted"`
			}
			json.Unmarshal(env.Event, &ev)
			ok := len(ev.Result) > 0 && string(ev.Result) != "null"
			switch {
			case !compacting:
				return fail(env.ID, typ, "compaction_end without compaction_start")
			case ev.Reason != compactReason:
				return fail(env.ID, typ, "reason %q, want %q", ev.Reason, compactReason)
			case ev.Aborted == nil:
				return fail(env.ID, typ, "missing aborted")
			case ev.WillRetry && (!ok || run == nil || !ended):
				// 只有"运行结束后、因为超长而压缩成功"才会重跑。
				return fail(env.ID, typ, "willRetry needs a successful compaction after agent_end")
			}
			compacting, waitingCompactRetry = false, ev.WillRetry
			continue

		case AgentSettled:
			var ev struct {
				Aborted      *bool  `json:"aborted"`
				ErrorMessage string `json:"errorMessage"`
			}
			json.Unmarshal(env.Event, &ev)
			if ev.Aborted == nil {
				return fail(env.ID, typ, "missing aborted")
			}
			switch {
			case run != nil && !ended:
				return fail(env.ID, typ, "run settled before agent_end")
			case run == nil && !opActive && ev.ErrorMessage == "":
				// 既没有运行也没有压缩的 agent_settled 只表示 Run 一开始就失败了。
				return fail(env.ID, typ, "agent_settled without a run needs errorMessage")
			case retrying:
				return fail(env.ID, typ, "auto_retry_end missing before agent_settled")
			case compacting:
				return fail(env.ID, typ, "compaction_end missing before agent_settled")
			case waitingCompactRetry:
				return fail(env.ID, typ, "expected agent_start after compaction_end with willRetry")
			}
			run, ended, opActive = nil, false, false
			continue

		case AutoRetryStart:
			var ev struct {
				Attempt     int    `json:"attempt"`
				MaxAttempts int    `json:"maxAttempts"`
				DelayMs     *int64 `json:"delayMs"`
			}
			json.Unmarshal(env.Event, &ev)
			want := 1
			if retrying {
				want = attempt + 1
			}
			switch {
			case run == nil || !ended || waitingRetry:
				return fail(env.ID, typ, "auto_retry_start must directly follow an agent_end")
			case lastStop != ai.StopReasonError:
				return fail(env.ID, typ, "only a run that ended with stopReason error can be retried, got %q", lastStop)
			case ev.Attempt != want:
				return fail(env.ID, typ, "attempt %d, want %d", ev.Attempt, want)
			case ev.MaxAttempts < ev.Attempt:
				return fail(env.ID, typ, "attempt %d exceeds maxAttempts %d", ev.Attempt, ev.MaxAttempts)
			case ev.DelayMs == nil || *ev.DelayMs < 0:
				return fail(env.ID, typ, "missing or negative delayMs")
			}
			retrying, attempt, waitingRetry = true, ev.Attempt, true
			continue

		case AutoRetryEnd:
			var ev struct {
				Success *bool `json:"success"`
				Attempt int   `json:"attempt"`
			}
			json.Unmarshal(env.Event, &ev)
			switch {
			case !retrying:
				return fail(env.ID, typ, "auto_retry_end without auto_retry_start")
			case ev.Success == nil:
				return fail(env.ID, typ, "missing success")
			case ev.Attempt != attempt:
				return fail(env.ID, typ, "attempt %d, want %d", ev.Attempt, attempt)
			case *ev.Success && !wasOKEnd:
				// 成功：在重试拿到的第一条正常回复的 message_end 之后马上发（pi 也是这样），界面能尽早撤掉"正在重试"。
				return fail(env.ID, typ, "success must directly follow the message_end of a successful assistant message")
			case !*ev.Success && (run == nil || !ended):
				// 失败（次数用完、被中断）：在运行结束之后、agent_settled 之前。
				return fail(env.ID, typ, "a failed retry ends after agent_end")
			}
			retrying, attempt, waitingRetry = false, 0, false
			continue
		}

		if compacting {
			return fail(env.ID, typ, "only compaction_end may follow compaction_start")
		}
		if waitingCompactRetry && typ != AgentStart {
			return fail(env.ID, typ, "expected agent_start after compaction_end with willRetry")
		}
		if ended {
			if typ != AgentStart || !(waitingRetry || waitingCompactRetry || queued) {
				return fail(env.ID, typ, "expected agent_settled after agent_end")
			}
			run, ended, waitingRetry, waitingCompactRetry = nil, false, false, false // 重试的那次运行开始了
		}
		if typ == AgentStart {
			opActive = true
		}
		if run == nil {
			if typ != AgentStart {
				return fail(env.ID, typ, "only agent_start or agent_settled may appear between runs")
			}
			// 每次运行用一个新的 checker：运行之间不共享状态（回合、工具都从零开始）。
			run = newChecker()
			lastStop = ""
		}
		if err := run.step(env.Event); err != nil {
			return fail(env.ID, typ, "%v", err)
		}
		ended = run.ended
		switch typ {
		case TurnEnd, MessageEnd:
			var ev struct {
				Message struct {
					Role       string        `json:"role"`
					StopReason ai.StopReason `json:"stopReason"`
				} `json:"message"`
			}
			json.Unmarshal(env.Event, &ev)
			if typ == TurnEnd {
				lastStop = ev.Message.StopReason
			} else if ev.Message.Role == ai.RoleAssistant {
				prevOKEnd = ev.Message.StopReason != ai.StopReasonError && ev.Message.StopReason != ai.StopReasonAborted
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if run != nil {
		return fmt.Errorf("stream ends inside a run (missing agent_end or agent_settled)")
	}
	return nil
}

// wireEvent 是所有事件字段的并集；每种事件只用到其中几个。
// 指针字段（*bool）用来区分"没有这个字段"和"值是 false"：isError 缺失也是一种错误。
type wireEvent struct {
	Type                  string            `json:"type"`
	Message               json.RawMessage   `json:"message"`
	Messages              []json.RawMessage `json:"messages"`
	ToolResults           []json.RawMessage `json:"toolResults"`
	AssistantMessageEvent *ai.Event         `json:"assistantMessageEvent"`
	ToolCallID            string            `json:"toolCallId"`
	ToolName              string            `json:"toolName"`
	Args                  json.RawMessage   `json:"args"`
	Result                json.RawMessage   `json:"result"`
	PartialResult         json.RawMessage   `json:"partialResult"`
	IsError               *bool             `json:"isError"`
	Decision              Decision          `json:"decision"`
	Body                  json.RawMessage   `json:"body"`
	Events                []json.RawMessage `json:"events"`
}

// checker 的状态。messageEnds 用来核对 agent_end.messages 的条数。
type checker struct {
	started, ended bool
	turn           *turnState // nil 表示不在回合里
	open           *openMessage
	messageEnds    int
}

// turnState 是一个回合内的状态：assistant 消息有没有开始 / 结束、它的工具调用、每个工具执行到哪一步。
type turnState struct {
	assistantStarted bool
	assistant        *ai.AssistantMessage // assistant 的 message_end 之后才有
	calls            map[string]ai.ToolCall
	tools            map[string]*toolState
	results          []string // 按顺序出现的 toolResult 消息的 toolCallId
	pendingApproval  string
	responseRaw      bool // 本回合已经发过 response_raw
}

// toolState 跟踪一个工具调用的生命周期：start → （审批）→ update… → end → toolResult 消息。
type toolState struct {
	name     string
	ended    bool
	isError  bool
	approval Decision // "" 没问过；"pending" 等待中
	result   bool
}

// openMessage 是 message_start 之后、message_end 之前的消息。
// 对 assistant 消息，blocks / closed 跟踪流式块：第 i 个块的种类，以及它是否已经 *_end。
type openMessage struct {
	role       string
	toolCallID string
	blocks     []string // 每个已开始的块的种类：text / thinking / toolcall
	closed     []bool
}

func newChecker() *checker { return &checker{} }

// isTerminalStop：error 和 aborted 的回复是"终结性"的，不能再执行工具，下一次请求前也会被丢掉。
func isTerminalStop(r ai.StopReason) bool {
	return r == ai.StopReasonError || r == ai.StopReasonAborted
}

// step 处理一个事件：先做所有事件都要满足的检查，再按 type 分派。
// 简单的事件直接在 switch 里处理，复杂的（消息、回合结束）交给单独的方法。
func (c *checker) step(raw json.RawMessage) error {
	var ev wireEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return fmt.Errorf("not a JSON object: %w", err)
	}
	if ev.Type == "" {
		return fmt.Errorf("missing type")
	}
	if c.ended {
		return fmt.Errorf("no events allowed after agent_end")
	}
	if !c.started && ev.Type != AgentStart {
		return fmt.Errorf("first event must be agent_start")
	}

	switch ev.Type {
	case AgentStart:
		if c.started {
			return fmt.Errorf("agent_start emitted twice")
		}
		c.started = true

	case AgentEnd:
		if c.turn != nil {
			return fmt.Errorf("agent_end inside a turn (missing turn_end)")
		}
		if ev.Messages == nil {
			return fmt.Errorf("agent_end needs messages")
		}
		if len(ev.Messages) != c.messageEnds {
			return fmt.Errorf("agent_end has %d messages, but %d message_end events were emitted in this run", len(ev.Messages), c.messageEnds)
		}
		for _, m := range ev.Messages {
			if _, err := ai.DecodeMessage(m); err != nil {
				return err
			}
		}
		c.ended = true

	case TurnStart:
		if c.turn != nil {
			return fmt.Errorf("turn_start inside a turn")
		}
		c.turn = &turnState{tools: map[string]*toolState{}}

	case TurnEnd:
		return c.turnEnd(ev)

	case ResponseRaw:
		t, err := c.inTurn()
		if err != nil {
			return err
		}
		switch {
		case t.assistant == nil:
			return fmt.Errorf("response_raw before the assistant message_end")
		case t.responseRaw:
			return fmt.Errorf("response_raw twice in one turn")
		case ev.Events == nil:
			return fmt.Errorf("response_raw needs events")
		}
		t.responseRaw = true

	case RequestSent:
		t, err := c.inTurn()
		if err != nil {
			return err
		}
		if t.assistantStarted {
			return fmt.Errorf("request_sent after the assistant message started")
		}
		if len(ev.Body) == 0 {
			return fmt.Errorf("request_sent needs body")
		}

	case MessageStart:
		return c.messageStart(ev)
	case MessageUpdate:
		return c.messageUpdate(ev)
	case MessageEnd:
		return c.messageEnd(ev)

	case ToolExecutionStart:
		t, err := c.inTurn()
		if err != nil {
			return err
		}
		if t.assistant == nil {
			return fmt.Errorf("tool_execution_start before the assistant message ended")
		}
		if isTerminalStop(t.assistant.StopReason) {
			return fmt.Errorf("no tools may run after an assistant message with stopReason %q", t.assistant.StopReason)
		}
		call, ok := t.calls[ev.ToolCallID]
		if !ok {
			return fmt.Errorf("toolCallId %q is not a tool call of this turn's assistant message", ev.ToolCallID)
		}
		if call.Name != ev.ToolName {
			return fmt.Errorf("toolName %q, but the tool call is %q", ev.ToolName, call.Name)
		}
		if _, dup := t.tools[ev.ToolCallID]; dup {
			return fmt.Errorf("tool %q started twice", ev.ToolCallID)
		}
		if ev.Args == nil {
			return fmt.Errorf("tool_execution_start needs args")
		}
		t.tools[ev.ToolCallID] = &toolState{name: ev.ToolName}

	case ToolExecutionUpdate:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if ts.approval == "pending" {
			return fmt.Errorf("tool_execution_update while waiting for approval")
		}

	case ToolExecutionEnd:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if ts.approval == "pending" {
			return fmt.Errorf("tool_execution_end while waiting for approval")
		}
		if ev.IsError == nil {
			return fmt.Errorf("tool_execution_end needs isError")
		}
		if ev.Result == nil {
			return fmt.Errorf("tool_execution_end needs result")
		}
		if (ts.approval == DecisionDeny || ts.approval == DecisionAborted) && !*ev.IsError {
			return fmt.Errorf("tool was %s but tool_execution_end has isError false", ts.approval)
		}
		ts.ended, ts.isError = true, *ev.IsError

	case ToolApprovalRequest:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if c.turn.pendingApproval != "" {
			return fmt.Errorf("approval for %q is still pending", c.turn.pendingApproval)
		}
		if ts.approval != "" {
			return fmt.Errorf("approval requested twice for %q", ev.ToolCallID)
		}
		ts.approval = "pending"
		c.turn.pendingApproval = ev.ToolCallID

	case ToolApprovalResolved:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if ts.approval != "pending" {
			return fmt.Errorf("tool_approval_resolved without a pending request")
		}
		if !slices.Contains([]Decision{DecisionOnce, DecisionAlways, DecisionDeny, DecisionAborted}, ev.Decision) {
			return fmt.Errorf("unknown decision %q", ev.Decision)
		}
		ts.approval = ev.Decision
		c.turn.pendingApproval = ""

	default:
		return fmt.Errorf("unknown event type (add it to docs/event-contract.md and protocol first)")
	}
	return nil
}

// inTurn 是很多事件共同的前提：必须在回合里，而且没有正在发送中的消息（消息之间不能插入别的事件）。
func (c *checker) inTurn() (*turnState, error) {
	if c.turn == nil {
		return nil, fmt.Errorf("must be inside a turn (after turn_start)")
	}
	if c.open != nil {
		return nil, fmt.Errorf("a %s message is still open (missing message_end)", c.open.role)
	}
	return c.turn, nil
}

// runningTool 是 update / end / 审批事件的共同前提：这个工具已经开始、还没结束，名字也对得上。
func (c *checker) runningTool(ev wireEvent) (*toolState, error) {
	t, err := c.inTurn()
	if err != nil {
		return nil, err
	}
	ts, ok := t.tools[ev.ToolCallID]
	if !ok {
		return nil, fmt.Errorf("tool %q has not started", ev.ToolCallID)
	}
	if ts.ended {
		return nil, fmt.Errorf("tool %q already ended", ev.ToolCallID)
	}
	if ev.ToolName != ts.name {
		return nil, fmt.Errorf("toolName %q, but tool %q is %q", ev.ToolName, ev.ToolCallID, ts.name)
	}
	return ts, nil
}

// messageStart 按角色检查消息出现的位置：user 在 assistant 之前；assistant 每回合一条；
// toolResult 必须在它的工具执行结束之后，并且和执行结果一致。
func (c *checker) messageStart(ev wireEvent) error {
	t, err := c.inTurn()
	if err != nil {
		return err
	}
	msg, err := ai.DecodeMessage(ev.Message)
	if err != nil {
		return err
	}
	open := &openMessage{role: msg.Role()}
	switch m := msg.(type) {
	case *ai.UserMessage:
		if t.assistantStarted {
			return fmt.Errorf("user messages must come before the assistant message of the turn")
		}
	case *ai.AssistantMessage:
		if t.assistantStarted {
			return fmt.Errorf("only one assistant message per turn")
		}
		t.assistantStarted = true
	case *ai.ToolResultMessage:
		if t.assistant == nil {
			return fmt.Errorf("toolResult message before the assistant message ended")
		}
		ts, ok := t.tools[m.ToolCallID]
		switch {
		case !ok:
			return fmt.Errorf("toolResult for %q, which never had tool_execution_start", m.ToolCallID)
		case !ts.ended:
			return fmt.Errorf("toolResult for %q before its tool_execution_end", m.ToolCallID)
		case ts.result:
			return fmt.Errorf("second toolResult for %q", m.ToolCallID)
		case m.ToolName != ts.name:
			return fmt.Errorf("toolResult toolName %q, but tool %q is %q", m.ToolName, m.ToolCallID, ts.name)
		case m.IsError != ts.isError:
			return fmt.Errorf("toolResult isError %v differs from tool_execution_end", m.IsError)
		}
		ts.result = true
		t.results = append(t.results, m.ToolCallID)
		open.toolCallID = m.ToolCallID
	}
	c.open = open
	return nil
}

// blockKinds 把 9 种块事件拆成"种类 + 阶段"，messageUpdate 就能用同一套逻辑处理三种块。
var blockKinds = map[ai.EventType]struct{ kind, phase string }{
	ai.EventTextStart:     {"text", "start"},
	ai.EventTextDelta:     {"text", "delta"},
	ai.EventTextEnd:       {"text", "end"},
	ai.EventThinkingStart: {"thinking", "start"},
	ai.EventThinkingDelta: {"thinking", "delta"},
	ai.EventThinkingEnd:   {"thinking", "end"},
	ai.EventToolCallStart: {"toolcall", "start"},
	ai.EventToolCallDelta: {"toolcall", "delta"},
	ai.EventToolCallEnd:   {"toolcall", "end"},
}

// messageUpdate 检查流式块的编号和开闭顺序（规则 8–10）。前端按 contentIndex 拼内容，编号错了界面就会错位。
func (c *checker) messageUpdate(ev wireEvent) error {
	if c.open == nil || c.open.role != ai.RoleAssistant {
		return fmt.Errorf("message_update must be inside an assistant message")
	}
	ae := ev.AssistantMessageEvent
	if ae == nil {
		return fmt.Errorf("message_update needs assistantMessageEvent")
	}
	bk, ok := blockKinds[ae.Type]
	if !ok {
		return fmt.Errorf("assistantMessageEvent type %q is not a block event (start/done/error map to message_start/message_end)", ae.Type)
	}
	o := c.open
	i := ae.ContentIndex
	if bk.phase == "start" {
		if i != len(o.blocks) {
			return fmt.Errorf("%s has contentIndex %d, want %d (blocks are numbered in order)", ae.Type, i, len(o.blocks))
		}
		if i > 0 && !o.closed[i-1] {
			return fmt.Errorf("%s while block %d is still open", ae.Type, i-1)
		}
		if bk.kind == "toolcall" && (ae.ToolCall == nil || ae.ToolCall.ID == "" || ae.ToolCall.Name == "") {
			return fmt.Errorf("toolcall_start needs toolCall with id and name")
		}
		o.blocks = append(o.blocks, bk.kind)
		o.closed = append(o.closed, false)
		return nil
	}
	if i < 0 || i >= len(o.blocks) {
		return fmt.Errorf("%s for contentIndex %d, which has not started", ae.Type, i)
	}
	if o.blocks[i] != bk.kind {
		return fmt.Errorf("%s for contentIndex %d, which is a %s block", ae.Type, i, o.blocks[i])
	}
	if o.closed[i] {
		return fmt.Errorf("%s for contentIndex %d, which already ended", ae.Type, i)
	}
	if bk.phase == "end" {
		o.closed[i] = true
		if bk.kind == "toolcall" && ae.ToolCall == nil {
			return fmt.Errorf("toolcall_end needs the complete toolCall")
		}
	}
	return nil
}

// messageEnd 检查最终消息和流式过程是否一致，并记下 assistant 消息的工具调用，供后面的工具事件核对。
func (c *checker) messageEnd(ev wireEvent) error {
	o := c.open
	if o == nil {
		return fmt.Errorf("message_end without message_start")
	}
	msg, err := ai.DecodeMessage(ev.Message)
	if err != nil {
		return err
	}
	if msg.Role() != o.role {
		return fmt.Errorf("message_end role %q, but the open message is %q", msg.Role(), o.role)
	}
	switch m := msg.(type) {
	case *ai.AssistantMessage:
		if m.StopReason == "" {
			return fmt.Errorf("final assistant message needs stopReason")
		}
		if !isTerminalStop(m.StopReason) {
			for i, closed := range o.closed {
				if !closed {
					return fmt.Errorf("block %d never ended (only allowed when stopReason is error or aborted)", i)
				}
			}
			if len(m.Content) != len(o.blocks) {
				return fmt.Errorf("final message has %d content blocks, but %d were streamed", len(m.Content), len(o.blocks))
			}
		}
		calls := map[string]ai.ToolCall{}
		for _, b := range m.Content {
			if tc, ok := asToolCall(b); ok {
				calls[tc.ID] = tc
			}
		}
		hasCalls := len(calls) > 0
		if m.StopReason == ai.StopReasonToolUse && !hasCalls {
			return fmt.Errorf("stopReason toolUse without tool calls")
		}
		c.turn.assistant, c.turn.calls = m, calls
	case *ai.ToolResultMessage:
		if m.ToolCallID != o.toolCallID {
			return fmt.Errorf("message_end toolCallId %q, but message_start had %q", m.ToolCallID, o.toolCallID)
		}
	}
	c.open = nil
	c.messageEnds++
	return nil
}

// turnEnd 是最重要的检查点（规则 15–18）：回合结束时，每个工具调用都必须有结果，没有悬而未决的审批。
func (c *checker) turnEnd(ev wireEvent) error {
	t, err := c.inTurn()
	if err != nil {
		return err
	}
	if t.assistant == nil {
		return fmt.Errorf("turn_end without an assistant message")
	}
	if t.pendingApproval != "" {
		return fmt.Errorf("turn_end while approval for %q is pending", t.pendingApproval)
	}
	msg, err := ai.DecodeMessage(ev.Message)
	if err != nil {
		return err
	}
	am, ok := msg.(*ai.AssistantMessage)
	if !ok || am.StopReason != t.assistant.StopReason || len(am.Content) != len(t.assistant.Content) {
		return fmt.Errorf("turn_end message must be the turn's final assistant message")
	}
	if ev.ToolResults == nil {
		return fmt.Errorf("turn_end needs toolResults (use [] when there are none)")
	}
	if isTerminalStop(t.assistant.StopReason) {
		if len(ev.ToolResults) != 0 {
			return fmt.Errorf("turn_end after a %s message must have no toolResults", t.assistant.StopReason)
		}
	} else {
		for id, call := range t.calls {
			ts, ok := t.tools[id]
			if !ok || !ts.result {
				// 这是最容易破坏的不变量：每个 tool_use 都必须有 tool_result，否则下一次请求 400。
				return fmt.Errorf("tool call %q (%s) has no toolResult message", id, call.Name)
			}
		}
	}
	for id, ts := range t.tools {
		if !ts.ended {
			return fmt.Errorf("tool %q never ended", id)
		}
	}
	if len(ev.ToolResults) != len(t.results) {
		return fmt.Errorf("turn_end has %d toolResults, but %d toolResult messages were emitted", len(ev.ToolResults), len(t.results))
	}
	for i, raw := range ev.ToolResults {
		m, err := ai.DecodeMessage(raw)
		if err != nil {
			return err
		}
		tr, ok := m.(*ai.ToolResultMessage)
		if !ok || tr.ToolCallID != t.results[i] {
			return fmt.Errorf("toolResults[%d] must be the toolResult for %q", i, t.results[i])
		}
	}
	c.turn = nil
	return nil
}

// asToolCall 兼容内容块是值或指针两种情况（ai 包约定用值，但 agent 的实现可能不小心放了指针）。
func asToolCall(c ai.Content) (ai.ToolCall, bool) {
	switch v := c.(type) {
	case ai.ToolCall:
		return v, true
	case *ai.ToolCall:
		return *v, true
	}
	return ai.ToolCall{}, false
}
