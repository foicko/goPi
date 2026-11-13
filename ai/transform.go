package ai

import "time"

// TransformMessages 在每次发请求前清洗历史，对应 pi 的 transformMessages
// （study/07-openai-provider/transform-messages.ts）。和具体协议无关，各 provider 在转换格式前调用。
//
// 第一遍，逐条消息：
//   - 判断 assistant 消息是不是"同一个模型"产生的（Provider、API、Model 都相同）；
//   - thinking：别的模型产生的一律丢弃（签名无法校验，明文发过去又会被当成可见回复）；
//     同一模型的，有签名或 redacted 的保留，没签名且为空的丢弃，没签名但有内容的保留
//     （由 provider 决定怎么发，Anthropic 降级成 text）；
//   - text：别的模型产生的去掉 TextSignature；
//   - toolCall：别的模型产生的，如果给了 normalizeID，就用它改写 id，后面的 toolResult 跟着改。
//
// 第二遍，修补工具调用的配对：
//   - StopReason 为 error / aborted 的 assistant 消息整条跳过，它里面的工具调用也一起消失；
//   - 其余"有调用、没结果"的工具调用，在下一条 assistant 或 user 消息之前（或历史末尾）
//     补一条错误结果 "No result provided"，否则下一次请求会 400。
//
// 不修改传入的消息；需要改的消息会复制一份。
func TransformMessages(msgs []Message, target Model, normalizeID func(string) string) []Message {
	idMap := map[string]string{}
	transformed := make([]Message, 0, len(msgs))

	for _, msg := range msgs {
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
	answered := map[string]bool{}
	closePending := func() {
		for _, tc := range pending {
			if !answered[tc.ID] {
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
		answered = map[string]bool{}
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
			answered[m.ToolCallID] = true
			result = append(result, m)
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
