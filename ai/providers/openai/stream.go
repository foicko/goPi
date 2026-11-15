package openai

// 流式响应：把 Responses 的 SSE 事件翻译成统一的 ai.Event，同时就地构建 AssistantMessage。
// 对应 pi 的 openai-responses-shared.ts：
//
//	translator.handle     ← processResponsesStream 里那条按 event.type 分派的 if/else 链
//	translator.createSlot ← createSlot（output_item.added：一个 item 开始，对应一个内容块）
//	translator.finalize   ← finalizeResponse（response.completed / incomplete：usage 和停止原因）
//	translator.finish     ← 循环之后的两个检查（没有终止事件、工具调用没收尾）
//	mapStopReason         ← mapStopReason
//
// Responses 一次回复的事件顺序（真实样例见 testdata/responses-tool.sse）：
//
//	response.created / response.in_progress           响应开始（带 id）
//	response.output_item.added       output_index=0   一个 item 开始：reasoning / message / function_call
//	response.reasoning_text.delta    ×N               思考的增量（OpenAI 自家模型是 reasoning_summary_text.delta）
//	response.output_item.done        output_index=0   item 结束，带完整内容（以它为准）
//	response.output_item.added       output_index=1   下一个 item……
//	response.function_call_arguments.delta ×N         工具参数的增量
//	response.function_call_arguments.done             完整参数
//	response.completed                                 usage 和最终状态
//
// 和 Anthropic 的对应：item ≈ 内容块，output_index ≈ 块的 index。不同的是 item 结束时（output_item.done）
// 会把完整内容再给一遍，pi 以这一份为准，覆盖增量拼出来的结果。
//
// 没有移植：custom_tool_call（grammar 工具）、Azure 的 encrypted_content 回填、service tier 计价。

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

	slots      map[int]*slot // key 是 output_index
	unfinished map[int]bool  // 还没收到 output_item.done 的工具调用（key 是 Content 下标）
	terminal   bool          // 收到了 response.completed / incomplete / failed
	cancelled  bool
	stopDetail string // incomplete 等映射成 error 的说明
}

// slot 是一个正在接收的 item（pi 的 ResponsesOutputSlot）。增量累积在 Builder 里，item 结束时写回 out.Content。
type slot struct {
	kind         string // "thinking" | "text" | "toolCall"
	contentIndex int
	text         strings.Builder
	args         strings.Builder
	signature    string // thinking：整个 reasoning item 的 JSON；text：encodeTextSignature 的结果
}

func newTranslator(out *ai.AssistantMessage, emit func(ai.Event) bool) *translator {
	return &translator{out: out, emit: emit, slots: map[int]*slot{}, unfinished: map[int]bool{}}
}

func (t *translator) push(ev ai.Event) {
	if !t.emit(ev) {
		t.cancelled = true
	}
}

// ---- Responses 事件的线上格式（只取用到的字段）----

type wireEvent struct {
	Type        string          `json:"type"`
	OutputIndex int             `json:"output_index"`
	Item        json.RawMessage `json:"item"`
	Delta       string          `json:"delta"`
	Arguments   *string         `json:"arguments"`
	Response    *wireResponse   `json:"response"`
	Code        string          `json:"code"`
	Message     string          `json:"message"`
}

// wireItem 是 output item 里用到的字段。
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

// handle 处理一个 SSE 事件（pi 的 processResponsesStream 循环体）。
func (t *translator) handle(ev sse.Event) error {
	var w wireEvent
	if err := json.Unmarshal([]byte(ev.Data), &w); err != nil {
		return fmt.Errorf("invalid Responses event %q: %w", ev.Event, err)
	}
	switch w.Type {
	case "response.created":
		if w.Response != nil && w.Response.ID != "" {
			t.out.ResponseID = w.Response.ID
		}

	case "response.output_item.added":
		var item wireItem
		json.Unmarshal(w.Item, &item)
		t.createSlot(w.OutputIndex, item)

	// 思考：OpenAI 自家模型只给摘要（summary），DeepSeek 等给原文（reasoning_text）；两种都当思考的增量。
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		if s := t.slot(w.OutputIndex, "thinking"); s != nil {
			s.text.WriteString(w.Delta)
			t.push(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: s.contentIndex, Delta: w.Delta})
		}
	case "response.reasoning_summary_part.done":
		// 几段摘要之间空一行。
		if s := t.slot(w.OutputIndex, "thinking"); s != nil {
			s.text.WriteString("\n\n")
			t.push(ai.Event{Type: ai.EventThinkingDelta, ContentIndex: s.contentIndex, Delta: "\n\n"})
		}

	// 文本：拒绝回答（refusal）也当文本显示。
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
		// 完整参数以这一份为准。如果增量拼出来的正好是它的前缀，把缺的那段作为最后一个增量补发
		// （pi 的 ToolCallArgumentsStream.replace）；不是前缀就直接替换，不再发增量。
		if s := t.slot(w.OutputIndex, "toolCall"); s != nil && w.Arguments != nil {
			t.replaceArgs(s, *w.Arguments)
		}

	case "response.output_item.done":
		var item wireItem
		json.Unmarshal(w.Item, &item)
		t.finishItem(w.OutputIndex, item, w.Item)

	case "response.completed", "response.incomplete":
		if w.Response != nil {
			t.finalize(w.Response)
		} else {
			t.terminal = true
		}

	case "error":
		return fmt.Errorf("Error Code %s: %s", w.Code, w.Message)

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

// slot 返回某个 output_index 上指定类型的 item；类型不对（或没有）时返回 nil，事件被忽略（pi 的 getSlot）。
func (t *translator) slot(outputIndex int, kind string) *slot {
	if s := t.slots[outputIndex]; s != nil && s.kind == kind {
		return s
	}
	return nil
}

// createSlot 为一个新 item 在 Content 里占一个位置，发 *_start（pi 的 createSlot）。不认识的 item 类型忽略。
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
		// 工具调用的 id 存成 "call_id|item_id"：回放时两个都要（pi 同样的约定）。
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

// applyPhase：message item 的 phase 是 final_answer 时，这就是最终回答（pi 的 applyMessagePhaseStopReason）。
func (t *translator) applyPhase(item wireItem) {
	if item.Type == "message" && item.Phase == "final_answer" {
		t.out.StopReason = ai.StopReasonStop
	}
}

// replaceArgs 用完整参数替换累积的增量（见 function_call_arguments.done）。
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

// finishItem 处理 output_item.done：以 item 里的完整内容为准写回 Content，发 *_end（pi 的同名分支）。
// 没收到 added 就直接 done 的 item，先补建一个（pi 的 getOrCreateSlot）。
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
		// 签名就是整个 reasoning item（带 encrypted_content），下一轮原样发回去。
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
		s.text.Reset()
		s.text.WriteString(b.String())
		s.signature = encodeTextSignature(item.ID, item.Phase)
		t.flush(s)
		t.push(ai.Event{Type: ai.EventTextEnd, ContentIndex: s.contentIndex, Content: b.String()})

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
	delete(t.slots, outputIndex)
}

// flush 把一个 item 累积的内容写回 out.Content。工具参数在这里严格解析。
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

// flushOpen 在流异常结束时调用：把还没结束的 item 里已经收到的内容写回，保留部分结果。
func (t *translator) flushOpen() {
	for idx, s := range t.slots {
		t.flush(s)
		delete(t.slots, idx)
	}
}

// finalize 处理终止事件：usage、停止原因（pi 的 finalizeResponse）。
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
		// OpenAI 的 input_tokens 包含缓存命中和缓存写入，减掉它们才是"没走缓存的输入"，和 Anthropic 的口径一致。
		t.out.Usage = ai.Usage{
			Input:       max(0, u.InputTokens-cached-cacheWrite),
			Output:      u.OutputTokens,
			CacheRead:   cached,
			CacheWrite:  cacheWrite,
			TotalTokens: u.TotalTokens,
		}
		if d := u.OutputTokensDetails; d != nil {
			t.out.Usage.Reasoning = d.ReasoningTokens // 已经算在 Output 里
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

// mapStopReason：响应的 status（和 incomplete 的原因）→ 统一的 StopReason（pi 的 mapStopReason）。
// incomplete 只有"输出到了上限"算 length，别的原因（例如内容过滤）都是错误。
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
		return ai.StopReasonError, "" // finish 报 "An unknown error occurred"（pi 同样没有更具体的说明）
	default:
		return ai.StopReasonError, "Unhandled stop reason: " + status
	}
}

// translate 读完整个 SSE 流。onRaw 不为 nil 时，每个原始事件都先交给它（给 Inspector 用）。
func (t *translator) translate(ctx context.Context, r io.Reader, onRaw func(event, data string)) error {
	for ev, err := range sse.Parse(r) {
		if err != nil {
			return err
		}
		if onRaw != nil {
			onRaw(ev.Event, ev.Data)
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

// finish 在流读完后检查（pi 在循环之后的两个 throw，加上 stream() 里对 stopReason 的检查）。
func (t *translator) finish() error {
	switch {
	case !t.terminal:
		return errors.New("OpenAI Responses stream ended before a terminal response event")
	case t.out.StopReason == "":
		return errors.New("OpenAI Responses stream ended without a stop reason")
	case t.out.StopReason == ai.StopReasonError:
		return errors.New(or(t.stopDetail, "An unknown error occurred"))
	}
	// agent 会执行最终消息里的每个工具调用。没收到 output_item.done 的调用，参数可能是半截的，不能交出去。
	if t.out.StopReason == ai.StopReasonToolUse {
		for idx := range t.unfinished {
			tc := t.out.Content[idx].(ai.ToolCall)
			return fmt.Errorf("OpenAI Responses stream completed with an unfinished tool call: %s (%s)", tc.Name, tc.ID)
		}
	}
	return nil
}

// parseErrorBody 从 HTTP 错误响应里取出可读的错误信息。OpenAI 的错误体是 {"error": {message, type, param, code}}。
// 格式和 Anthropic provider 一样以 "HTTP <状态码>" 开头：ai.IsRetryableAssistantError 和 ai.IsContextOverflow 靠它判断。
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

// or 返回第一个非空字符串（pi 里的 a || b || c）。
func or(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
