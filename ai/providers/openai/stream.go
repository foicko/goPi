package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopi/ai"
	"gopi/ai/sse"
)

type translator struct {
	out  *ai.AssistantMessage
	emit func(ai.Event) bool

	slots      map[int]*slot
	unfinished map[int]bool
	terminal   bool
	cancelled  bool
	stopDetail string
}

type slot struct {
	kind         string // "thinking" | "text" | "toolCall"
	contentIndex int
	text         strings.Builder
	args         strings.Builder
	signature    string
}

func newTranslator(out *ai.AssistantMessage, emit func(ai.Event) bool) *translator {
	return &translator{out: out, emit: emit, slots: map[int]*slot{}, unfinished: map[int]bool{}}
}

func (t *translator) push(ev ai.Event) {
	if !t.emit(ev) {
		t.cancelled = true
	}
}

type wireEvent struct {
	Type        string          `json:"type"`
	OutputIndex int             `json:"output_index"`
	Item        json.RawMessage `json:"item"`
	Delta       string          `json:"delta"`
	Arguments   *string         `json:"arguments"`
	Response    *wireResponse   `json:"response"`
	Code        string          `json:"code"`
	Message     string          `json:"message"`
	Error       *struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type wireItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Phase     string `json:"phase"`
	Summary   []struct {
		Text string `json:"text"`
	} `json:"summary"`
	Content []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
}

type wireResponse struct {
	ID                string `json:"id"`
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Usage *struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		TotalTokens        int `json:"total_tokens"`
		InputTokensDetails *struct {
			CachedTokens     int `json:"cached_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
		OutputTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	} `json:"usage"`
}

func (t *translator) handle(ev sse.Event) error {
	var w wireEvent
	if err := json.Unmarshal([]byte(ev.Data), &w); err != nil {
		return fmt.Errorf("invalid Responses event %q: %w", ev.Event, err)
	}
	var item wireItem
	if w.Type == "response.output_item.added" || w.Type == "response.output_item.done" {
		if err := json.Unmarshal(w.Item, &item); err != nil {
			return fmt.Errorf("invalid %s: %w", w.Type, err)
		}
		if item.Type == "" {
			return fmt.Errorf("missing item type in %s", w.Type)
		}
		if slot, seen := t.slots[w.OutputIndex]; seen && (slot == nil || w.Type == "response.output_item.added") {
			return fmt.Errorf("duplicate output_index %d", w.OutputIndex)
		}
	}
	switch w.Type {
	case "response.created":
		if w.Response != nil && w.Response.ID != "" {
			t.out.ResponseID = w.Response.ID
		}

	case "response.output_item.added":
		t.createSlot(w.OutputIndex, item)

	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		if s := t.slot(w.OutputIndex, "thinking"); s != nil {
			s.text.WriteString(w.Delta)
			t.push(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: s.contentIndex, Delta: w.Delta})
		}
	case "response.reasoning_summary_part.done":
		if s := t.slot(w.OutputIndex, "thinking"); s != nil {
			s.text.WriteString("\n\n")
			t.push(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: s.contentIndex, Delta: "\n\n"})
		}

	case "response.output_text.delta", "response.refusal.delta":
		if s := t.slot(w.OutputIndex, "text"); s != nil {
			s.text.WriteString(w.Delta)
			t.push(ai.Event{Type: ai.EventTextDelta, ContentIndex: s.contentIndex, Delta: w.Delta})
		}

	case "response.function_call_arguments.delta":
		if s := t.slot(w.OutputIndex, "toolCall"); s != nil {
			s.args.WriteString(w.Delta)
			t.push(ai.Event{Type: ai.EventToolCallDelta, ContentIndex: s.contentIndex, Delta: w.Delta})
		}
	case "response.function_call_arguments.done":
		if s := t.slot(w.OutputIndex, "toolCall"); s != nil && w.Arguments != nil {
			t.replaceArgs(s, *w.Arguments)
		}

	case "response.output_item.done":
		t.finishItem(w.OutputIndex, item, w.Item)

	case "response.completed", "response.incomplete":
		if w.Response != nil {
			t.finalize(w.Response)
		} else {
			t.terminal = true
		}

	case "error":
		code, msg := w.Code, w.Message
		if w.Error != nil {
			code = or(code, w.Error.Code, w.Error.Type)
			msg = or(msg, w.Error.Message)
		}
		if code == "" && msg == "" {
			return errors.New(strings.TrimSpace(ev.Data))
		}
		return fmt.Errorf("Error Code %s: %s", code, msg)

	case "response.failed":
		t.terminal = true
		msg := "Unknown error (no error details in response)"
		if r := w.Response; r != nil {
			switch {
			case r.Error != nil:
				msg = fmt.Sprintf("%s: %s", or(r.Error.Code, "unknown"), or(r.Error.Message, "no message"))
			case r.IncompleteDetails != nil && r.IncompleteDetails.Reason != "":
				msg = "incomplete: " + r.IncompleteDetails.Reason
			}
		}
		return errors.New(msg)
	}
	return nil
}

func (t *translator) slot(outputIndex int, kind string) *slot {
	if s := t.slots[outputIndex]; s != nil && s.kind == kind {
		return s
	}
	return nil
}

func (t *translator) createSlot(outputIndex int, item wireItem) *slot {
	s := &slot{contentIndex: len(t.out.Content)}
	switch item.Type {
	case "reasoning":
		s.kind = "thinking"
		t.out.Content = append(t.out.Content, ai.ThinkingContent{})
		t.push(ai.Event{Type: ai.EventThinkingStart, ContentIndex: s.contentIndex})
	case "message":
		s.kind = "text"
		t.applyPhase(item)
		t.out.Content = append(t.out.Content, ai.TextContent{})
		t.push(ai.Event{Type: ai.EventTextStart, ContentIndex: s.contentIndex})
	case "function_call":
		s.kind = "toolCall"
		tc := ai.ToolCall{ID: item.CallID + "|" + item.ID, Name: item.Name, Arguments: json.RawMessage("{}")}
		s.args.WriteString(item.Arguments)
		t.out.Content = append(t.out.Content, tc)
		t.unfinished[s.contentIndex] = true
		t.push(ai.Event{Type: ai.EventToolCallStart, ContentIndex: s.contentIndex, ToolCall: &ai.ToolCall{ID: tc.ID, Name: tc.Name}})
	default:
		return nil
	}
	t.slots[outputIndex] = s
	return s
}

func (t *translator) applyPhase(item wireItem) {
	if item.Type == "message" && item.Phase == "final_answer" {
		t.out.StopReason = ai.StopReasonStop
	}
}

func (t *translator) replaceArgs(s *slot, full string) {
	have := s.args.String()
	if full == have {
		return
	}
	s.args.Reset()
	s.args.WriteString(full)
	if rest, ok := strings.CutPrefix(full, have); ok && rest != "" {
		t.push(ai.Event{Type: ai.EventToolCallDelta, ContentIndex: s.contentIndex, Delta: rest})
	}
}

func (t *translator) finishItem(outputIndex int, item wireItem, raw json.RawMessage) {
	t.applyPhase(item)
	s := t.slots[outputIndex]
	if s == nil {
		if s = t.createSlot(outputIndex, item); s == nil {
			return
		}
	}
	switch {
	case item.Type == "reasoning" && s.kind == "thinking":
		var summary, content []string
		for _, p := range item.Summary {
			summary = append(summary, p.Text)
		}
		for _, p := range item.Content {
			content = append(content, p.Text)
		}
		text := or(strings.Join(summary, "\n\n"), strings.Join(content, "\n\n"), s.text.String())
		s.text.Reset()
		s.text.WriteString(text)
		s.signature = string(compact(raw))
		t.flush(s)
		t.push(ai.Event{Type: ai.EventThinkingEnd, ContentIndex: s.contentIndex, Content: text})

	case item.Type == "message" && s.kind == "text":
		var b strings.Builder
		for _, p := range item.Content {
			if p.Type == "output_text" {
				b.WriteString(p.Text)
			} else {
				b.WriteString(p.Refusal)
			}
		}
		if b.Len() > 0 {
			s.text.Reset()
			s.text.WriteString(b.String())
		}
		s.signature = encodeTextSignature(item.ID, item.Phase)
		t.flush(s)
		t.push(ai.Event{Type: ai.EventTextEnd, ContentIndex: s.contentIndex, Content: s.text.String()})

	case item.Type == "function_call" && s.kind == "toolCall":
		if item.Arguments != "" {
			t.replaceArgs(s, item.Arguments)
		}
		t.flush(s)
		delete(t.unfinished, s.contentIndex)
		tc := t.out.Content[s.contentIndex].(ai.ToolCall)
		t.push(ai.Event{Type: ai.EventToolCallEnd, ContentIndex: s.contentIndex, ToolCall: &tc})

	default:
		return
	}
	t.slots[outputIndex] = nil
}

func (t *translator) flush(s *slot) {
	switch s.kind {
	case "thinking":
		t.out.Content[s.contentIndex] = ai.ThinkingContent{Thinking: s.text.String(), ThinkingSignature: s.signature}
	case "text":
		t.out.Content[s.contentIndex] = ai.TextContent{Text: s.text.String(), TextSignature: s.signature}
	case "toolCall":
		tc := t.out.Content[s.contentIndex].(ai.ToolCall)
		tc.Arguments, tc.ArgumentsError = ai.ParseToolArguments(s.args.String())
		t.out.Content[s.contentIndex] = tc
	}
}

func (t *translator) flushOpen() {
	for idx, s := range t.slots {
		if s != nil {
			t.flush(s)
		}
		delete(t.slots, idx)
	}
}

func (t *translator) finalize(r *wireResponse) {
	t.terminal = true
	if r.ID != "" {
		t.out.ResponseID = r.ID
	}
	if u := r.Usage; u != nil {
		cached, cacheWrite := 0, 0
		if d := u.InputTokensDetails; d != nil {
			cached, cacheWrite = d.CachedTokens, d.CacheWriteTokens
		}
		t.out.Usage = ai.Usage{
			Input:       max(0, u.InputTokens-cached-cacheWrite),
			Output:      u.OutputTokens,
			CacheRead:   cached,
			CacheWrite:  cacheWrite,
			TotalTokens: u.TotalTokens,
		}
		if d := u.OutputTokensDetails; d != nil {
			t.out.Usage.Reasoning = d.ReasoningTokens
		}
	}
	reason := ""
	if r.IncompleteDetails != nil {
		reason = r.IncompleteDetails.Reason
	}
	stop, detail := mapStopReason(r.Status, reason)
	t.out.StopReason, t.stopDetail = stop, detail
	if stop == ai.StopReasonStop {
		for _, c := range t.out.Content {
			if _, ok := c.(ai.ToolCall); ok {
				t.out.StopReason = ai.StopReasonToolUse
				break
			}
		}
	}
}

func mapStopReason(status, incompleteReason string) (ai.StopReason, string) {
	switch status {
	case "", "completed", "in_progress", "queued":
		return ai.StopReasonStop, ""
	case "incomplete":
		if incompleteReason == "max_output_tokens" {
			return ai.StopReasonLength, ""
		}
		if incompleteReason != "" {
			return ai.StopReasonError, "Response incomplete: " + incompleteReason
		}
		return ai.StopReasonError, "Response incomplete without a provider reason"
	case "failed", "cancelled":
		return ai.StopReasonError, ""
	default:
		return ai.StopReasonError, "Unhandled stop reason: " + status
	}
}

func (t *translator) translate(ctx context.Context, r io.Reader) error {
	for ev, err := range sse.Parse(r) {
		if err != nil {
			return err
		}
		if ev.Data == "" || ev.Data == "[DONE]" {
			continue
		}
		if err := t.handle(ev); err != nil {
			return err
		}
		if t.cancelled {
			return context.Cause(ctx)
		}
		if t.terminal {
			return nil
		}
	}
	return nil
}

func (t *translator) finish() error {
	switch {
	case !t.terminal:
		return errors.New("OpenAI Responses stream ended before a terminal response event")
	case t.out.StopReason == "":
		return errors.New("OpenAI Responses stream ended without a stop reason")
	case t.out.StopReason == ai.StopReasonError:
		return errors.New(or(t.stopDetail, "An unknown error occurred"))
	}
	if t.out.StopReason == ai.StopReasonToolUse {
		for idx := range t.unfinished {
			tc := t.out.Content[idx].(ai.ToolCall)
			return fmt.Errorf("OpenAI Responses stream completed with an unfinished tool call: %s (%s)", tc.Name, tc.ID)
		}
	}
	return nil
}

func parseErrorBody(status int, body []byte) string {
	var w struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &w) == nil && w.Error != nil && w.Error.Message != "" {
		kind := w.Error.Type
		if code, ok := w.Error.Code.(string); ok && code != "" && kind == "" {
			kind = code
		}
		return fmt.Sprintf("HTTP %d %s: %s", status, kind, w.Error.Message)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return fmt.Sprintf("HTTP %d", status)
	}
	return fmt.Sprintf("HTTP %d: %s", status, body)
}

func compact(raw json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return raw
	}
	return buf.Bytes()
}

func or(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
