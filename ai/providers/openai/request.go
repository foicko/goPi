package openai

// 请求体：把统一的 ai.Context 转成 OpenAI Responses 的 POST /responses 请求。
// 对应 pi 的 packages/ai/src/api/openai-responses.ts 的 buildParams，以及
// openai-responses-shared.ts 的 convertResponsesMessages / convertResponsesTools：
//
//	buildRequest            ← buildParams
//	convertMessages         ← convertResponsesMessages（消息 → input item）
//	convertTools            ← convertResponsesTools
//	convertToolResultOutput ← convertToolResultOutput
//	normalizeToolCallID     ← convertResponsesMessages 里的 normalizeToolCallId
//	normalizeIDPart         ← normalizeIdPart
//	encodeTextSignature     ← encodeTextSignatureV1
//	parseTextSignature      ← parseTextSignature
//	shortHash               ← utils/hash.ts 的 shortHash
//
// 和 Anthropic 最大的不同：Responses 的历史不是"消息里放内容块"，而是一串扁平的 item：
// 一条 assistant 消息拆成 reasoning item、message item、function_call item……；工具结果是单独的
// function_call_output item。pi 的 ToolCall.id 存成 "call_id|item_id"，两个 id 都要留着回放。
//
// 没有移植（pi 为 OpenAI 自家后端做的）：grammar / custom 工具、additional_tools 和 tool_search、
// configuration_update、prompt_cache_key 和缓存保留时间、service_tier、ChatGPT 账号登录的特殊处理、
// strict 模式。goPi 的 system prompt 只是一个字符串（没有 pi 的 system 消息），放在 input 的第一个 item。

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"gopi/ai"
)

// minOutputTokens：OpenAI Responses 不接受小于 16 的 max_output_tokens（pi 的 OPENAI_RESPONSES_MIN_OUTPUT_TOKENS）。
const minOutputTokens = 16

// openAIToolCallProviders 是工具调用 id 保留 "call_id|item_id" 两段的 provider（pi 的 OPENAI_TOOL_CALL_PROVIDERS）。
// 别的兼容端点（例如 DeepSeek）只认 call_id，item id 回放时整段处理成 call_id。
var openAIToolCallProviders = map[string]bool{"openai": true, "openai-codex": true, "opencode": true}

type request struct {
	Model           string     `json:"model"`
	Input           []any      `json:"input"`
	Stream          bool       `json:"stream"`
	Store           bool       `json:"store"` // 必须明确发 false：不让服务端保存对话，每次都带完整历史（无状态）
	MaxOutputTokens int        `json:"max_output_tokens,omitempty"`
	Tools           []tool     `json:"tools,omitempty"`
	Reasoning       *reasoning `json:"reasoning,omitempty"`
	Include         []string   `json:"include,omitempty"`
}

type reasoning struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary,omitempty"`
}

type tool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// 下面是 input 里的各种 item。

type roleMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // system / developer 是字符串，user 是 inputPart 数组
}

type inputPart struct {
	Type     string `json:"type"` // input_text / input_image
	Text     string `json:"text,omitempty"`
	Detail   string `json:"detail,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

type outputMessage struct {
	Type    string       `json:"type"` // message
	Role    string       `json:"role"`
	Content []outputText `json:"content"`
	Status  string       `json:"status"`
	ID      string       `json:"id"`
	Phase   string       `json:"phase,omitempty"`
}

type outputText struct {
	Type        string `json:"type"` // output_text
	Text        string `json:"text"`
	Annotations []any  `json:"annotations"`
}

type functionCall struct {
	Type      string `json:"type"` // function_call
	ID        string `json:"id,omitempty"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type functionCallOutput struct {
	Type   string `json:"type"` // function_call_output
	CallID string `json:"call_id"`
	Output any    `json:"output"` // 字符串，或者带图片时的 inputPart 数组
}

// buildRequest 构造请求体（pi 的 buildParams）。
func buildRequest(model ai.Model, c ai.Context, opts ai.StreamOptions) *request {
	req := &request{
		Model:  model.ID,
		Input:  convertMessages(model, c),
		Stream: true,
		Store:  false,
	}
	if n := firstPositive(opts.MaxTokens, model.MaxTokens); n > 0 {
		req.MaxOutputTokens = max(n, minOutputTokens)
	}
	if len(c.Tools) > 0 {
		req.Tools = convertTools(c.Tools)
	}
	// 推理：开了思考时要 effort、摘要（summary: auto），并且要求返回 encrypted_content，
	// 这样 store: false 时下一轮还能把推理原样带回去（服务端不保存，只能靠我们回放）。
	// 关了思考时，pi 对推理模型明确发 effort: none（不发的话服务端会用它自己的默认强度）。
	if model.Reasoning {
		if opts.Reasoning != "" && opts.Reasoning != ai.ThinkingOff {
			req.Reasoning = &reasoning{Effort: string(opts.Reasoning), Summary: "auto"}
			req.Include = []string{"reasoning.encrypted_content"}
		} else {
			req.Reasoning = &reasoning{Effort: "none"}
		}
	}
	return req
}

// convertMessages 把历史转成 input item 列表（pi 的 convertResponsesMessages）。
func convertMessages(model ai.Model, c ai.Context) []any {
	var items []any
	// system prompt：推理模型用 developer 角色（OpenAI 推理模型的约定），其余用 system（pi 的 instructionRole）。
	if c.SystemPrompt != "" {
		role := "system"
		if model.Reasoning {
			role = "developer"
		}
		items = append(items, roleMessage{Role: role, Content: c.SystemPrompt})
	}

	msgs := limitRequestImages(ai.TransformMessages(c.Messages, model, normalizeToolCallID(model)))
	// msgIndex 只给"真的转出了 item"的消息计数（pi 在 continue 时也不加），用来生成 msg_pi_N 这样的备用 id。
	msgIndex := 0
	for _, msg := range msgs {
		switch m := msg.(type) {
		case *ai.UserMessage:
			parts := convertUserContent(m.Content)
			if len(parts) == 0 {
				continue
			}
			items = append(items, roleMessage{Role: "user", Content: parts})

		case *ai.AssistantMessage:
			out := convertAssistant(model, m, msgIndex)
			if len(out) == 0 {
				continue
			}
			items = append(items, out...)

		case *ai.ToolResultMessage:
			callID, _, _ := strings.Cut(m.ToolCallID, "|")
			items = append(items, functionCallOutput{Type: "function_call_output", CallID: callID, Output: convertToolResultOutput(m.Content)})
		}
		msgIndex++
	}
	return items
}

func convertUserContent(content []ai.Content) []inputPart {
	var parts []inputPart
	for _, c := range content {
		switch b := c.(type) {
		case ai.TextContent:
			parts = append(parts, inputPart{Type: "input_text", Text: b.Text})
		case ai.ImageContent:
			parts = append(parts, inputPart{Type: "input_image", Detail: "auto", ImageURL: "data:" + b.MimeType + ";base64," + b.Data})
		}
	}
	return parts
}

// convertAssistant 把一条 assistant 消息拆成 item：思考 → reasoning item（原样回放），文本 → message item，
// 工具调用 → function_call item。
func convertAssistant(model ai.Model, m *ai.AssistantMessage, msgIndex int) []any {
	var out []any
	sameProviderAndAPI := m.Provider == model.Provider && m.API == model.API
	differentModel := sameProviderAndAPI && m.Model != model.ID
	textBlockIndex := 0
	for _, block := range m.Content {
		switch b := block.(type) {
		case ai.ThinkingContent:
			// ThinkingSignature 里存的是整个 reasoning item 的 JSON（带 encrypted_content），原样发回。
			// 没有签名的（例如被中断时没收到 output_item.done）不发：服务端没法校验它。
			if b.ThinkingSignature != "" && json.Valid([]byte(b.ThinkingSignature)) {
				out = append(out, json.RawMessage(b.ThinkingSignature))
			}
		case ai.TextContent:
			id, phase := parseTextSignature(b.TextSignature)
			fallback := "msg_pi_" + strconv.Itoa(msgIndex)
			if textBlockIndex > 0 {
				fallback += "_" + strconv.Itoa(textBlockIndex)
			}
			textBlockIndex++
			// OpenAI 要求 id 最长 64 个字符。
			if id == "" {
				id = fallback
			} else if len(id) > 64 {
				id = "msg_" + shortHash(id)
			}
			out = append(out, outputMessage{Type: "message", Role: "assistant", Content: []outputText{{Type: "output_text", Text: b.Text, Annotations: []any{}}}, Status: "completed", ID: id, Phase: phase})
		case ai.ToolCall:
			callID, itemID, _ := strings.Cut(b.ID, "|")
			// 同一个 provider 的另一个模型产生的调用不带 item id：OpenAI 会校验 item id 和 reasoning item 的配对，
			// 换了模型就对不上。item id 也必须以 fc_ 开头，否则不发（例如 DeepSeek 的 item id 是 UUID）。
			if differentModel || !strings.HasPrefix(itemID, "fc_") {
				itemID = ""
			}
			out = append(out, functionCall{Type: "function_call", ID: itemID, CallID: callID, Name: b.Name, Arguments: compactJSON(b.Arguments)})
		}
	}
	return out
}

// convertToolResultOutput 把工具结果转成 function_call_output 的 output（pi 的 convertToolResultOutput）：
// 只有文字时是一个字符串；有图片时是 input_text + input_image 的数组。
// goPi 没有模型能力表，假定模型都能看图（pi 在模型不支持图片时写 "(see attached image)"）。
func convertToolResultOutput(content []ai.Content) any {
	var texts []string
	var images []ai.ImageContent
	for _, c := range content {
		switch b := c.(type) {
		case ai.TextContent:
			texts = append(texts, b.Text)
		case ai.ImageContent:
			images = append(images, b)
		}
	}
	text := strings.Join(texts, "\n")
	hasText := strings.TrimSpace(text) != ""
	if len(images) == 0 {
		if hasText {
			return text
		}
		return "(no tool output)"
	}
	var parts []inputPart
	if hasText {
		parts = append(parts, inputPart{Type: "input_text", Text: text})
	}
	for _, img := range images {
		parts = append(parts, inputPart{Type: "input_image", Detail: "auto", ImageURL: "data:" + img.MimeType + ";base64," + img.Data})
	}
	return parts
}

// convertTools 转换工具定义（pi 的 convertResponsesTools，不带 strict：pi 对非 OpenAI 自家的端点默认不发）。
func convertTools(tools []ai.Tool) []tool {
	out := make([]tool, len(tools))
	for i, t := range tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out[i] = tool{Type: "function", Name: t.Name, Description: t.Description, Parameters: params}
	}
	return out
}

// normalizeToolCallID 返回给 ai.TransformMessages 用的 id 改写函数：只作用于别的模型产生的工具调用
// （pi 的 normalizeToolCallId）。
//
//   - 目标不是 OpenAI 自家的 provider，或者 id 里没有 "|"：整个 id 换成合法字符（字母、数字、_、-），最长 64；
//   - 否则两段分开处理：item id 必须以 fc_ 开头，别处来的 item id 用 fc_ + 哈希代替。
//
// 和 pi 的一处差别：pi 按"来源消息的 provider/api 是否不同"决定要不要哈希 item id；goPi 的改写函数
// 拿不到来源消息，改成按"item id 是不是已经以 fc_ 开头"判断。OpenAI 自家的 item id 都以 fc_ 开头，
// 所以结果相同。
func normalizeToolCallID(model ai.Model) func(string) string {
	return func(id string) string {
		callID, itemID, ok := strings.Cut(id, "|")
		if !openAIToolCallProviders[model.Provider] || !ok {
			return normalizeIDPart(id)
		}
		var item string
		if strings.HasPrefix(itemID, "fc_") {
			item = normalizeIDPart(itemID)
		} else {
			item = "fc_" + shortHash(itemID)
			if len(item) > 64 {
				item = item[:64]
			}
		}
		if !strings.HasPrefix(item, "fc_") {
			item = normalizeIDPart("fc_" + item)
		}
		return normalizeIDPart(callID) + "|" + item
	}
}

var invalidIDChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// normalizeIDPart：非法字符换成 _，最长 64，去掉末尾的 _（pi 的 normalizeIdPart）。
func normalizeIDPart(part string) string {
	s := invalidIDChars.ReplaceAllString(part, "_")
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.TrimRight(s, "_")
}

// textSignature 是 TextContent.TextSignature 里存的内容（pi 的 TextSignatureV1）：message item 的 id 和 phase。
type textSignature struct {
	V     int    `json:"v"`
	ID    string `json:"id"`
	Phase string `json:"phase,omitempty"`
}

// encodeTextSignature 把 message item 的 id 和 phase 存进文本块的签名（pi 的 encodeTextSignatureV1）。
func encodeTextSignature(id, phase string) string {
	b, _ := json.Marshal(textSignature{V: 1, ID: id, Phase: phase})
	return string(b)
}

// parseTextSignature 取回 id 和 phase（pi 的 parseTextSignature）。旧格式的签名就是 id 本身。
func parseTextSignature(sig string) (id, phase string) {
	if sig == "" {
		return "", ""
	}
	if strings.HasPrefix(sig, "{") {
		var s textSignature
		if json.Unmarshal([]byte(sig), &s) == nil && s.V == 1 && s.ID != "" {
			if s.Phase == "commentary" || s.Phase == "final_answer" {
				return s.ID, s.Phase
			}
			return s.ID, ""
		}
	}
	return sig, ""
}

// shortHash 是一个快速、确定的字符串哈希，用来缩短太长的 id（pi 的 shortHash，逐位相同：
// 两个 32 位的乘法哈希，最后各自转成 36 进制拼起来）。JS 的 charCodeAt 按 UTF-16 码元遍历，这里也一样。
func shortHash(s string) string {
	h1, h2 := uint32(0xdeadbeef), uint32(0x41c6ce57)
	for _, ch := range utf16Units(s) {
		h1 = (h1 ^ uint32(ch)) * 2654435761
		h2 = (h2 ^ uint32(ch)) * 1597334677
	}
	h1 = ((h1 ^ (h1 >> 16)) * 2246822507) ^ ((h2 ^ (h2 >> 13)) * 3266489909)
	h2 = ((h2 ^ (h2 >> 16)) * 2246822507) ^ ((h1 ^ (h1 >> 13)) * 3266489909)
	return strconv.FormatUint(uint64(h2), 36) + strconv.FormatUint(uint64(h1), 36)
}

// utf16Units 把字符串按 UTF-16 码元展开（和 JS 字符串的下标一致）。
func utf16Units(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

// compactJSON 把工具参数压成紧凑的 JSON 字符串（pi 是 JSON.stringify(arguments)，没有多余空格）。
func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return string(raw)
	}
	return buf.String()
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}
