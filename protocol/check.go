package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"gopi/ai"
)

func Check(events []json.RawMessage) error {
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

func CheckStream(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var (
		line   int
		prevID int64
		prevAt int64
		run    *checker
		ended  bool

		lastStop     ai.StopReason
		retrying     bool
		attempt      int
		waitingRetry bool
		prevOKEnd    bool

		opActive            bool
		compacting          bool
		compactReason       string
		waitingCompactRetry bool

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
		case env.ID < 1 || prevID == 0 && env.ID != 1:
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
		if typ != RequestPhase && typ != SessionRenamed && typ != PromptReturned && typ != QueueUpdate {
			prevOKEnd = false
		}

		switch typ {
		case RequestPhase:
			var ev struct{ Phase string }
			if json.Unmarshal(env.Event, &ev) != nil || (ev.Phase != "connecting" && ev.Phase != "waiting") {
				return fail(env.ID, typ, "invalid request phase")
			}
			continue
		case SessionRenamed:
			var ev struct {
				SessionID string `json:"sessionId"`
				Name      string `json:"name"`
			}
			if json.Unmarshal(env.Event, &ev) != nil || ev.SessionID == "" || strings.TrimSpace(ev.Name) == "" {
				return fail(env.ID, typ, "session_renamed needs sessionId and name")
			}
			continue
		case PromptReturned:
			var ev ReturnedPrompt
			if json.Unmarshal(env.Event, &ev) != nil || ev.Text == "" && len(ev.Images) == 0 {
				return fail(env.ID, typ, "empty returned prompt")
			}
			continue
		case SessionLoaded:
			var ev struct {
				Messages []json.RawMessage `json:"messages"`
			}
			json.Unmarshal(env.Event, &ev)
			switch {
			case env.ID != 1 && (run != nil || opActive):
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
				return fail(env.ID, typ, "success must directly follow the message_end of a successful assistant message")
			case !*ev.Success && (run == nil || !ended):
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
			run, ended, waitingRetry, waitingCompactRetry = nil, false, false, false
		}
		if typ == AgentStart {
			opActive = true
		}
		if run == nil {
			if typ != AgentStart {
				return fail(env.ID, typ, "only agent_start or agent_settled may appear between runs")
			}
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
	if run != nil || compacting || retrying || opActive {
		return fmt.Errorf("stream ends inside a run (missing agent_end or agent_settled)")
	}
	return nil
}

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
	Question              string            `json:"question"`
	Options               []QuestionOption  `json:"options"`
	Answer                string            `json:"answer"`
	Skipped               bool              `json:"skipped"`
	Aborted               bool              `json:"aborted"`
}

type checker struct {
	started, ended bool
	turn           *turnState
	open           *openMessage
	messageEnds    int
}

type turnState struct {
	assistantStarted bool
	assistant        *ai.AssistantMessage
	calls            map[string]ai.ToolCall
	tools            map[string]*toolState
	results          []string
	pendingApproval  string
	pendingQuestion  string
}

type toolState struct {
	name     string
	ended    bool
	isError  bool
	approval Decision
	result   bool
	asking   bool
}

type openMessage struct {
	role       string
	toolCallID string
	blocks     []string
	closed     []bool
}

func newChecker() *checker { return &checker{} }

func isTerminalStop(r ai.StopReason) bool {
	return r == ai.StopReasonError || r == ai.StopReasonAborted
}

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
		if ts.asking {
			return fmt.Errorf("tool_execution_update while waiting for an answer")
		}

	case ToolExecutionEnd:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if ts.approval == "pending" {
			return fmt.Errorf("tool_execution_end while waiting for approval")
		}
		if ts.asking {
			return fmt.Errorf("tool_execution_end while waiting for an answer")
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

	case UserQuestion:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		switch {
		case c.turn.pendingQuestion != "" || c.turn.pendingApproval != "":
			return fmt.Errorf("user_question while another request is pending")
		case strings.TrimSpace(ev.Question) == "":
			return fmt.Errorf("user_question needs a question")
		case ev.Options == nil:
			return fmt.Errorf("user_question needs options")
		}
		ts.asking, c.turn.pendingQuestion = true, ev.ToolCallID

	case UserQuestionResolved:
		ts, err := c.runningTool(ev)
		if err != nil {
			return err
		}
		if !ts.asking {
			return fmt.Errorf("user_question_resolved without a pending question")
		}
		if !ev.Aborted && !ev.Skipped && strings.TrimSpace(ev.Answer) == "" {
			return fmt.Errorf("user_question_resolved needs an answer, skipped or aborted")
		}
		ts.asking, c.turn.pendingQuestion = false, ""

	default:
		return fmt.Errorf("unknown event type (add it to docs/event-contract.md and protocol first)")
	}
	return nil
}

func (c *checker) inTurn() (*turnState, error) {
	if c.turn == nil {
		return nil, fmt.Errorf("must be inside a turn (after turn_start)")
	}
	if c.open != nil {
		return nil, fmt.Errorf("a %s message is still open (missing message_end)", c.open.role)
	}
	return c.turn, nil
}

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

func (c *checker) turnEnd(ev wireEvent) error {
	t, err := c.inTurn()
	if err != nil {
		return err
	}
	if t.assistant == nil {
		return fmt.Errorf("turn_end without an assistant message")
	}
	if t.pendingQuestion != "" {
		return fmt.Errorf("turn_end while question %q is pending", t.pendingQuestion)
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

func asToolCall(c ai.Content) (ai.ToolCall, bool) {
	switch v := c.(type) {
	case ai.ToolCall:
		return v, true
	case *ai.ToolCall:
		return *v, true
	}
	return ai.ToolCall{}, false
}
