package rpc

import (
	"errors"
	"fmt"
	"strings"

	"gopi/ai"
	"gopi/protocol"
	"gopi/session"
)

type historySnapshot struct {
	id        uint64
	entries   []session.HistoryEntry
	durations map[int64]int64
}

const historyPageSize = 48

func (h *historySnapshot) page(end int) map[string]any {
	start := max(0, end-historyPageSize)
	// Never split tool results from their assistant call.
	for start > 0 && start < end && h.entries[start].Message.Role() == ai.RoleToolResult {
		start--
	}
	rows := make([]any, 0, end-start)
	durations := map[int64]int64{}
	for i := start; i < end; i++ {
		entry := h.entries[i]
		if summary, ok := entry.CompactionSummary(); ok {
			rows = append(rows, map[string]any{"role": "compaction", "summary": summary})
			continue
		}
		switch msg := entry.Message.(type) {
		case *ai.UserMessage:
			row := map[string]any{"role": ai.RoleUser, "timestamp": msg.Timestamp}
			var text []ai.Content
			for _, c := range msg.Content {
				if _, ok := c.(ai.ImageContent); ok {
					row["detailIndex"] = i
					continue
				}
				text = append(text, c)
			}
			row["content"] = text
			if ms, ok := h.durations[msg.Timestamp]; ok {
				durations[msg.Timestamp] = ms
				usage := h.taskUsage(i + 1)
				row["taskTokens"] = usage.TotalTokens
				row["taskUsage"] = usage
			}
			rows = append(rows, row)
		case *ai.ToolResultMessage:
			rows = append(rows, map[string]any{"role": ai.RoleToolResult, "toolCallId": msg.ToolCallID, "isError": msg.IsError, "detailIndex": i})
		case *ai.AssistantMessage:
			copyMsg := *msg
			copyMsg.Content = append([]ai.Content(nil), msg.Content...)
			for j, c := range copyMsg.Content {
				switch v := c.(type) {
				case ai.ThinkingContent:
					v.ThinkingSignature = ""
					copyMsg.Content[j] = v
				case ai.TextContent:
					v.TextSignature = ""
					copyMsg.Content[j] = v
				}
			}
			rows = append(rows, &copyMsg)
		}
	}
	return map[string]any{"historyId": h.id, "before": start, "messages": rows, "taskDurations": durations}
}

func (m *mode) historyCommand(c Command) Response {
	h := m.history
	if h != nil && h.id == c.HistoryID {
		if c.Type == "history_page" && c.Before > 0 && c.Before <= len(h.entries) {
			return success(c.ID, c.Type, h.page(c.Before))
		}
		if c.Type == "history_detail" && c.Index >= 0 && c.Index < len(h.entries) {
			message, err := h.entries[c.Index].FullMessage()
			if err != nil {
				return fail(c.ID, c.Type, err)
			}
			switch msg := message.(type) {
			case *ai.ToolResultMessage:
				return success(c.ID, c.Type, map[string]any{"content": msg.Content})
			case *ai.UserMessage:
				var images []ai.Content
				for _, part := range msg.Content {
					if _, ok := part.(ai.ImageContent); ok {
						images = append(images, part)
					}
				}
				return success(c.ID, c.Type, map[string]any{"content": images})
			}
		}
	}
	return fail(c.ID, c.Type, errors.New("历史记录已切换或位置无效，请重新加载"))
}

func editImages(r protocol.Runner, ts int64) ([]ai.ImageContent, error) {
	h, ok := r.(historyReader)
	if !ok || ts <= 0 {
		return nil, errors.New("无法定位原消息")
	}
	var target *ai.UserMessage
	for _, e := range h.HistoryEntries() {
		msg, ok := e.UserMessage()
		if !ok || msg.Timestamp != ts {
			continue
		}
		if target != nil {
			return nil, errors.New("存在相同时间戳的消息，无法确定分支位置")
		}
		target = msg
	}
	if target == nil {
		return nil, errors.New("当前分支找不到原消息")
	}
	var images []ai.ImageContent
	for _, part := range target.Content {
		if img, ok := part.(ai.ImageContent); ok {
			images = append(images, img)
		}
	}
	return images, nil
}

func (h *historySnapshot) taskUsage(start int) ai.Usage {
	var total ai.Usage
	for _, entry := range h.entries[start:] {
		switch m := entry.Message.(type) {
		case *ai.UserMessage:
			if _, summary := entry.CompactionSummary(); summary {
				continue
			}
			if _, ok := h.durations[m.Timestamp]; ok {
				return total
			}
		case *ai.AssistantMessage:
			u := m.Usage
			n := u.TotalTokens
			if n <= 0 {
				n = u.Input + u.Output + u.CacheRead + u.CacheWrite
			}
			total.TotalTokens += max(n, 0)
			total.Input += u.Input
			total.Output += u.Output
			total.CacheRead += u.CacheRead
			total.CacheWrite += u.CacheWrite
		}
	}
	return total
}

func conversationMarkdown(messages []ai.Message) string {
	var out strings.Builder
	out.WriteString("# goPi 会话\n")
	for _, message := range messages {
		var role string
		var content []ai.Content
		switch m := message.(type) {
		case *ai.UserMessage:
			role, content = "用户", m.Content
		case *ai.AssistantMessage:
			role, content = "助手", m.Content
		default:
			continue
		}
		var body strings.Builder
		for _, part := range content {
			switch c := part.(type) {
			case ai.TextContent:
				body.WriteString(c.Text)
			case ai.ImageContent:
				body.WriteString("\n[图片已省略]\n")
			}
		}
		if text := strings.TrimSpace(body.String()); text != "" {
			out.WriteString("\n## " + role + "\n\n" + text + "\n")
		}
	}
	return out.String()
}

type historyReader interface {
	HistoryEntries() []session.HistoryEntry
}

type forkMessage struct {
	EntryID string `json:"entryId"`
	Text    string `json:"text"`
}

func forkMessages(r protocol.Runner) []forkMessage {
	out := []forkMessage{}
	h, ok := r.(historyReader)
	if !ok {
		return out
	}
	for _, e := range h.HistoryEntries() {
		if u, ok := e.UserMessage(); ok {
			out = append(out, forkMessage{EntryID: e.ID, Text: textOf(u.Content)})
		}
	}
	return out
}

func userMessageTimestamp(r protocol.Runner, entryID string) (int64, error) {
	if entryID == "" {
		return 0, errors.New("entryId is required")
	}
	if h, ok := r.(historyReader); ok {
		for _, e := range h.HistoryEntries() {
			if u, ok := e.UserMessage(); ok && e.ID == entryID {
				return u.Timestamp, nil
			}
		}
	}
	return 0, fmt.Errorf("Entry not found: %s", entryID)
}

func entriesFromMessages(messages []ai.Message) []session.HistoryEntry {
	entries := make([]session.HistoryEntry, len(messages))
	for i, msg := range messages {
		entries[i].Message = msg
	}
	return entries
}

func exportMessages(r protocol.Runner) []ai.Message {
	if reader, ok := r.(historyReader); ok {
		return historyMessages(reader.HistoryEntries())
	}
	return transcript(r)
}

func historyMessages(entries []session.HistoryEntry) []ai.Message {
	out := make([]ai.Message, len(entries))
	for i, e := range entries {
		out[i] = e.Message
	}
	return out
}

func transcript(r protocol.Runner) []ai.Message {
	if t, ok := r.(protocol.TranscriptReader); ok {
		if msgs := t.Transcript(); msgs != nil {
			return msgs
		}
	}
	return []ai.Message{}
}

func lastAssistantText(r protocol.Runner) *string {
	msgs := transcript(r)
	for i := len(msgs) - 1; i >= 0; i-- {
		a, ok := msgs[i].(*ai.AssistantMessage)
		if !ok {
			continue
		}
		if text := textOf(a.Content); text != "" {
			return &text
		}
	}
	return nil
}

// A native session supplies one snapshot. Smaller runners can expose individual capabilities.
func loadHistory(r protocol.Runner) session.History {
	if loader, ok := r.(interface{ History() session.History }); ok {
		return loader.History()
	}
	var h session.History
	if s, ok := r.(protocol.StatsReporter); ok {
		stats := s.SessionStats()
		h.SessionID, h.SessionFile = stats.SessionID, stats.SessionFile
	}
	if reporter, ok := r.(protocol.UsageReporter); ok {
		total, compactions := reporter.SessionUsage()
		h.Usage, h.CompactionUsage = &total, compactions
	}
	if timer, ok := r.(protocol.TaskTimer); ok {
		h.TaskDurations = timer.TaskDurations()
	}
	if reader, ok := r.(historyReader); ok {
		h.Entries = reader.HistoryEntries()
	} else {
		h.Entries = entriesFromMessages(transcript(r))
	}
	return h
}

func (m *mode) loadedEvent(r protocol.Runner) any {
	snapshot := loadHistory(r)
	h := m.history
	if h == nil {
		return protocol.SessionLoadedEvent{
			SessionID:       snapshot.SessionID,
			Messages:        historyMessages(snapshot.Entries),
			Usage:           snapshot.Usage,
			CompactionUsage: snapshot.CompactionUsage,
			TaskDurations:   snapshot.TaskDurations,
		}
	}
	h.id++
	h.entries, h.durations = snapshot.Entries, snapshot.TaskDurations
	page := h.page(len(h.entries))
	page["type"] = protocol.SessionLoaded
	page["sessionId"] = snapshot.SessionID
	page["sessionFile"] = snapshot.SessionFile
	page["usage"] = snapshot.Usage
	return page
}
