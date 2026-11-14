// Package faux 是测试用的假 provider：按预先排好的剧本回放 assistant 消息，不联网、结果确定。
// 对应 pi 的 packages/ai/src/providers/faux.ts（study/03-agent-loop/faux.ts）。
//
// 用法：
//
//	p := faux.New(
//		faux.Reply(faux.Message(faux.Text("我来读一下"), faux.ToolCall("read", map[string]any{"path": "go.mod"}))),
//		faux.Reply(faux.Message(faux.Text("模块名是 gopi"))),
//	)
//	// 把 p 当作 ai.Provider 交给 agent；每次 Stream 取剧本的下一步。
//	p.Calls() // 每次请求收到的上下文，用来断言 agent 发了什么
//
// 事件严格按真实 provider 的顺序发出：start →（每个块 *_start → *_delta… → *_end）→ done / error，
// 文本和工具参数都切成小块，每一块之前检查 ctx，取消时以 aborted 结束并保留已经发出的部分。
// OnRequest 收到 {model, system, messages, tools} 的 JSON，OnRawEvent 收到每个 ai.Event 的 JSON（假 provider 的"线上格式"）。
package faux

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"gopi/ai"
)

// API 是假 provider 默认使用的协议名。
const API = "faux"

// Step 是剧本的一步：根据收到的上下文决定这次回复什么。
// 大多数测试用 Reply 返回固定消息；需要断言请求内容或按情况回复时，直接写函数。
//
// 例：根据最后一条 toolResult 决定回复内容
//
//	faux.Step(func(c ai.Context) *ai.AssistantMessage {
//		last := c.Messages[len(c.Messages)-1].(*ai.ToolResultMessage)
//		if last.IsError { return faux.Message(faux.Text("出错了，我换个办法")) }
//		return faux.Message(faux.Text("好了"))
//	})
type Step func(conv ai.Context) *ai.AssistantMessage

// Reply 返回固定消息的一步。
func Reply(m *ai.AssistantMessage) Step {
	return func(ai.Context) *ai.AssistantMessage { return m }
}

// Text、Thinking、ToolCall、Message 用来构造剧本里的消息。

func Text(s string) ai.TextContent { return ai.TextContent{Text: s} }

// Thinking 返回一个带签名的 thinking 块（签名随便填，假 provider 不校验）。
func Thinking(s string) ai.ThinkingContent {
	return ai.ThinkingContent{Thinking: s, ThinkingSignature: "faux-signature"}
}

// callSeq 是全局递增的工具调用编号。匿名结构体里嵌入 sync.Mutex 是 Go 的常见写法：
// callSeq.Lock() 直接可用，锁和它保护的数据放在一起。并行跑的测试也可能同时构造剧本，所以要加锁。
var callSeq struct {
	sync.Mutex
	n int
}

// ToolCall 返回一次工具调用。args 会被 json.Marshal；也可以直接传 json.RawMessage 或 string（当作原始 JSON）。
// id 自动生成（faux_call_1、faux_call_2……），需要固定 id 时用 ToolCallWithID。
func ToolCall(name string, args any) ai.ToolCall {
	callSeq.Lock()
	callSeq.n++
	id := fmt.Sprintf("faux_call_%d", callSeq.n)
	callSeq.Unlock()
	return ToolCallWithID(id, name, args)
}

// ToolCallWithID 和 ToolCall 一样，但使用给定的 id（需要在断言里写出 id 时用）。
func ToolCallWithID(id, name string, args any) ai.ToolCall {
	var raw json.RawMessage
	switch a := args.(type) {
	case nil:
		raw = json.RawMessage("{}")
	case json.RawMessage:
		raw = a
	case string:
		raw = json.RawMessage(a)
	default:
		b, err := json.Marshal(a)
		if err != nil {
			panic(fmt.Sprintf("faux.ToolCall: marshal args: %v", err))
		}
		raw = b
	}
	return ai.ToolCall{ID: id, Name: name, Arguments: raw}
}

// Message 用这些块组成一条回复。有工具调用时 StopReason 是 toolUse，否则是 stop。
func Message(blocks ...ai.Content) *ai.AssistantMessage {
	stop := ai.StopReasonStop
	for _, b := range blocks {
		if _, ok := b.(ai.ToolCall); ok {
			stop = ai.StopReasonToolUse
		}
	}
	return &ai.AssistantMessage{Content: blocks, StopReason: stop}
}

// Truncated 返回一条因为 max_tokens 被截断的回复（StopReason 为 length）。
func Truncated(blocks ...ai.Content) *ai.AssistantMessage {
	m := Message(blocks...)
	m.StopReason = ai.StopReasonLength
	return m
}

// Error 返回一条出错的回复（例如模拟 provider 返回 500）。
func Error(msg string, blocks ...ai.Content) *ai.AssistantMessage {
	m := Message(blocks...)
	m.StopReason = ai.StopReasonError
	m.ErrorMessage = msg
	return m
}

// Provider 是假 provider，满足 ai.Provider。可以在多个 goroutine 里使用。
type Provider struct {
	// ChunkSize 是每个 delta 的字符数（按 rune 计），默认 8。
	ChunkSize int
	// Delay 是每个 delta 之间的等待时间，默认 0。测试中断时设一个小值。
	Delay time.Duration
	// Name 写进消息的 Provider 字段，默认 "faux"（会被 Model.Provider 覆盖）。
	Name string

	// mu 保护下面两个字段：agent 的测试可能在另一个 goroutine 里调用 Stream，同时测试 goroutine 调 Calls()。
	mu    sync.Mutex
	steps []Step
	calls []ai.Context
}

var _ ai.Provider = (*Provider)(nil)

// New 创建一个按顺序回放 steps 的假 provider。
func New(steps ...Step) *Provider {
	return &Provider{steps: steps}
}

// Push 在剧本末尾追加步骤。
func (p *Provider) Push(steps ...Step) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steps = append(p.steps, steps...)
}

// Remaining 返回剧本还剩几步。测试结束时通常断言它为 0。
func (p *Provider) Remaining() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.steps)
}

// Calls 返回每次请求收到的上下文（按调用顺序）。消息切片是复制的，之后 agent 再追加也不影响。
func (p *Provider) Calls() []ai.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ai.Context(nil), p.calls...)
}

// Stream 取剧本的下一步并按真实协议发出事件。剧本用完时返回一条 error 消息（不 panic）。
func (p *Provider) Stream(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
	// 先复制切片：agent 之后会往自己的历史里追加消息，如果这里只保存切片头，
	// 它和 agent 的切片可能共用同一块底层数组，Calls() 里看到的历史就会被"事后改掉"。
	conv.Messages = append([]ai.Message(nil), conv.Messages...)
	conv.Tools = append([]ai.Tool(nil), conv.Tools...)

	p.mu.Lock()
	p.calls = append(p.calls, conv)
	var step Step
	if len(p.steps) > 0 {
		step = p.steps[0]
		p.steps = p.steps[1:]
	}
	chunk, delay := p.ChunkSize, p.Delay
	name := p.Name
	p.mu.Unlock()

	if chunk <= 0 {
		chunk = 8
	}
	if model.Provider != "" {
		name = model.Provider
	} else if name == "" {
		name = "faux"
	}
	api := model.API
	if api == "" {
		api = API
	}

	if opts.OnRequest != nil {
		if body, err := json.Marshal(struct {
			Model    string       `json:"model"`
			System   string       `json:"system,omitempty"`
			Messages []ai.Message `json:"messages"`
			Tools    []ai.Tool    `json:"tools,omitempty"`
		}{model.ID, conv.SystemPrompt, conv.Messages, conv.Tools}); err == nil {
			opts.OnRequest(body)
		}
	}

	// 剧本用完了还被调用，说明 agent 比预期多请求了一次（例如没在该停的时候停下）。
	// 返回 error 消息而不是 panic，测试能看到清楚的错误，而且 agent 也会按出错处理退出循环。
	if step == nil {
		return ai.ErrorStream(ctx, model, fmt.Errorf("faux: no more scripted responses (call %d)", len(p.Calls())))
	}

	// step 在 Stream 的调用方 goroutine 里同步执行（不在后台），这样 Step 函数里调用 t.Fatal 之类也是安全的。
	script := step(conv)
	return ai.NewEventStream(ctx, func(ctx context.Context, send func(ai.Event) bool) *ai.AssistantMessage {
		// 假 provider 没有线上格式，它的"原始流"就是它发出的 ai.Event 本身：每个事件以 JSON 交给 OnRawEvent，
		// Inspector 的"响应"页在演示模式下也有东西可看。
		emit := send
		if opts.OnRawEvent != nil {
			emit = func(ev ai.Event) bool {
				if data, err := json.Marshal(ev); err == nil {
					opts.OnRawEvent(string(ev.Type), string(data))
				}
				return send(ev)
			}
		}
		out := &ai.AssistantMessage{
			Content:   []ai.Content{},
			API:       api,
			Provider:  name,
			Model:     model.ID,
			Timestamp: time.Now().UnixMilli(),
		}
		if script == nil {
			out.StopReason = ai.StopReasonError
			out.ErrorMessage = "faux: step returned nil"
			emit(ai.Event{Type: ai.EventError, Reason: out.StopReason, Message: out})
			return out
		}
		out.ResponseID = fmt.Sprintf("faux_resp_%d", time.Now().UnixNano())
		out.Usage = estimateUsage(conv, script)

		s := &streamer{ctx: ctx, emit: emit, out: out, chunk: chunk, delay: delay}
		// start 事件里放一份不含内容的消息头副本：out 之后还会被修改，不能把同一个指针交出去（会有数据竞争）。
		header := *out
		header.Content = nil
		if !s.send(ai.Event{Type: ai.EventStart, Message: &header}) {
			return s.aborted()
		}
		for _, block := range script.Content {
			if !s.block(block) {
				return s.aborted()
			}
		}

		out.StopReason = script.StopReason
		if out.StopReason == "" {
			out.StopReason = ai.StopReasonStop
		}
		if out.StopReason == ai.StopReasonError || out.StopReason == ai.StopReasonAborted {
			out.ErrorMessage = script.ErrorMessage
			emit(ai.Event{Type: ai.EventError, Reason: out.StopReason, Message: out})
			return out
		}
		emit(ai.Event{Type: ai.EventDone, Reason: out.StopReason, Message: out})
		return out
	})
}

// streamer 负责"把一条完整消息拆成事件流"：每个块按 start → 若干 delta → end 发出，
// 每发一块之前检查 ctx，被取消时 out 里正好是"已经发出去的部分"。
type streamer struct {
	ctx   context.Context
	emit  func(ai.Event) bool
	out   *ai.AssistantMessage
	chunk int
	delay time.Duration
}

// send 发一个事件；ctx 已取消或消费者不读了返回 false。
func (s *streamer) send(ev ai.Event) bool {
	if s.ctx.Err() != nil {
		return false
	}
	return s.emit(ev)
}

// wait 在两个 delta 之间停 delay 那么久；等待期间 ctx 被取消就立刻返回 false。
// 用 NewTimer + Stop 而不是 time.After：提前返回时 Stop 能立即释放定时器。
func (s *streamer) wait() bool {
	if s.delay <= 0 {
		return s.ctx.Err() == nil
	}
	t := time.NewTimer(s.delay)
	defer t.Stop()
	select {
	case <-s.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// block 按 *_start → *_delta… → *_end 发出一个内容块，同时把已发出的部分写进 out.Content。
func (s *streamer) block(b ai.Content) bool {
	idx := len(s.out.Content)
	switch b := b.(type) {
	case ai.TextContent:
		s.out.Content = append(s.out.Content, ai.TextContent{})
		if !s.send(ai.Event{Type: ai.EventTextStart, ContentIndex: idx}) {
			return false
		}
		var sb strings.Builder
		for _, piece := range split(b.Text, s.chunk) {
			if !s.wait() {
				return false
			}
			sb.WriteString(piece)
			s.out.Content[idx] = ai.TextContent{Text: sb.String()}
			if !s.send(ai.Event{Type: ai.EventTextDelta, ContentIndex: idx, Delta: piece}) {
				return false
			}
		}
		s.out.Content[idx] = b
		return s.send(ai.Event{Type: ai.EventTextEnd, ContentIndex: idx, Content: b.Text})

	case ai.ThinkingContent:
		s.out.Content = append(s.out.Content, ai.ThinkingContent{})
		if !s.send(ai.Event{Type: ai.EventThinkingStart, ContentIndex: idx}) {
			return false
		}
		var sb strings.Builder
		for _, piece := range split(b.Thinking, s.chunk) {
			if !s.wait() {
				return false
			}
			sb.WriteString(piece)
			s.out.Content[idx] = ai.ThinkingContent{Thinking: sb.String()} // 签名最后才到，中断时没有签名
			if !s.send(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: idx, Delta: piece}) {
				return false
			}
		}
		s.out.Content[idx] = b
		return s.send(ai.Event{Type: ai.EventThinkingEnd, ContentIndex: idx, Content: b.Thinking})

	case ai.ToolCall:
		args := string(b.Arguments)
		if args == "" {
			args = "{}"
		}
		s.out.Content = append(s.out.Content, ai.ToolCall{ID: b.ID, Name: b.Name, Arguments: json.RawMessage("{}")})
		if !s.send(ai.Event{Type: ai.EventToolCallStart, ContentIndex: idx, ToolCall: &ai.ToolCall{ID: b.ID, Name: b.Name}}) {
			return false
		}
		var sb strings.Builder
		for _, piece := range split(args, s.chunk) {
			if !s.wait() {
				return false
			}
			sb.WriteString(piece)
			tc := ai.ToolCall{ID: b.ID, Name: b.Name, Arguments: json.RawMessage("{}")}
			// 和真实 provider 一样：参数还没收完时，Arguments 保持 {}，原因写进 ArgumentsError。
			// 这样测试中断时，能得到一个"参数不完整的工具调用"，和真实情况一致。
			if json.Valid([]byte(sb.String())) {
				tc.Arguments = json.RawMessage(sb.String())
			} else {
				tc.ArgumentsError = "incomplete tool arguments\n\nReceived arguments:\n" + sb.String()
			}
			s.out.Content[idx] = tc
			if !s.send(ai.Event{Type: ai.EventToolCallDelta, ContentIndex: idx, Delta: piece}) {
				return false
			}
		}
		final := b
		if len(final.Arguments) == 0 {
			final.Arguments = json.RawMessage("{}")
		}
		s.out.Content[idx] = final
		return s.send(ai.Event{Type: ai.EventToolCallEnd, ContentIndex: idx, ToolCall: &final})

	default:
		s.out.Content = append(s.out.Content, b)
		return true
	}
}

// aborted 以 aborted 结束，保留已经发出的部分。
func (s *streamer) aborted() *ai.AssistantMessage {
	s.out.StopReason = ai.StopReasonAborted
	s.out.ErrorMessage = "Request was aborted"
	s.emit(ai.Event{Type: ai.EventError, Reason: ai.StopReasonAborted, Message: s.out})
	return s.out
}

// split 把字符串按 n 个 rune 切块；空字符串返回空切片。
func split(s string, n int) []string {
	r := []rune(s)
	var out []string
	for i := 0; i < len(r); i += n {
		j := i + n
		if j > len(r) {
			j = len(r)
		}
		out = append(out, string(r[i:j]))
	}
	return out
}

// estimateUsage 粗略估算 token：字符数 / 4（pi 的 faux 和上下文统计用的也是这个估算）。
func estimateUsage(conv ai.Context, reply *ai.AssistantMessage) ai.Usage {
	in := len(conv.SystemPrompt)
	for _, m := range conv.Messages {
		if b, err := json.Marshal(m); err == nil {
			in += len(b)
		}
	}
	for _, t := range conv.Tools {
		in += len(t.Name) + len(t.Description) + len(t.Parameters)
	}
	out := 0
	for _, c := range reply.Content {
		switch c := c.(type) {
		case ai.TextContent:
			out += len(c.Text)
		case ai.ThinkingContent:
			out += len(c.Thinking)
		case ai.ToolCall:
			out += len(c.Name) + len(c.Arguments)
		}
	}
	u := ai.Usage{Input: (in + 3) / 4, Output: (out + 3) / 4}
	u.TotalTokens = u.Input + u.Output
	return u
}
