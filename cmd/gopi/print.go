package main

// 打印模式（pi 的 modes/print-mode.ts）：发一条消息，agent 做完就退出。
//
// 输出分两路：assistant 的回答文字写 stdout，其余的（思考、工具调用、审批、用量）写 stderr。
// 这样 `gopi -p "..." > answer.md` 只得到回答本身。
//
// -json 时改为把每个事件包成 Envelope 写到 stdout，一行一个，和 Web 服务的 SSE 内容、
// protocol/testdata 里的 golden 文件是同一种格式，可以直接用 protocol.CheckStream 检查。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding"
	"gopi/protocol"
)

// sink 接收事件：agent.Event 或运行时自己的事件（protocol.*Event）。
type sink interface{ handle(ev any) }

// printMode 跑一次 runner（通常是包着 sess 的 settingsRunner），sess 用来在最后看结果。
func printMode(ctx context.Context, c options, sess *coding.AgentSession, runner protocol.Runner) int {
	var out sink
	color := !c.noColor && !c.jsonOut
	if c.jsonOut {
		out = &jsonSink{w: bufio.NewWriter(os.Stdout)}
	} else {
		out = &printer{color: color}
	}

	// 事件可能来自不同的 goroutine（并行执行的工具），这里加锁，保证一个事件完整地输出完再输出下一个。
	var mu sync.Mutex
	emit := func(ev any) {
		mu.Lock()
		defer mu.Unlock()
		out.handle(ev)
	}

	gate := &protocol.ApprovalGate{Needs: coding.NeedsApproval, Ask: terminalAsk(bufio.NewReader(os.Stdin), color)}
	if c.yes {
		gate.Needs = func(string) bool { return false }
	}

	prompt := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: c.prompt}}, Timestamp: time.Now().UnixMilli()}
	err := runner.Run(ctx, protocol.RunRequest{Prompt: prompt}, protocol.RunIO{Emit: emit, Approve: gate.Approve(emit)})

	// agent_settled 由运行时（这里就是 CLI）在 Run 返回后发出。
	settled := protocol.AgentSettledEvent{Aborted: ctx.Err() != nil}
	if err != nil {
		settled.ErrorMessage = err.Error()
	}
	emit(settled)
	if f, ok := out.(interface{ flush() }); ok {
		f.flush()
	}

	if err != nil {
		return 1
	}
	msgs := sess.Agent().State().Messages
	if last, ok := msgs[len(msgs)-1].(*ai.AssistantMessage); ok &&
		(last.StopReason == ai.StopReasonError || last.StopReason == ai.StopReasonAborted) {
		return 1
	}
	return 0
}

// jsonSink 把事件包成 Envelope，一行一个写出去（JSONL）。
type jsonSink struct {
	w  *bufio.Writer
	id int64
}

func (s *jsonSink) handle(ev any) {
	data, err := json.Marshal(ev)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi: marshal event:", err)
		return
	}
	s.id++
	line, _ := json.Marshal(protocol.Envelope{ID: s.id, At: time.Now().UnixMilli(), Event: data})
	s.w.Write(line)
	s.w.WriteByte('\n')
	s.w.Flush() // 每行都刷出去：读这个输出的程序（评测、调试）要实时看到事件
}

func (s *jsonSink) flush() { s.w.Flush() }

// printer 把事件打印成人能读的样子。它不保存消息内容，只靠事件里的增量往终端追加：
// 这和 Web 前端的做法一样，都是"界面 = 按顺序处理事件"。
type printer struct {
	color    bool
	inLine   bool // stdout 当前行是否还没换行
	inErrRow bool // stderr 当前行是否还没换行（思考内容）
}

// style 用 ANSI 转义序列给文字上色："\x1b[" + 代码 + "m" 开始，"\x1b[0m" 恢复默认。
func (p *printer) style(code, s string) string {
	if !p.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p *printer) endLines() {
	if p.inLine {
		fmt.Println()
		p.inLine = false
	}
	if p.inErrRow {
		fmt.Fprintln(os.Stderr)
		p.inErrRow = false
	}
}

func (p *printer) handle(ev any) {
	switch e := ev.(type) {
	case agent.MessageUpdate:
		p.blockEvent(e.AssistantMessageEvent)
	case agent.MessageEnd:
		if m, ok := e.Message.(*ai.AssistantMessage); ok {
			p.endLines()
			p.summary(m)
		}
	case agent.ToolExecutionStart:
		p.endLines()
		fmt.Fprintln(os.Stderr, p.style("36", fmt.Sprintf("→ %s %s", e.ToolName, clip(string(e.Args), 300))))
	case agent.ToolExecutionEnd:
		p.toolResult(e)
	case protocol.ToolApprovalResolvedEvent:
		if e.Decision == protocol.DecisionDeny {
			fmt.Fprintln(os.Stderr, p.style("33", "  已拒绝"))
		}
	case protocol.AutoRetryStartEvent:
		p.endLines()
		fmt.Fprintln(os.Stderr, p.style("33", fmt.Sprintf("⟳ 请求失败，%.1f 秒后第 %d/%d 次重试", float64(e.DelayMs)/1000, e.Attempt, e.MaxAttempts)))
	case protocol.AutoRetryEndEvent:
		p.endLines()
		if e.Success {
			fmt.Fprintln(os.Stderr, p.style("2", fmt.Sprintf("⟳ 第 %d 次重试成功", e.Attempt)))
		} else {
			fmt.Fprintln(os.Stderr, p.style("31", fmt.Sprintf("⟳ 重试 %d 次后放弃：%s", e.Attempt, e.FinalError)))
		}
	case protocol.AgentSettledEvent:
		p.endLines()
		if e.ErrorMessage != "" {
			fmt.Fprintln(os.Stderr, p.style("31", "gopi: "+e.ErrorMessage))
		}
		if e.Aborted {
			fmt.Fprintln(os.Stderr, p.style("33", "已中断"))
		}
	}
}

// blockEvent 处理流式块：思考写 stderr（灰色），文字写 stdout。
func (p *printer) blockEvent(ev ai.Event) {
	switch ev.Type {
	case ai.EventThinkingStart:
		p.endLines()
	case ai.EventThinkingDelta:
		if ev.Delta == "" {
			return
		}
		// 第一段思考内容到达时才写前缀：有的模型发一个空的思考块，不应该打印一个空的 "[thinking]"。
		if !p.inErrRow && !p.color {
			fmt.Fprint(os.Stderr, "[thinking] ")
		}
		fmt.Fprint(os.Stderr, p.style("2", ev.Delta)) // 2 = 暗淡
		p.inErrRow = true
	case ai.EventTextStart:
		p.endLines()
	case ai.EventTextDelta:
		fmt.Print(ev.Delta)
		p.inLine = true
	case ai.EventThinkingEnd, ai.EventTextEnd:
		p.endLines()
	}
}

// toolResult 打印工具结果的前几行：够看出成功还是失败，又不会刷屏。
func (p *printer) toolResult(e agent.ToolExecutionEnd) {
	var text strings.Builder
	for _, c := range e.Result.Content {
		if t, ok := c.(ai.TextContent); ok {
			text.WriteString(t.Text)
		}
	}
	lines := strings.Split(strings.TrimRight(text.String(), "\n"), "\n")
	const show = 6
	more := 0
	if len(lines) > show {
		more = len(lines) - show
		lines = lines[:show]
	}
	code := "2"
	if e.IsError {
		code = "31" // 红色
	}
	for _, l := range lines {
		fmt.Fprintln(os.Stderr, p.style(code, "  "+clip(l, 200)))
	}
	if more > 0 {
		fmt.Fprintln(os.Stderr, p.style("2", fmt.Sprintf("  …（还有 %d 行）", more)))
	}
}

func (p *printer) summary(m *ai.AssistantMessage) {
	u := m.Usage
	line := fmt.Sprintf("[%s] stopReason=%s  input=%d output=%d cacheRead=%d cacheWrite=%d",
		m.Model, m.StopReason, u.Input, u.Output, u.CacheRead, u.CacheWrite)
	fmt.Fprintln(os.Stderr, p.style("2", line))
	if m.ErrorMessage != "" {
		fmt.Fprintln(os.Stderr, p.style("31", "错误: "+m.ErrorMessage))
	}
}

// clip 把太长的一行截断，按 rune 截，不会切开中文。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
