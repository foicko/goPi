package ai

import "time"

func TransformMessages(msgs []Message, target Model, normalizeID func(string) string) []Message {
	idMap := map[string]string{}
	transformed := make([]Message, 0, len(msgs))

	for _, msg := range downgradeUnsupportedImages(msgs, target) {
		switch m := msg.(type) {
		case *ToolResultMessage:
			if newID, ok := idMap[m.ToolCallID]; ok && newID != m.ToolCallID {
				c := *m
				c.ToolCallID = newID
				transformed = append(transformed, &c)
				continue
			}
			transformed = append(transformed, m)

		case *AssistantMessage:
			sameModel := m.Provider == target.Provider && m.API == target.API && m.Model == target.ID
			content := make([]Content, 0, len(m.Content))
			for _, block := range m.Content {
				switch b := block.(type) {
				case ThinkingContent:
					if !sameModel {
						continue
					}
					if !b.Redacted && b.ThinkingSignature == "" && isBlank(b.Thinking) {
						continue
					}
					content = append(content, b)
				case TextContent:
					if !sameModel {
						b.TextSignature = ""
					}
					content = append(content, b)
				case ToolCall:
					if !sameModel && normalizeID != nil {
						if newID := normalizeID(b.ID); newID != b.ID {
							idMap[b.ID] = newID
							b.ID = newID
						}
					}
					content = append(content, b)
				default:
					content = append(content, b)
				}
			}
			c := *m
			c.Content = content
			transformed = append(transformed, &c)

		default:
			transformed = append(transformed, msg)
		}
	}

	result := make([]Message, 0, len(transformed))
	var pending []ToolCall
	answers := map[string]*ToolResultMessage{}
	closePending := func() {
		for _, tc := range pending {
			if answer := answers[tc.ID]; answer != nil {
				result = append(result, answer)
			} else {
				result = append(result, &ToolResultMessage{
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Content:    []Content{TextContent{Text: "No result provided"}},
					IsError:    true,
					Timestamp:  time.Now().UnixMilli(),
				})
			}
		}
		pending = nil
		clear(answers)
	}

	for _, msg := range transformed {
		switch m := msg.(type) {
		case *AssistantMessage:
			closePending()
			if m.StopReason == StopReasonError || m.StopReason == StopReasonAborted {
				continue
			}
			pending = m.ToolCalls()
			result = append(result, m)
		case *ToolResultMessage:
			if answers[m.ToolCallID] == nil {
				answers[m.ToolCallID] = m
			}
		case *UserMessage:
			closePending()
			result = append(result, m)
		default:
			result = append(result, msg)
		}
	}
	closePending()
	return result
}

const (
	nonVisionUserImagePlaceholder = "(image omitted: model does not support images)"
	nonVisionToolImagePlaceholder = "(tool image omitted: model does not support images)"
)

func downgradeUnsupportedImages(msgs []Message, target Model) []Message {
	if target.SupportsImages() {
		return msgs
	}
	out := make([]Message, len(msgs))
	for i, msg := range msgs {
		switch m := msg.(type) {
		case *UserMessage:
			c := *m
			c.Content = replaceImagesWithPlaceholder(m.Content, nonVisionUserImagePlaceholder)
			out[i] = &c
		case *ToolResultMessage:
			c := *m
			c.Content = replaceImagesWithPlaceholder(m.Content, nonVisionToolImagePlaceholder)
			out[i] = &c
		default:
			out[i] = msg
		}
	}
	return out
}

func replaceImagesWithPlaceholder(content []Content, placeholder string) []Content {
	result := make([]Content, 0, len(content))
	previousWasPlaceholder := false
	for _, block := range content {
		if _, ok := block.(ImageContent); ok {
			if !previousWasPlaceholder {
				result = append(result, TextContent{Text: placeholder})
			}
			previousWasPlaceholder = true
			continue
		}
		result = append(result, block)
		t, ok := block.(TextContent)
		previousWasPlaceholder = ok && t.Text == placeholder
	}
	return result
}

func isBlank(s string) bool {
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r':
		default:
			return false
		}
	}
	return true
}
