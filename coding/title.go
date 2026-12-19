package coding

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gopi/ai"
)

const titleSystemPrompt = "You write short titles for coding-assistant conversations. Reply with the title only: no quotes, no trailing punctuation, no explanation."

const (
	titleSourceRunes = 2000
	titleMaxRunes    = 40
)

// ClaimTitle reports whether this session should try to generate a title.
// It returns true at most once per session object.
func (s *AgentSession) ClaimTitle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.titleClaimed {
		return false
	}
	s.titleClaimed = true
	return true
}

// GenerateTitle asks the session's model for a title of the first exchange,
// in the language of the user's message, without thinking.
func (s *AgentSession) GenerateTitle(ctx context.Context) (string, error) {
	return s.GenerateTitleFor(ctx, s.agent.Model())
}

func (s *AgentSession) GenerateTitleFor(ctx context.Context, model ai.Model) (string, error) {
	var user, reply string
	for _, m := range s.agent.State().Messages {
		switch m := m.(type) {
		case *ai.UserMessage:
			if user == "" {
				user = contentText(m.Content)
			}
		case *ai.AssistantMessage:
			if user != "" && reply == "" {
				reply = contentText(m.Content)
			}
		}
		if user != "" && reply != "" {
			break
		}
	}
	if strings.TrimSpace(user) == "" {
		return "", errors.New("no user message to title")
	}
	if s.provider == nil {
		return "", errors.New("no provider")
	}
	var b strings.Builder
	b.WriteString("Write a title of at most 8 words (or 16 CJK characters) for this conversation, in the language of the user's message. Name the task, do not repeat the question.\n\n<user>\n")
	b.WriteString(clipRunes(user, titleSourceRunes))
	b.WriteString("\n</user>")
	if reply != "" {
		b.WriteString("\n\n<assistant>\n")
		b.WriteString(clipRunes(reply, titleSourceRunes/2))
		b.WriteString("\n</assistant>")
	}
	conv := ai.Context{
		SystemPrompt: titleSystemPrompt,
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: b.String()}}, Timestamp: time.Now().UnixMilli()}},
	}
	retryPolicy := ai.RetryPolicy{Enabled: true, MaxRetries: 2, BaseDelay: time.Second, MaxDelay: 4 * time.Second}
	res := ai.RetryAssistantCall(ctx, func() *ai.AssistantMessage {
		return s.provider.Stream(ctx, model, conv, ai.StreamOptions{MaxTokens: 256}).Result()
	}, retryPolicy, ai.RetryCallbacks{})
	if res == nil {
		return "", errors.New("no response")
	}
	if res.StopReason == ai.StopReasonError || res.StopReason == ai.StopReasonAborted {
		return "", errors.New(res.ErrorMessage)
	}
	title := NormalizeTitle(contentText(res.Content))
	if title == "" {
		return "", errors.New("empty title")
	}
	return title, nil
}

// NormalizeTitle keeps the first line, drops quotes and trailing punctuation
// and caps the length.
func NormalizeTitle(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "Title:"), "标题：")
	s = strings.Join(strings.Fields(s), " ")
	for prev := ""; prev != s; {
		prev = s
		s = strings.Trim(s, "\"'`“”‘’「」《》*# ")
		s = strings.TrimRight(s, ".。!！?？,，;；:：")
	}
	return clipRunes(s, titleMaxRunes)
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}

func contentText(content []ai.Content) string {
	var b strings.Builder
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
