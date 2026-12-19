package anthropic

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

	open       map[int]*openBlock
	sawStart   bool
	sawStop    bool
	cancelled  bool
	stopDetail string
}

type openBlock struct {
	contentIndex int
	kind         string // "text" | "thinking" | "tool_use"
	text         strings.Builder
	signature    strings.Builder
	args         strings.Builder
	initialInput json.RawMessage
}

func newTranslator(out *ai.AssistantMessage, emit func(ai.Event) bool) *translator {
	return &translator{out: out, emit: emit, open: map[int]*openBlock{}}
}

func (t *translator) push(ev ai.Event) {
	if !t.emit(ev) {
		t.cancelled = true
	}
}

type wireUsage struct {
	InputTokens              *int `json:"input_tokens"`
	OutputTokens             *int `json:"output_tokens"`
	CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
	OutputTokensDetails      *struct {
		ThinkingTokens *int `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

type wireEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		ID    string    `json:"id"`
		Model string    `json:"model"`
		Usage wireUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		Signature string          `json:"signature"`
		Data      string          `json:"data"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		Signature   string `json:"signature"`
		StopReason  string `json:"stop_reason"`
		StopDetails *struct {
			Explanation string `json:"explanation"`
		} `json:"stop_details"`
	} `json:"delta"`
	Usage *wireUsage `json:"usage"`
	Error *apiError  `json:"error"`
}

type apiError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (t *translator) handle(ev sse.Event) error {
	var w wireEvent
	eventType := ev.Event
	if eventType == "" {
		if strings.TrimSpace(ev.Data) == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(ev.Data), &w); err != nil {
			return fmt.Errorf("could not parse Anthropic SSE event: %w; data=%s", err, ev.Data)
		}
		eventType = w.Type
	}
	switch eventType {
	case "message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop":
	case "error":
		if ev.Event != "" {
			_ = json.Unmarshal([]byte(ev.Data), &w)
		}
		if w.Error != nil {
			return fmt.Errorf("%s: %s", w.Error.Type, w.Error.Message)
		}
		return errors.New(ev.Data)
	default:
		return nil
	}

	if ev.Event != "" {
		if err := json.Unmarshal([]byte(ev.Data), &w); err != nil {
			return fmt.Errorf("could not parse Anthropic SSE event %s: %w; data=%s", eventType, err, ev.Data)
		}
	}

	switch eventType {
	case "message_start":
		t.sawStart = true
		if w.Message != nil {
			t.out.ResponseID = w.Message.ID
			t.applyUsage(&w.Message.Usage)
		}

	case "content_block_start":
		if t.open[w.Index] != nil {
			return fmt.Errorf("duplicate Anthropic block index %d", w.Index)
		}
		if w.ContentBlock == nil {
			return nil
		}
		b := w.ContentBlock
		idx := len(t.out.Content)
		switch b.Type {
		case "text":
			ob := &openBlock{contentIndex: idx, kind: "text"}
			ob.text.WriteString(b.Text)
			t.out.Content = append(t.out.Content, ai.TextContent{Text: b.Text})
			t.open[w.Index] = ob
			t.push(ai.Event{Type: ai.EventTextStart, ContentIndex: idx})
		case "thinking":
			ob := &openBlock{contentIndex: idx, kind: "thinking"}
			ob.text.WriteString(b.Thinking)
			ob.signature.WriteString(b.Signature)
			t.out.Content = append(t.out.Content, ai.ThinkingContent{Thinking: b.Thinking, ThinkingSignature: b.Signature})
			t.open[w.Index] = ob
			t.push(ai.Event{Type: ai.EventThinkingStart, ContentIndex: idx})
		case "redacted_thinking":
			t.out.Content = append(t.out.Content, ai.ThinkingContent{Thinking: "[Reasoning redacted]", ThinkingSignature: b.Data, Redacted: true})
			t.open[w.Index] = &openBlock{contentIndex: idx, kind: "redacted"}
			t.push(ai.Event{Type: ai.EventThinkingStart, ContentIndex: idx})
		case "tool_use":
			ob := &openBlock{contentIndex: idx, kind: "tool_use", initialInput: b.Input}
			t.out.Content = append(t.out.Content, ai.ToolCall{ID: b.ID, Name: b.Name, Arguments: json.RawMessage("{}")})
			t.open[w.Index] = ob
			t.push(ai.Event{Type: ai.EventToolCallStart, ContentIndex: idx, ToolCall: &ai.ToolCall{ID: b.ID, Name: b.Name}})
		}

	case "content_block_delta":
		ob := t.open[w.Index]
		if ob == nil || w.Delta == nil {
			return nil
		}
		d := w.Delta
		switch {
		case d.Type == "text_delta" && ob.kind == "text":
			ob.text.WriteString(d.Text)
			t.push(ai.Event{Type: ai.EventTextDelta, ContentIndex: ob.contentIndex, Delta: d.Text})
		case d.Type == "thinking_delta" && ob.kind == "thinking":
			ob.text.WriteString(d.Thinking)
			t.push(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: ob.contentIndex, Delta: d.Thinking})
		case d.Type == "signature_delta" && ob.kind == "thinking":
			ob.signature.WriteString(d.Signature)
		case d.Type == "input_json_delta" && ob.kind == "tool_use":
			ob.args.WriteString(d.PartialJSON)
			t.push(ai.Event{Type: ai.EventToolCallDelta, ContentIndex: ob.contentIndex, Delta: d.PartialJSON})
		}

	case "content_block_stop":
		ob := t.open[w.Index]
		if ob == nil {
			return nil
		}
		delete(t.open, w.Index)
		t.flushBlock(ob)
		switch c := t.out.Content[ob.contentIndex].(type) {
		case ai.TextContent:
			t.push(ai.Event{Type: ai.EventTextEnd, ContentIndex: ob.contentIndex, Content: c.Text})
		case ai.ThinkingContent:
			t.push(ai.Event{Type: ai.EventThinkingEnd, ContentIndex: ob.contentIndex, Content: c.Thinking})
		case ai.ToolCall:
			t.push(ai.Event{Type: ai.EventToolCallEnd, ContentIndex: ob.contentIndex, ToolCall: &c})
		}

	case "message_delta":
		if w.Delta != nil && w.Delta.StopReason != "" {
			reason, detail, err := mapStopReason(w.Delta.StopReason)
			if err != nil {
				return err
			}
			if w.Delta.StopDetails != nil && w.Delta.StopDetails.Explanation != "" {
				detail = w.Delta.StopDetails.Explanation
			}
			t.out.StopReason = reason
			t.stopDetail = detail
		}
		if w.Usage != nil {
			t.applyUsage(w.Usage)
		}

	case "message_stop":
		t.sawStop = true
		for _, block := range t.open {
			if block.kind == "tool_use" && t.out.StopReason != ai.StopReasonLength {
				return errors.New("Anthropic stream ended with an unfinished tool call")
			}
		}
	}
	return nil
}

func (t *translator) flushBlock(ob *openBlock) {
	switch ob.kind {
	case "text":
		t.out.Content[ob.contentIndex] = ai.TextContent{Text: ob.text.String()}
	case "thinking":
		t.out.Content[ob.contentIndex] = ai.ThinkingContent{Thinking: ob.text.String(), ThinkingSignature: ob.signature.String()}
	case "tool_use":
		tc := t.out.Content[ob.contentIndex].(ai.ToolCall)
		raw := ob.args.String()
		if strings.TrimSpace(raw) == "" && len(ob.initialInput) > 0 {
			raw = string(ob.initialInput)
		}
		tc.Arguments, tc.ArgumentsError = ai.ParseToolArguments(raw)
		t.out.Content[ob.contentIndex] = tc
	}
}

func (t *translator) flushOpen() {
	for idx, ob := range t.open {
		t.flushBlock(ob)
		delete(t.open, idx)
	}
}

func (t *translator) applyUsage(u *wireUsage) {
	usage := &t.out.Usage
	if u.InputTokens != nil {
		usage.Input = *u.InputTokens
	}
	if u.OutputTokens != nil {
		usage.Output = *u.OutputTokens
	}
	if u.CacheReadInputTokens != nil {
		usage.CacheRead = *u.CacheReadInputTokens
	}
	if u.CacheCreationInputTokens != nil {
		usage.CacheWrite = *u.CacheCreationInputTokens
	}
	if u.OutputTokensDetails != nil && u.OutputTokensDetails.ThinkingTokens != nil {
		usage.Reasoning = *u.OutputTokensDetails.ThinkingTokens
	}
	usage.TotalTokens = usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
}

func mapStopReason(reason string) (ai.StopReason, string, error) {
	switch reason {
	case "end_turn", "pause_turn", "stop_sequence":
		return ai.StopReasonStop, "", nil
	case "max_tokens":
		return ai.StopReasonLength, "", nil
	case "tool_use":
		return ai.StopReasonToolUse, "", nil
	case "refusal":
		return ai.StopReasonError, "The model refused to complete the request", nil
	case "sensitive":
		return ai.StopReasonError, "Provider stopped with: sensitive", nil
	default:
		return "", "", fmt.Errorf("unhandled stop reason: %s", reason)
	}
}

func (t *translator) translate(ctx context.Context, r io.Reader) error {
	for ev, err := range sse.Parse(r) {
		if err != nil {
			return err
		}
		if err := t.handle(ev); err != nil {
			return err
		}
		if t.cancelled {
			return context.Cause(ctx)
		}
		if t.sawStop {
			return nil
		}
	}
	return nil
}

func (t *translator) finish() error {
	switch {
	case t.sawStart && !t.sawStop:
		return errors.New("Anthropic stream ended before message_stop")
	case t.out.StopReason == "":
		return errors.New("Anthropic stream ended without a stop reason")
	case t.out.StopReason == ai.StopReasonError:
		return errors.New(t.stopDetail)
	}
	return nil
}

func parseErrorBody(status int, body []byte) string {
	var w struct {
		Error *apiError `json:"error"`
	}
	if json.Unmarshal(body, &w) == nil && w.Error != nil && w.Error.Message != "" {
		return fmt.Sprintf("HTTP %d %s: %s", status, w.Error.Type, w.Error.Message)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return fmt.Sprintf("HTTP %d", status)
	}
	return fmt.Sprintf("HTTP %d: %s", status, body)
}
