package coding

import (
	"encoding/base64"
	"strings"

	"gopi/ai"
	"gopi/protocol"
	"gopi/tools"
)

var _ protocol.CommandLister = (*AgentSession)(nil)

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
