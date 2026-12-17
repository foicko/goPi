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

const API = "faux"

type Step func(conv ai.Context) *ai.AssistantMessage

func Reply(m *ai.AssistantMessage) Step {
	return func(ai.Context) *ai.AssistantMessage { return m }
}

func Text(s string) ai.TextContent { return ai.TextContent{Text: s} }

func Thinking(s string) ai.ThinkingContent {
	return ai.ThinkingContent{Thinking: s, ThinkingSignature: "faux-signature"}
}

var callSeq struct {
	sync.Mutex
	n int
}

func ToolCall(name string, args any) ai.ToolCall {
	callSeq.Lock()
	callSeq.n++
	id := fmt.Sprintf("faux_call_%d", callSeq.n)
	callSeq.Unlock()
	return ToolCallWithID(id, name, args)
}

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

func Message(blocks ...ai.Content) *ai.AssistantMessage {
	stop := ai.StopReasonStop
	for _, b := range blocks {
		if _, ok := b.(ai.ToolCall); ok {
			stop = ai.StopReasonToolUse
		}
	}
	return &ai.AssistantMessage{Content: blocks, StopReason: stop}
}

func Truncated(blocks ...ai.Content) *ai.AssistantMessage {
	m := Message(blocks...)
	m.StopReason = ai.StopReasonLength
	return m
}

func Error(msg string, blocks ...ai.Content) *ai.AssistantMessage {
	m := Message(blocks...)
	m.StopReason = ai.StopReasonError
	m.ErrorMessage = msg
	return m
}

type Provider struct {
	ChunkSize int
	Delay     time.Duration
	Name      string

	mu    sync.Mutex
	steps []Step
	calls []ai.Context
}

var _ ai.Provider = (*Provider)(nil)

func New(steps ...Step) *Provider {
	return &Provider{steps: steps}
}

func (p *Provider) Push(steps ...Step) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steps = append(p.steps, steps...)
}

func (p *Provider) Remaining() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.steps)
}

func (p *Provider) Calls() []ai.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ai.Context(nil), p.calls...)
}

func (p *Provider) Stream(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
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

	if step == nil {
		return ai.ErrorStream(ctx, model, fmt.Errorf("faux: no more scripted responses (call %d)", len(p.Calls())))
	}

	script := step(conv)
	return ai.NewEventStream(ctx, func(ctx context.Context, send func(ai.Event) bool) *ai.AssistantMessage {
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
			send(ai.Event{Type: ai.EventError, Reason: out.StopReason, Message: out})
			return out
		}
		out.ResponseID = fmt.Sprintf("faux_resp_%d", time.Now().UnixNano())
		out.Usage = estimateUsage(conv, script)

		s := &streamer{ctx: ctx, emit: send, out: out, chunk: chunk, delay: delay}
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
			send(ai.Event{Type: ai.EventError, Reason: out.StopReason, Message: out})
			return out
		}
		send(ai.Event{Type: ai.EventDone, Reason: out.StopReason, Message: out})
		return out
	})
}

type streamer struct {
	ctx   context.Context
	emit  func(ai.Event) bool
	out   *ai.AssistantMessage
	chunk int
	delay time.Duration
}

func (s *streamer) send(ev ai.Event) bool {
	if s.ctx.Err() != nil {
		return false
	}
	return s.emit(ev)
}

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
			s.out.Content[idx] = ai.ThinkingContent{Thinking: sb.String()}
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

func (s *streamer) aborted() *ai.AssistantMessage {
	s.out.StopReason = ai.StopReasonAborted
	s.out.ErrorMessage = "Request was aborted"
	s.emit(ai.Event{Type: ai.EventError, Reason: ai.StopReasonAborted, Message: s.out})
	return s.out
}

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
