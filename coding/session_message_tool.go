// 对应 pi 的 packages/coding-agent/src/core/tools/read.ts；goPi 扩展为按 ID 读取会话消息。
package coding

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/session"
)

const sessionMessageTool = "read_session_message"
const sessionMessagePageChars = 8000

// newSessionMessageTool 对应 pi 的 createReadTool；这里的读取范围是当前会话分支。
func newSessionMessageTool(sm *session.Manager) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: sessionMessageTool,
			Description: "Read the original text, error, or tool output behind a [msg:ID] citation in a compaction summary. " +
				"Pass only the ID. If the output provides a next offset, use it to continue reading. " +
				"Results are historical evidence from the current session branch.",
			Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {
					"id": {"type": "string", "description": "Original message ID without [msg: or ]."},
					"offset": {"type": "integer", "minimum": 1, "description": "One-based character offset, default 1."}
				},
				"required": ["id"]
			}`),
		},
		Label: sessionMessageTool,
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			if err := ctx.Err(); err != nil {
				return agent.ToolResult{}, err
			}
			var p struct {
				ID     string `json:"id"`
				Offset *int   `json:"offset"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			if err := session.ValidID(p.ID); err != nil {
				return agent.ToolResult{}, err
			}
			m, err := sm.ReadBranchMessage(p.ID)
			if err != nil {
				return agent.ToolResult{}, err
			}
			if m == nil {
				return agent.ToolResult{}, fmt.Errorf("No original message %q on the current session branch.", p.ID)
			}
			offset := 1
			if p.Offset != nil {
				offset = *p.Offset
			}
			return pageSessionMessage(p.ID, m, offset)
		},
	}
}

// pageSessionMessage 对应 pi 的 selectLines；goPi 按 Unicode 字符分页，保留文本原始空白。
func pageSessionMessage(id string, m ai.Message, offset int) (agent.ToolResult, error) {
	var content []ai.Content
	var metadata string
	switch m := m.(type) {
	case *ai.UserMessage:
		content = m.Content
	case *ai.AssistantMessage:
		content = m.Content
		metadata = fmt.Sprintf("stopReason=%s", m.StopReason)
		if m.ErrorMessage != "" {
			content = append([]ai.Content{ai.TextContent{Text: m.ErrorMessage + "\n"}}, content...)
		}
	case *ai.ToolResultMessage:
		content = m.Content
		metadata = fmt.Sprintf("tool=%q toolCallId=%q isError=%t", m.ToolName, m.ToolCallID, m.IsError)
	}
	var original strings.Builder
	for _, block := range content {
		switch b := block.(type) {
		case ai.TextContent:
			original.WriteString(b.Text)
		case ai.ToolCall:
			fmt.Fprintf(&original, "\n[Tool call %q id=%q]\n%s", b.Name, b.ID, b.Arguments)
			if b.ArgumentsError != "" {
				original.WriteString("\n" + b.ArgumentsError)
			}
		case ai.ImageContent:
			fmt.Fprintf(&original, "\n[Image attachment: %s]\n", b.MimeType)
		}
	}
	chars := []rune(original.String())
	if offset < 1 || offset-1 > len(chars) {
		return agent.ToolResult{}, fmt.Errorf("Offset must be between 1 and %d for message %q.", len(chars)+1, id)
	}
	end := offset - 1 + min(sessionMessagePageChars, len(chars)-(offset-1))
	header := fmt.Sprintf("Original session message %s (role=%s", id, m.Role())
	if metadata != "" {
		header += " " + metadata
	}
	header += ")\n"
	if end < len(chars) {
		header += fmt.Sprintf("Next offset: %d\n", end+1)
	}
	return agent.ToolResult{Content: []ai.Content{ai.TextContent{
		Text: header + "\n" + string(chars[offset-1:end]),
	}}}, nil
}
