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
	// idMap：旧的工具调用 id → 改写后的 id。toolCall 在前、toolResult 在后，
	// 所以扫到 toolResult 时，它对应的调用一定已经登记过了。
	idMap := map[string]string{}
	transformed := make([]Message, 0, len(msgs))

	// ---- 第一遍：逐条清洗内容块 ----
	for _, msg := range downgradeUnsupportedImages(msgs, target) {
		switch m := msg.(type) {
		case *ToolResultMessage:
			if newID, ok := idMap[m.ToolCallID]; ok && newID != m.ToolCallID {
				// "复制再改"：c := *m 拷贝结构体，改 c 不影响调用方手里的原消息。
				// 历史是会话里共享的数据，原地修改会让下一轮、会话文件、UI 看到被改过的内容。
				c := *m
				c.ToolCallID = newID
				transformed = append(transformed, &c)
				continue
			}
			transformed = append(transformed, m)

		case *AssistantMessage:
			// 三个字段都相同才算"同一个模型"：只有这时签名、专有 id 才能被服务端认出来。
			// 会话中途切换模型（阶段 8）时，旧消息就会走 !sameModel 的分支。
			sameModel := m.Provider == target.Provider && m.API == target.API && m.Model == target.ID
			// 新建 content 切片而不是在 m.Content 上删改，理由同上：不动原消息。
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

	// ---- 第二遍：保证每个 tool_use 都有 tool_result ----
	// pending 是最近一条 assistant 消息里的工具调用，answered 记录其中哪些已经有了结果。
	// 遇到下一条 assistant / user 消息（或者历史结束），说明这一组调用不会再有结果了，
	// closePending 给没回答的补上错误结果。
	// 典型场景：用户在工具执行中按了中断，或者进程在执行到一半时崩溃，会话文件里只有调用没有结果。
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
			// 出错或被中断的回复可能只有半截内容（半句话、参数不完整的工具调用），
			// 发回去只会让模型困惑，整条丢掉；它的工具调用也就不需要配对了。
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

// 模型不能看图时，图片换成的占位文字（pi 原文）。
const (
	nonVisionUserImagePlaceholder = "(image omitted: model does not support images)"
	nonVisionToolImagePlaceholder = "(tool image omitted: model does not support images)"
)

// downgradeUnsupportedImages 对应 pi 的 downgradeUnsupportedImages：目标模型不能看图时，把用户消息和
// 工具结果里的图片换成一行占位文字（连续几张只留一行）。不换的话，不支持图片的端点会直接 400。
// 历史本身不改：换回能看图的模型后，图片又会照常发出去。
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

// replaceImagesWithPlaceholder 对应 pi 的 replaceImagesWithPlaceholder：每一串连续的图片换成一个占位块。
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
