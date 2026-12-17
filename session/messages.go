package session

import (
	"strings"

	"gopi/ai"
)

const (
	CompactionSummaryPrefix = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n"
	CompactionSummarySuffix = "\n</summary>"
)

func CompactionSummaryMessage(summary string, timestamp int64) *ai.UserMessage {
	return &ai.UserMessage{
		Content:   []ai.Content{ai.TextContent{Text: CompactionSummaryPrefix + summary + CompactionSummarySuffix}},
		Timestamp: timestamp,
	}
}

func SummaryOf(m ai.Message) (string, bool) {
	u, ok := m.(*ai.UserMessage)
	if !ok || len(u.Content) != 1 {
		return "", false
	}
	t, ok := u.Content[0].(ai.TextContent)
	if !ok || !strings.HasPrefix(t.Text, CompactionSummaryPrefix) || !strings.HasSuffix(t.Text, CompactionSummarySuffix) {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(t.Text, CompactionSummaryPrefix), CompactionSummarySuffix), true
}
