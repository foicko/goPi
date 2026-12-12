// 对应 pi 的 rpc-mode.ts，扩展桌面端历史分页与消息编辑。
package rpc

import (
	"errors"
	"strings"

	"gopi/ai"
	"gopi/session"
)

// 快照只持有消息引用。新事件追加时序号不变，切换会话或分支时旧请求失效。
// 读写都在 RPC 命令循环中执行。
type historySnapshot struct {
	id        uint64
	messages  []ai.Message
	entries   []session.HistoryEntry
	durations map[int64]int64
}

const historyPageSize = 48

func (h *historySnapshot) page(end int) map[string]any {
	start := max(0, end-historyPageSize)
	// 工具调用与结果必须在同一页。
	for start > 0 && start < end && h.messages[start].Role() == ai.RoleToolResult {
		start--
	}
	rows := make([]any, 0, end-start)
	durations := map[int64]int64{}
	for i := start; i < end; i++ {
		switch msg := h.messages[i].(type) {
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
		if c.Type == "history_page" && c.Before > 0 && c.Before <= len(h.messages) {
			return success(c.ID, c.Type, h.page(c.Before))
		}
		if c.Type == "history_detail" && c.Index >= 0 && c.Index < len(h.messages) {
			message := h.messages[c.Index]
			if len(h.entries) > c.Index {
				full, err := h.entries[c.Index].FullMessage()
				if err != nil {
					return fail(c.ID, c.Type, err)
				}
				message = full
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

// forkForEdit 对应 pi 的 fork，桌面端按时间戳定位，拒绝有歧义的记录。
// 只在用户点击编辑时传回原图，不把图片放进分页列表。
func (m *mode) forkForEdit(id, t string, ts int64) Response {
	h, ok := m.current().(historyReader)
	if !ok || ts <= 0 {
		return fail(id, t, errors.New("无法定位原消息"))
	}
	var entryID string
	var images []ai.ImageContent
	for _, e := range h.HistoryEntries() {
		msg, ok := e.Message.(*ai.UserMessage)
		if !ok || msg.Timestamp != ts {
			continue
		}
		if _, summary := session.SummaryOf(msg); summary {
			continue
		}
		if entryID != "" {
			return fail(id, t, errors.New("存在相同时间戳的消息，无法确定分支位置"))
		}
		entryID = e.ID
		for _, part := range msg.Content {
			if img, ok := part.(ai.ImageContent); ok {
				images = append(images, img)
			}
		}
	}
	if entryID == "" {
		return fail(id, t, errors.New("当前分支找不到原消息"))
	}
	response := m.fork(id, t, entryID, false)
	if response.Success {
		response.Data.(map[string]any)["images"] = images
	}
	return response
}

// 按任务边界汇总，翻页截断工具循环时仍包含下一页的调用。
func (h *historySnapshot) taskUsage(start int) ai.Usage {
	var total ai.Usage
	for _, message := range h.messages[start:] {
		switch m := message.(type) {
		case *ai.UserMessage:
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

// 只导出对话正文，不展开工具日志、推理内容或图片数据。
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
