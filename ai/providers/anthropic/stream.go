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

// translator 把 Anthropic 的原始事件翻译成统一事件，同时就地构建 AssistantMessage。
// 对应 pi 的 stream() 里那条 if/else 链（study/02-anthropic-provider/anthropic-messages.ts）。
//
// 文本、思考、工具参数都是一小段一小段到达的。如果每个 delta 都去拼接 Content 里的字符串，
// 长回复会变成 O(n²) 的复制；所以增量先累积在 openBlock 的 strings.Builder 里，
// 块结束（或流中断）时再写回 out.Content。
type translator struct {
	out  *ai.AssistantMessage
	emit func(ai.Event) bool

	open       map[int]*openBlock // key 是 Anthropic 的块 index（它自己的序号），不是 Content 的下标
	sawStart   bool
	sawStop    bool
	cancelled  bool   // emit 返回 false：消费者不读了
	stopDetail string // refusal 等映射成 error 的停止原因说明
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

// ---- Anthropic 事件的线上格式（只取用到的字段）----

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

// handle 处理一个 SSE 事件。返回 error 表示流应该以错误结束。
func (t *translator) handle(ev sse.Event) error {
	switch ev.Event {
	case "message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop":
	case "error":
		// 流中途的错误事件，例如 overloaded_error：data 是 {"type":"error","error":{...}}
		var w wireEvent
		if json.Unmarshal([]byte(ev.Data), &w) == nil && w.Error != nil {
			return fmt.Errorf("%s: %s", w.Error.Type, w.Error.Message)
		}
		return errors.New(ev.Data)
	default:
		return nil // ping 和以后新增的事件：忽略
	}

	var w wireEvent
	if err := json.Unmarshal([]byte(ev.Data), &w); err != nil {
		return fmt.Errorf("could not parse Anthropic SSE event %s: %w; data=%s", ev.Event, err, ev.Data)
	}

	switch ev.Event {
	case "message_start":
		t.sawStart = true
		if w.Message != nil {
			t.out.ResponseID = w.Message.ID
			// input tokens 在这里就有了：即使后面中断，也知道这次请求花了多少输入。
			t.applyUsage(&w.Message.Usage)
		}

	case "content_block_start":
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
			// 安全过滤后的思考：内容是加密的，原样存进签名，回放时作为 redacted_thinking 发回。
			t.out.Content = append(t.out.Content, ai.ThinkingContent{Thinking: "[Reasoning redacted]", ThinkingSignature: b.Data, Redacted: true})
			t.open[w.Index] = &openBlock{contentIndex: idx, kind: "redacted"}
			t.push(ai.Event{Type: ai.EventThinkingStart, ContentIndex: idx})
		case "tool_use":
			ob := &openBlock{contentIndex: idx, kind: "tool_use", initialInput: b.Input}
			t.out.Content = append(t.out.Content, ai.ToolCall{ID: b.ID, Name: b.Name, Arguments: json.RawMessage("{}")})
			t.open[w.Index] = ob
			t.push(ai.Event{Type: ai.EventToolCallStart, ContentIndex: idx, ToolCall: &ai.ToolCall{ID: b.ID, Name: b.Name}})
		}
		// 其他块类型（服务端工具等）goPi 不用，不打开，后续的 delta/stop 也会被忽略。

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
			// 签名在 thinking 块结束前送来，不发统一事件；下一轮必须连同 thinking 原样发回。
			ob.signature.WriteString(d.Signature)
		case d.Type == "input_json_delta" && ob.kind == "tool_use":
			// 第一版先只累积原始字符串，content_block_stop 时再整体解析；
			// 边流边宽松解析（pi 的 streaming-json.ts）以后再补。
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
			t.applyUsage(w.Usage) // 累计值，不是增量：直接赋值
		}

	case "message_stop":
		t.sawStop = true
	}
	return nil
}

// flushBlock 把累积的增量写回 out.Content。工具调用在这里严格解析参数。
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
			raw = string(ob.initialInput) // 没有流式参数时，content_block_start 里的 input 就是完整参数
		}
		tc.Arguments, tc.ArgumentsError = parseArguments(raw)
		t.out.Content[ob.contentIndex] = tc
	}
}

// flushOpen 在流异常结束时调用：把还没结束的块里已经收到的内容写回，保留部分结果。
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
		usage.Reasoning = *u.OutputTokensDetails.ThinkingTokens // 已包含在 Output 里
	}
	usage.TotalTokens = usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
}

// parseArguments 严格解析完整的工具参数。必须是 JSON 对象；空字符串当作 {}。
// 失败时返回 {} 和错误说明（带上收到的原文），由工具校验阶段报告给模型。
func parseArguments(raw string) (json.RawMessage, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}"), ""
	}
	if !json.Valid([]byte(trimmed)) {
		return json.RawMessage("{}"), "invalid JSON in tool arguments\n\nReceived arguments:\n" + raw
	}
	if trimmed[0] != '{' {
		return json.RawMessage("{}"), "tool arguments must be a JSON object\n\nReceived arguments:\n" + raw
	}
	return json.RawMessage(trimmed), ""
}

// mapStopReason：Anthropic 的 stop_reason → 统一的 StopReason。对应 pi 的 mapStopReason。
// 未知的值当作错误，而不是猜一个（API 以后可能新增取值）。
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

// translate 读完整个 SSE 流。onRaw 不为 nil 时，每个原始事件都先交给它（给 Inspector 用）。
// 正常读完返回 nil；读取出错、事件出错、消费者不读了，都返回 error。
func (t *translator) translate(ctx context.Context, r io.Reader, onRaw func(event, data string)) error {
	for ev, err := range sse.Parse(r) {
		if err != nil {
			return err
		}
		if onRaw != nil {
			onRaw(ev.Event, ev.Data)
		}
		if err := t.handle(ev); err != nil {
			return err
		}
		if t.cancelled {
			return context.Cause(ctx)
		}
	}
	return nil
}

// finish 在流读完后做收尾检查，返回 nil 表示可以发 done。对应 pi 在 catch 之前的那几个 throw。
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

// parseErrorBody 从 HTTP 错误响应里取出可读的错误信息。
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
