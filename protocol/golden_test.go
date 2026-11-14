package protocol

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gopi/ai"
)

var update = flag.Bool("update", false, "rewrite testdata/*.jsonl")

// 这些 golden 文件是"一个正确的 agent + 运行时应该发出什么"的样例，供三方使用：
//   - 这里的测试：CheckStream 必须接受它们；
//   - 用户写 agent 时：对照着看事件顺序和字段；
//   - Web 前端（A7）：reducer 的测试直接回放这些文件。
// 改动契约时用 go test ./protocol -run Golden -update 重新生成，再人工检查 diff。

// 时间戳从一个固定值开始、按固定步长增加，而不是用 time.Now()：这样每次生成的文件都一模一样，
// golden 比较才有意义。
const baseTime = 1763000000000

// gen 是一个小小的"事件流生成器"：每个方法发出一类事件，场景函数像写剧本一样把它们串起来。
// 它不是 agent，只是手工写出"正确的 agent 应该发出什么"。
type gen struct {
	envs []Envelope
	at   int64
	ts   int64
}

func (g *gen) emit(ev map[string]any) {
	// map 序列化时键按字母排序；把 type 挪到最前面，文件读起来方便。
	typ := ev["type"].(string)
	delete(ev, "type")
	rest, err := json.Marshal(ev)
	if err != nil {
		panic(err)
	}
	data := []byte(`{"type":"` + typ + `"`)
	if len(rest) > 2 {
		data = append(append(data, ','), rest[1:]...)
	} else {
		data = append(data, '}')
	}
	g.at += 7
	g.envs = append(g.envs, Envelope{ID: int64(len(g.envs) + 1), At: baseTime + g.at, Event: data})
}

func (g *gen) now() int64 { g.ts += 1000; return baseTime + g.ts }

// userPrompt 发出用户消息的 message_start / message_end（用户消息不流式，所以没有 update）。
func (g *gen) userPrompt(text string) *ai.UserMessage {
	m := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}, Timestamp: g.now()}
	g.emit(map[string]any{"type": MessageStart, "message": m})
	g.emit(map[string]any{"type": MessageEnd, "message": m})
	return m
}

func (g *gen) requestSent(turn int) {
	g.emit(map[string]any{"type": RequestSent, "turn": turn, "provider": "anthropic", "body": map[string]any{
		"model": "deepseek-v4-flash", "max_tokens": 32000, "stream": true, "messages": "…（省略，真实事件里是完整请求体）",
	}})
}

// responseRaw 发出这次请求收到的原始 SSE（缩短过的 Anthropic 事件）。
func (g *gen) responseRaw(turn int) {
	g.emit(map[string]any{"type": ResponseRaw, "turn": turn, "provider": "anthropic", "events": []map[string]string{
		{"event": "message_start", "data": `{"type":"message_start","message":{"id":"msg_1","model":"deepseek-v4-flash","usage":{"input_tokens":1200,"output_tokens":1}}}`},
		{"event": "content_block_start", "data": `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`},
		{"event": "content_block_delta", "data": `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"用户想要一句话的介绍。"}}`},
		{"event": "content_block_stop", "data": `{"type":"content_block_stop","index":0}`},
		{"event": "message_delta", "data": `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}`},
		{"event": "message_stop", "data": `{"type":"message_stop"}`},
	}})
}

// assistant 按块流式发出 msg：message_start（只有消息头）→ 每块 start / 两个 delta / end → message_end。
// open 为 true 时最后一块不发 end（模拟中途中断）。
func (g *gen) assistant(msg *ai.AssistantMessage, open bool) {
	head := *msg
	head.Content = []ai.Content{}
	head.StopReason = ""
	head.Usage = ai.Usage{}
	g.emit(map[string]any{"type": MessageStart, "message": &head})
	update := func(ev ai.Event) { g.emit(map[string]any{"type": MessageUpdate, "assistantMessageEvent": ev}) }
	halves := func(s string) []string {
		r := []rune(s)
		return []string{string(r[:len(r)/2]), string(r[len(r)/2:])}
	}
	for i, block := range msg.Content {
		last := i == len(msg.Content)-1
		switch b := block.(type) {
		case ai.TextContent:
			update(ai.Event{Type: ai.EventTextStart, ContentIndex: i})
			for _, d := range halves(b.Text) {
				update(ai.Event{Type: ai.EventTextDelta, ContentIndex: i, Delta: d})
			}
			if !(open && last) {
				update(ai.Event{Type: ai.EventTextEnd, ContentIndex: i, Content: b.Text})
			}
		case ai.ThinkingContent:
			update(ai.Event{Type: ai.EventThinkingStart, ContentIndex: i})
			for _, d := range halves(b.Thinking) {
				update(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: i, Delta: d})
			}
			update(ai.Event{Type: ai.EventThinkingEnd, ContentIndex: i, Content: b.Thinking})
		case ai.ToolCall:
			update(ai.Event{Type: ai.EventToolCallStart, ContentIndex: i, ToolCall: &ai.ToolCall{ID: b.ID, Name: b.Name}})
			for _, d := range halves(string(b.Arguments)) {
				update(ai.Event{Type: ai.EventToolCallDelta, ContentIndex: i, Delta: d})
			}
			c := b
			update(ai.Event{Type: ai.EventToolCallEnd, ContentIndex: i, ToolCall: &c})
		}
	}
	g.emit(map[string]any{"type": MessageEnd, "message": msg})
}

func (g *gen) assistantMsg(stop ai.StopReason, blocks ...ai.Content) *ai.AssistantMessage {
	return &ai.AssistantMessage{
		Content: blocks, API: "anthropic-messages", Provider: "anthropic", Model: "deepseek-v4-flash",
		ResponseID: fmt.Sprintf("msg_%d", g.ts), StopReason: stop, Timestamp: g.now(),
		Usage: ai.Usage{Input: 1200, Output: 80, CacheRead: 256, TotalTokens: 1536},
	}
}

type toolRun struct {
	call     ai.ToolCall
	updates  []string
	approval Decision // "" 不需要审批
	output   string
	isError  bool
	details  any
}

// tool 发出一次工具执行和它的 toolResult 消息，返回这条消息。
func (g *gen) tool(r toolRun) *ai.ToolResultMessage {
	g.emit(map[string]any{"type": ToolExecutionStart, "toolCallId": r.call.ID, "toolName": r.call.Name, "args": r.call.Arguments})
	if r.approval != "" {
		g.emit(map[string]any{"type": ToolApprovalRequest, "toolCallId": r.call.ID, "toolName": r.call.Name, "args": r.call.Arguments})
		g.emit(map[string]any{"type": ToolApprovalResolved, "toolCallId": r.call.ID, "toolName": r.call.Name, "decision": r.approval})
	}
	partial := ""
	for _, u := range r.updates {
		partial += u
		g.emit(map[string]any{"type": ToolExecutionUpdate, "toolCallId": r.call.ID, "toolName": r.call.Name, "args": r.call.Arguments,
			"partialResult": map[string]any{"content": []ai.Content{ai.TextContent{Text: partial}}}})
	}
	content := []ai.Content{ai.TextContent{Text: r.output}}
	var details json.RawMessage
	if r.details != nil {
		details, _ = json.Marshal(r.details)
	}
	g.emit(map[string]any{"type": ToolExecutionEnd, "toolCallId": r.call.ID, "toolName": r.call.Name,
		"result": map[string]any{"content": content, "details": details}, "isError": r.isError, "durationMs": 42})
	m := &ai.ToolResultMessage{ToolCallID: r.call.ID, ToolName: r.call.Name, Content: content, Details: details, IsError: r.isError, Timestamp: g.now()}
	g.emit(map[string]any{"type": MessageStart, "message": m})
	g.emit(map[string]any{"type": MessageEnd, "message": m})
	return m
}

func (g *gen) turnEnd(msg *ai.AssistantMessage, results ...*ai.ToolResultMessage) {
	if results == nil {
		results = []*ai.ToolResultMessage{}
	}
	g.emit(map[string]any{"type": TurnEnd, "message": msg, "toolResults": results})
}

func (g *gen) agentEnd(msgs ...ai.Message) {
	g.emit(map[string]any{"type": AgentEnd, "messages": msgs})
}

func (g *gen) settled(aborted bool, errMsg string) {
	ev := map[string]any{"type": AgentSettled, "aborted": aborted}
	if errMsg != "" {
		ev["errorMessage"] = errMsg
	}
	g.emit(ev)
}

func call(id, name, args string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
}

var scenarios = map[string]func(g *gen){
	// 最简单的一次运行：一个回合，思考 + 回答，没有工具。
	"text": func(g *gen) {
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("用一句话介绍 goPi")
		g.requestSent(1)
		a := g.assistantMsg(ai.StopReasonStop,
			ai.ThinkingContent{Thinking: "用户想要一句话的介绍。", ThinkingSignature: "sig-1"},
			ai.TextContent{Text: "goPi 是用 Go 重写的 pi 编码 agent。"})
		g.assistant(a, false)
		g.responseRaw(1)
		g.turnEnd(a)
		g.agentEnd(u, a)
		g.settled(false, "")
	},

	// 两个回合：第一回合并排调用 read 和 bash（bash 有流式输出），第二回合给出答案。
	"tools": func(g *gen) {
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("go.mod 里的模块名是什么？测试能过吗？")
		g.requestSent(1)
		read := call("toolu_01", "read", `{"path":"go.mod"}`)
		bash := call("toolu_02", "bash", `{"command":"go test ./..."}`)
		a1 := g.assistantMsg(ai.StopReasonToolUse, ai.TextContent{Text: "我先看看文件，再跑测试。"}, read, bash)
		g.assistant(a1, false)
		r1 := g.tool(toolRun{call: read, output: "module gopi\n\ngo 1.27\n"})
		r2 := g.tool(toolRun{call: bash, updates: []string{"ok  \tgopi/ai\t0.4s\n", "ok  \tgopi/tools/diff\t0.7s\n"},
			output: "ok  \tgopi/ai\t0.4s\nok  \tgopi/tools/diff\t0.7s\n", details: map[string]any{"exitCode": 0}})
		g.turnEnd(a1, r1, r2)
		g.emit(map[string]any{"type": TurnStart})
		g.requestSent(2)
		a2 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "模块名是 gopi，测试全部通过。"})
		g.assistant(a2, false)
		g.turnEnd(a2)
		g.agentEnd(u, a1, r1, r2, a2)
		g.settled(false, "")
	},

	// 审批：第一回合 bash 允许一次；第二回合 write 被拒绝（结果是 isError 的 toolResult），
	// 第三回合模型对拒绝做出回应。审批事件由运行时发出，夹在 tool_execution_start 和 end 之间。
	"approval": func(g *gen) {
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("清理构建产物，然后写一个 NOTES.md")
		bash := call("toolu_11", "bash", `{"command":"rm -rf dist"}`)
		a1 := g.assistantMsg(ai.StopReasonToolUse, bash)
		g.assistant(a1, false)
		r1 := g.tool(toolRun{call: bash, approval: DecisionOnce, output: "(no output)", details: map[string]any{"exitCode": 0}})
		g.turnEnd(a1, r1)
		g.emit(map[string]any{"type": TurnStart})
		write := call("toolu_12", "write", `{"path":"NOTES.md","content":"# Notes\n"}`)
		a2 := g.assistantMsg(ai.StopReasonToolUse, write)
		g.assistant(a2, false)
		r2 := g.tool(toolRun{call: write, approval: DecisionDeny, output: "The user denied this tool call.", isError: true})
		g.turnEnd(a2, r2)
		g.emit(map[string]any{"type": TurnStart})
		a3 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "dist 已删除。你拒绝了写 NOTES.md，所以我没有创建它。"})
		g.assistant(a3, false)
		g.turnEnd(a3)
		g.agentEnd(u, a1, r1, a2, r2, a3)
		g.settled(false, "")
	},

	// 中断的两种位置：
	//  1. 等待审批时中断：审批以 aborted 结束，工具没有执行，但仍然有 isError 的 toolResult；
	//  2. 模型输出到一半时中断：assistant 消息 stopReason 为 aborted，最后一个块没有 end，
	//     turn_end 的 toolResults 为空。
	// 两次运行都以 agent_settled {aborted: true} 结束。
	"abort": func(g *gen) {
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u1 := g.userPrompt("跑一下集成测试")
		bash := call("toolu_21", "bash", `{"command":"go test -tags integration ./..."}`)
		a1 := g.assistantMsg(ai.StopReasonToolUse, bash)
		g.assistant(a1, false)
		r1 := g.tool(toolRun{call: bash, approval: DecisionAborted, output: "Tool execution was aborted.", isError: true, details: map[string]any{"aborted": true}})
		g.turnEnd(a1, r1)
		g.agentEnd(u1, a1, r1)
		g.settled(true, "")

		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u2 := g.userPrompt("算了，解释一下 Job Object")
		a2 := g.assistantMsg(ai.StopReasonAborted, ai.TextContent{Text: "Job Object 是 Windows 上把一组进程"})
		a2.ErrorMessage = "Request was aborted"
		g.assistant(a2, true)
		g.turnEnd(a2)
		g.agentEnd(u2, a2)
		g.settled(true, "")
	},

	// 出错的三种情况：
	//  1. 输出被 max_tokens 截断（stopReason length）：工具调用的参数可能不完整，不执行，直接给错误结果，
	//     然后继续下一回合（对应 pi 的 failToolCallsFromTruncatedMessage）；
	//  2. 模型请求失败（stopReason error）：这一回合没有工具，运行结束，但 agent_settled 的 aborted 为 false；
	//  3. Run 根本没开始（例如没配置 API key）：只有一个带 errorMessage 的 agent_settled。
	"errors": func(g *gen) {
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("写一个很长的文件")
		w := call("toolu_31", "write", `{}`)
		w.ArgumentsError = "invalid JSON in tool arguments: unexpected end of JSON input; raw: {\"path\":\"big.txt\",\"content\":\"aaaa"
		a1 := g.assistantMsg(ai.StopReasonLength, w)
		g.assistant(a1, false)
		r1 := g.tool(toolRun{call: w, isError: true, output: `Tool call "write" was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the tool call with complete arguments.`})
		g.turnEnd(a1, r1)
		g.emit(map[string]any{"type": TurnStart})
		a2 := g.assistantMsg(ai.StopReasonError)
		a2.ErrorMessage = "429 Too Many Requests: rate limit exceeded"
		a2.Usage = ai.Usage{}
		g.assistant(a2, false)
		g.turnEnd(a2)
		g.agentEnd(u, a1, r1, a2)
		g.settled(false, "")

		g.settled(false, "no API key configured for provider anthropic (set ANTHROPIC_API_KEY)")
	},

	// 自动重试（由 coding.AgentSession 发出，pi 的 auto_retry_*）：
	//  1. 第一次请求 529 过载 → 等 2 秒重试 → 又失败 → 等 4 秒再试 → 成功。
	//     重试的运行从现有历史继续（没有新的用户消息）；成功的那条回复一结束就发 auto_retry_end {success: true}。
	//  2. 失败后在等待重试时被中断：auto_retry_end {success: false, finalError: "Retry cancelled"}，然后 settled。
	"retry": func(g *gen) {
		overloaded := "HTTP 529 overloaded_error: Overloaded"
		failed := func() *ai.AssistantMessage {
			g.emit(map[string]any{"type": TurnStart})
			a := g.assistantMsg(ai.StopReasonError)
			a.ErrorMessage, a.Usage = overloaded, ai.Usage{}
			g.assistant(a, false)
			g.turnEnd(a)
			return a
		}
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("总结一下 README")
		a1 := g.assistantMsg(ai.StopReasonError)
		a1.ErrorMessage, a1.Usage = overloaded, ai.Usage{}
		g.assistant(a1, false)
		g.turnEnd(a1)
		g.agentEnd(u, a1)
		g.emit(map[string]any{"type": AutoRetryStart, "attempt": 1, "maxAttempts": 3, "delayMs": 2000, "errorMessage": overloaded})
		g.emit(map[string]any{"type": AgentStart})
		a2 := failed()
		g.agentEnd(a2)
		g.emit(map[string]any{"type": AutoRetryStart, "attempt": 2, "maxAttempts": 3, "delayMs": 4000, "errorMessage": overloaded})
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		a3 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "README 介绍了 goPi：用 Go 重写的 pi 编码 agent。"})
		g.assistant(a3, false)
		g.emit(map[string]any{"type": AutoRetryEnd, "success": true, "attempt": 2})
		g.turnEnd(a3)
		g.agentEnd(a3)
		g.settled(false, "")

		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u2 := g.userPrompt("再试一次")
		a4 := g.assistantMsg(ai.StopReasonError)
		a4.ErrorMessage, a4.Usage = overloaded, ai.Usage{}
		g.assistant(a4, false)
		g.turnEnd(a4)
		g.agentEnd(u2, a4)
		g.emit(map[string]any{"type": AutoRetryStart, "attempt": 1, "maxAttempts": 3, "delayMs": 2000, "errorMessage": overloaded})
		g.emit(map[string]any{"type": AutoRetryEnd, "success": false, "attempt": 1, "finalError": "Retry cancelled"})
		g.settled(true, "")
	},

	// 压缩（由 coding.AgentSession 发出）和分支：
	//  1. 运行结束后上下文超过阈值：compaction_start {threshold} … compaction_end，不重跑；
	//  2. 模型报上下文超长：压缩，compaction_end {willRetry: true}，紧接着重跑那一回合（没有新的用户消息）；
	//  3. 手动压缩：一次单独的操作，只有 compaction_start / compaction_end，然后 agent_settled；
	//  4. 从某条用户消息开分支：两次操作之间发 session_loaded（分支之后的全部消息），再接着对话。
	"compaction": func(g *gen) {
		result := func(tokens int) map[string]any {
			return map[string]any{"summary": "## Goal\n总结 README\n\n<read-files>\nREADME.md\n</read-files>", "firstKeptEntryId": "a1b2c3d4",
				"tokensBefore": tokens, "usage": ai.Usage{Input: 3000, Output: 200, TotalTokens: 3200}, "details": map[string]any{"readFiles": []string{"README.md"}, "modifiedFiles": []string{}}}
		}
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u1 := g.userPrompt("总结 README")
		a1 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "README 介绍了 goPi。"})
		a1.Usage = ai.Usage{Input: 190000, Output: 300, TotalTokens: 190300}
		g.assistant(a1, false)
		g.turnEnd(a1)
		g.agentEnd(u1, a1)
		g.emit(map[string]any{"type": CompactionStart, "reason": CompactionThreshold})
		g.emit(map[string]any{"type": CompactionEnd, "reason": CompactionThreshold, "result": result(190300), "aborted": false, "willRetry": false})
		g.settled(false, "")

		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u2 := g.userPrompt("把所有文件都读一遍")
		a2 := g.assistantMsg(ai.StopReasonError)
		a2.ErrorMessage, a2.Usage = "HTTP 400 invalid_request_error: prompt is too long: 213462 tokens > 200000 maximum", ai.Usage{}
		g.assistant(a2, false)
		g.turnEnd(a2)
		g.agentEnd(u2, a2)
		g.emit(map[string]any{"type": CompactionStart, "reason": CompactionOverflow})
		g.emit(map[string]any{"type": CompactionEnd, "reason": CompactionOverflow, "result": result(213462), "aborted": false, "willRetry": true})
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		a3 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "上下文压缩过了，我分批来读。"})
		g.assistant(a3, false)
		g.turnEnd(a3)
		g.agentEnd(a3)
		g.settled(false, "")

		g.emit(map[string]any{"type": CompactionStart, "reason": CompactionManual})
		g.emit(map[string]any{"type": CompactionEnd, "reason": CompactionManual, "result": nil, "aborted": false, "willRetry": false, "errorMessage": "Already compacted"})
		g.settled(false, "")

		g.emit(map[string]any{"type": SessionLoaded, "sessionId": "019a8f3c-5e2b-7c41-9d3e-2f6a1b0c4d5e", "messages": []ai.Message{u1, a1}})
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u4 := g.userPrompt("换个问法：README 里有哪些命令？")
		a4 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "go build、go test 和 go run。"})
		g.assistant(a4, false)
		g.turnEnd(a4)
		g.agentEnd(u4, a4)
		g.settled(false, "")
	},

	// 插话和追加（由 coding.AgentSession 发出 queue_update）：
	//  1. 模型回答时用户插了一句：回合结束后它作为用户消息进入下一回合，queue_update 清空；
	//     又追加了一条：agent 本来要停下时送进去，再跑一回合。都在同一次运行里；
	//  2. 插话在运行快结束时才到：agent_end 之后不发 agent_settled，直接开始下一次运行把它送进去；
	//  3. 排着队的时候被中断：没送出去的消息在 queue_update 的 discarded 里（前端放回输入框）。
	"queue": func(g *gen) {
		queue := func(steering, followUp []string, discarded ...string) {
			ev := map[string]any{"type": QueueUpdate, "steering": steering, "followUp": followUp}
			if len(discarded) > 0 {
				ev["discarded"] = discarded
			}
			g.emit(ev)
		}
		none := []string{}
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u1 := g.userPrompt("看看 agent 目录有什么")
		queue([]string{"顺便看看测试"}, none)
		a1 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "agent 目录里是循环和工具执行。"})
		g.assistant(a1, false)
		g.turnEnd(a1)
		g.emit(map[string]any{"type": TurnStart})
		s1 := g.userPrompt("顺便看看测试")
		queue(none, none)
		queue(none, []string{"最后总结一下"})
		a2 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "测试用 faux 回放每个场景。"})
		g.assistant(a2, false)
		g.turnEnd(a2)
		g.emit(map[string]any{"type": TurnStart})
		f1 := g.userPrompt("最后总结一下")
		queue(none, none)
		a3 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "总结：循环、工具、测试。"})
		g.assistant(a3, false)
		g.turnEnd(a3)
		g.agentEnd(u1, a1, s1, a2, f1, a3)
		g.settled(false, "")

		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u2 := g.userPrompt("go.mod 里是什么模块？")
		a4 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "模块名是 gopi。"})
		g.assistant(a4, false)
		g.turnEnd(a4)
		g.agentEnd(u2, a4)
		queue([]string{"还有 Go 版本"}, none)
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		s2 := g.userPrompt("还有 Go 版本")
		queue(none, none)
		a5 := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "go 1.27。"})
		g.assistant(a5, false)
		g.turnEnd(a5)
		g.agentEnd(s2, a5)
		g.settled(false, "")

		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u3 := g.userPrompt("解释一下 runLoop")
		queue(none, []string{"再画个图"})
		a6 := g.assistantMsg(ai.StopReasonAborted, ai.TextContent{Text: "runLoop 有两层循环"})
		a6.ErrorMessage = "Request was aborted"
		g.assistant(a6, true)
		g.turnEnd(a6)
		g.agentEnd(u3, a6)
		queue(none, none, "再画个图")
		g.settled(true, "")
	},

	// 从磁盘恢复的会话（server 打开会话文件时）：第一个事件是 session_loaded，带着恢复出来的消息，
	// 之后和普通会话一样。
	"session": func(g *gen) {
		read := call("toolu_41", "read", `{"path":"go.mod"}`)
		history := []ai.Message{
			&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "go.mod 里的模块名是什么？"}}, Timestamp: g.now()},
			g.assistantMsg(ai.StopReasonToolUse, read),
			&ai.ToolResultMessage{ToolCallID: read.ID, ToolName: read.Name, Content: []ai.Content{ai.TextContent{Text: "module gopi\n"}}, Timestamp: g.now()},
			g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "模块名是 gopi。"}),
		}
		g.emit(map[string]any{"type": SessionLoaded, "sessionId": "019a8f3c-5e2b-7c41-9d3e-2f6a1b0c4d5e", "messages": history})
		g.emit(map[string]any{"type": AgentStart})
		g.emit(map[string]any{"type": TurnStart})
		u := g.userPrompt("它用的 Go 版本呢？")
		a := g.assistantMsg(ai.StopReasonStop, ai.TextContent{Text: "刚才读到的 go.mod 里没有写，我再看一下。"})
		g.assistant(a, false)
		g.turnEnd(a)
		g.agentEnd(u, a)
		g.settled(false, "")
	},
}

// render 跑一个场景，把所有 Envelope 写成 JSONL（每行一个 JSON）。
func render(build func(*gen)) []byte {
	g := &gen{}
	build(g)
	var buf bytes.Buffer
	for _, e := range g.envs {
		line, _ := json.Marshal(e)
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// 每个场景：先生成（-update 时写文件），再和文件逐字节比较，最后用 CheckStream 验证它确实合法。
// "文件和代码一致"和"文件符合契约"两件事都要保证。
func TestGoldenStreams(t *testing.T) {
	for name, build := range scenarios {
		t.Run(name, func(t *testing.T) {
			want := render(build)
			path := filepath.Join("testdata", name+".jsonl")
			if *update {
				if err := os.WriteFile(path, want, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s is out of date; run go test ./protocol -run Golden -update", path)
			}
			if err := CheckStream(bytes.NewReader(got)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
