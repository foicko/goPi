package coding

// AgentSession 处理用户输入的部分。对应 pi 的 agent-session.ts：
//
//	prepareUserMessage ← _preparePrompt 里"展开技能和模板"的两行（_expandSkillCommand + expandPromptTemplate），
//	                     加上 pi 在附图时做的 processImage（pi 在 TUI 粘贴图片时处理，goPi 在这里统一处理）
//	Commands           ← get_commands（rpc-mode.ts）：可用的 /模板 和 /skill:名字
//
// pi 在展开之前还会先问扩展（extension commands、input 事件）；goPi 没有扩展。

import (
	"encoding/base64"
	"strings"

	"gopi/ai"
	"gopi/protocol"
	"gopi/tools"
)

var _ protocol.CommandLister = (*AgentSession)(nil)

// prepareUserMessage 返回发给 agent 的用户消息（不修改 msg）：
//   - 第一个文字块以 /skill:名字 开头时换成技能的全文，以 /模板名 开头时换成展开后的模板；
//   - 图片缩到模型能收的大小（tools.ProcessImage，和 read 工具读图片同一套规则）；处理不了的图片换成一行说明，
//     缩放过的图片后面跟一行尺寸说明。
func (s *AgentSession) prepareUserMessage(msg *ai.UserMessage) *ai.UserMessage {
	s.mu.Lock()
	skills, templates := s.skills, s.templates
	s.mu.Unlock()
	out := *msg
	out.Content = make([]ai.Content, 0, len(msg.Content))
	expanded := false
	for _, c := range msg.Content {
		switch b := c.(type) {
		case ai.TextContent:
			if !expanded {
				expanded = true
				b.Text = ExpandPromptTemplate(expandSkillCommand(b.Text, skills), templates)
			}
			out.Content = append(out.Content, b)
		case ai.ImageContent:
			out.Content = append(out.Content, processAttachedImage(b)...)
		default:
			out.Content = append(out.Content, c)
		}
	}
	return &out
}

// processAttachedImage 处理用户贴进来的一张图片。
func processAttachedImage(img ai.ImageContent) []ai.Content {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return []ai.Content{ai.TextContent{Text: "[Image omitted: the attachment is not valid base64.]"}}
	}
	p := tools.ProcessImage(data, img.MimeType, tools.ImageResizeOptions{})
	if !p.OK {
		return []ai.Content{ai.TextContent{Text: p.Message}}
	}
	out := []ai.Content{ai.ImageContent{Data: p.Data, MimeType: p.MimeType}}
	if len(p.Hints) > 0 {
		out = append(out, ai.TextContent{Text: strings.Join(p.Hints, "\n")})
	}
	return out
}

// userMessage 用文字和图片组成一条用户消息（插话 / 追加用；prompt 的消息由运行时组好）。
func userMessage(text string, images []ai.ImageContent, ts int64) *ai.UserMessage {
	m := &ai.UserMessage{Timestamp: ts}
	if text != "" || len(images) == 0 {
		m.Content = append(m.Content, ai.TextContent{Text: text})
	}
	for _, img := range images {
		m.Content = append(m.Content, img)
	}
	return m
}

// Commands 实现 protocol.CommandLister（pi 的 get_commands）：提示词模板和技能，按这个顺序。
// 同名的模板只列第一个（展开时也只用第一个）。
func (s *AgentSession) Commands() []protocol.Command {
	s.mu.Lock()
	skills, templates := s.skills, s.templates
	s.mu.Unlock()
	out := []protocol.Command{}
	seen := map[string]bool{}
	for _, t := range templates {
		if seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		out = append(out, protocol.Command{Name: t.Name, Description: t.Description, Source: "prompt", ArgumentHint: t.ArgumentHint, Path: t.FilePath})
	}
	for _, sk := range skills {
		out = append(out, protocol.Command{Name: "skill:" + sk.Name, Description: sk.Description, Source: "skill", Path: sk.FilePath})
	}
	return out
}
