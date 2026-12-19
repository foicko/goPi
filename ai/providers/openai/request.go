package openai

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"gopi/ai"
	"gopi/ai/providers/internal/images"
)

const minOutputTokens = 16

var openAIToolCallProviders = map[string]bool{"openai": true, "openai-codex": true, "opencode": true}

type request struct {
	Model           string     `json:"model"`
	Input           []any      `json:"input"`
	Stream          bool       `json:"stream"`
	Store           bool       `json:"store"`
	PromptCacheKey  string     `json:"prompt_cache_key,omitempty"`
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

type roleMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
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
	Output any    `json:"output"`
}

func buildRequest(model ai.Model, c ai.Context, opts ai.StreamOptions) *request {
	req := &request{
		Model:          model.ID,
		Input:          convertMessages(model, c),
		Stream:         true,
		Store:          false,
		PromptCacheKey: opts.SessionID,
	}
	if n := firstPositive(opts.MaxTokens, model.MaxTokens); n > 0 {
		req.MaxOutputTokens = max(n, minOutputTokens)
	}
	if len(c.Tools) > 0 {
		req.Tools = convertTools(c.Tools)
	}
	if model.Reasoning {
		if opts.Reasoning != "" && opts.Reasoning != ai.ThinkingOff {
			req.Reasoning = &reasoning{Effort: string(opts.Reasoning), Summary: "auto"}
			req.Include = []string{"reasoning.encrypted_content"}
		} else if supportsReasoningNone(model.ID) {
			req.Reasoning = &reasoning{Effort: "none"}
		}
	}
	return req
}

func supportsReasoningNone(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	for _, prefix := range []string{"o1", "o3", "o4"} {
		if id == prefix || strings.HasPrefix(id, prefix+"-") {
			return false
		}
	}
	return true
}

func convertMessages(model ai.Model, c ai.Context) []any {
	var items []any
	if c.SystemPrompt != "" {
		role := "system"
		if model.Reasoning {
			role = "developer"
		}
		items = append(items, roleMessage{Role: role, Content: c.SystemPrompt})
	}

	msgs := images.Limit(ai.TransformMessages(c.Messages, model, normalizeToolCallID(model)))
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

func convertAssistant(model ai.Model, m *ai.AssistantMessage, msgIndex int) []any {
	var out []any
	sameProviderAndAPI := m.Provider == model.Provider && m.API == model.API
	differentModel := sameProviderAndAPI && m.Model != model.ID
	textBlockIndex := 0
	for _, block := range m.Content {
		switch b := block.(type) {
		case ai.ThinkingContent:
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
			if id == "" {
				id = fallback
			} else if len(id) > 64 {
				id = "msg_" + shortHash(id)
			}
			out = append(out, outputMessage{Type: "message", Role: "assistant", Content: []outputText{{Type: "output_text", Text: b.Text, Annotations: []any{}}}, Status: "completed", ID: id, Phase: phase})
		case ai.ToolCall:
			callID, itemID, _ := strings.Cut(b.ID, "|")
			if differentModel || !strings.HasPrefix(itemID, "fc_") {
				itemID = ""
			}
			out = append(out, functionCall{Type: "function_call", ID: itemID, CallID: callID, Name: b.Name, Arguments: compactJSON(b.Arguments)})
		}
	}
	return out
}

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

func normalizeIDPart(part string) string {
	s := invalidIDChars.ReplaceAllString(part, "_")
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.TrimRight(s, "_")
}

type textSignature struct {
	V     int    `json:"v"`
	ID    string `json:"id"`
	Phase string `json:"phase,omitempty"`
}

func encodeTextSignature(id, phase string) string {
	b, _ := json.Marshal(textSignature{V: 1, ID: id, Phase: phase})
	return string(b)
}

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
