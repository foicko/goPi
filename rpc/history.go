package rpc

import (
	"errors"
	"strings"

	"gopi/ai"
	"gopi/coding"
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
			row := map[string]any{"role": "compaction", "summary": summary}
			if n := entry.CompactionTokensBefore(); n > 0 {
				row["tokensBefore"] = n
			}
			rows = append(rows, row)
			continue
		}
		switch msg := entry.Message.(type) {
		case *ai.UserMessage:
			row := map[string]any{"role": ai.RoleUser, "timestamp": msg.Timestamp, "entryId": entry.ID}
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

func editTarget(r coding.Runtime, cmd Command) (string, []ai.ImageContent, error) {
	sm := r.Core().Session()
	id := cmd.EntryID
	if id == "" {
		if cmd.EditTimestamp <= 0 {
			return "", nil, errors.New("无法定位原消息")
		}
		for _, e := range sm.HistoryEntries() {
			if msg, ok := e.UserMessage(); ok && msg.Timestamp == cmd.EditTimestamp {
				if id != "" {
					return "", nil, errors.New("存在相同时间戳的消息，无法确定分支位置")
				}
				id = e.ID
			}
		}
	}
	target, _ := sm.BranchUser(id)
	if target == nil {
		return "", nil, errors.New("当前分支找不到原消息")
	}
	var images []ai.ImageContent
	for _, part := range target.Content {
		if img, ok := part.(ai.ImageContent); ok {
			images = append(images, img)
		}
	}
	return id, images, nil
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

type forkMessage struct {
	EntryID string `json:"entryId"`
	Text    string `json:"text"`
}

func forkMessages(r coding.Runtime) []forkMessage {
	out := []forkMessage{}
	for _, e := range r.Core().Session().HistoryEntries() {
		if u, ok := e.UserMessage(); ok {
			out = append(out, forkMessage{EntryID: e.ID, Text: textOf(u.Content)})
		}
	}
	return out
}

func historyMessages(entries []session.HistoryEntry) []ai.Message {
	out := make([]ai.Message, len(entries))
	for i, e := range entries {
		out[i] = e.Message
	}
	return out
}

func lastAssistantText(r coding.Runtime) *string {
	msgs := r.Core().Session().Transcript()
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

func (m *mode) loadedEvent(r coding.Runtime) any {
	snapshot := r.Core().Session().History()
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
