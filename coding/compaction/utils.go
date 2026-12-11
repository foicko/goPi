package compaction

// 压缩和分支摘要共用的工具函数。对应 pi 的 packages/coding-agent/src/core/compaction/utils.ts：
//
//	FileOperations / NewFileOps        ← FileOperations / createFileOps
//	collectFileOps                     ← extractFileOpsFromMessage
//	ComputeFileLists                   ← computeFileLists
//	FormatFileOperations               ← formatFileOperations
//	truncateForSummary                 ← truncateForSummary
//	serializeConversation              ← serializeConversation
//	SummarizationSystemPrompt          ← SUMMARIZATION_SYSTEM_PROMPT
//
// pi 按 JavaScript 字符串的长度（UTF-16 码元）截断，goPi 按 rune 计数：中文一个字算一个，不会切开字符。

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopi/ai"
	"gopi/session"
)

// FileOperations 记录一段对话里读过、写过、改过哪些文件（pi 的 FileOperations）。
// 摘要后面会附上这两个列表：模型压缩之后不记得细节了，至少知道该回去看哪些文件。
type FileOperations struct {
	Read, Written, Edited map[string]bool
}

// NewFileOps 创建一个空的 FileOperations（pi 的 createFileOps）。
func NewFileOps() *FileOperations {
	return &FileOperations{Read: map[string]bool{}, Written: map[string]bool{}, Edited: map[string]bool{}}
}

// collectFileOps 对应 pi 的 extractFileOpsFromMessage；goPi 用同一批工具的成功结果确认文件操作。
func collectFileOps(entries []*session.Entry) *FileOperations {
	ops := NewFileOps()
	pending := map[string]ai.ToolCall{}
	for _, entry := range entries {
		switch m := entry.Message.(type) {
		case *ai.AssistantMessage:
			clear(pending)
			for _, call := range m.ToolCalls() {
				if call.ID != "" && (call.Name == "read" || call.Name == "write" || call.Name == "edit") {
					pending[call.ID] = call
				}
			}
		case *ai.UserMessage:
			clear(pending)
		case *ai.ToolResultMessage:
			call, ok := pending[m.ToolCallID]
			delete(pending, m.ToolCallID)
			if !ok || m.IsError || call.Name != m.ToolName {
				continue
			}
			var args struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(call.Arguments, &args) != nil || args.Path == "" {
				continue
			}
			switch call.Name {
			case "read":
				ops.Read[args.Path] = true
			case "write":
				ops.Written[args.Path] = true
			case "edit":
				ops.Edited[args.Path] = true
			}
		}
	}
	return ops
}

// ComputeFileLists 得出最后的两个列表（pi 的 computeFileLists）：只读过的文件，和改过（写或编辑）的文件，都排好序。
func ComputeFileLists(ops *FileOperations) (readFiles, modifiedFiles []string) {
	modified := map[string]bool{}
	for f := range ops.Edited {
		modified[f] = true
	}
	for f := range ops.Written {
		modified[f] = true
	}
	for f := range ops.Read {
		if !modified[f] {
			readFiles = append(readFiles, f)
		}
	}
	for f := range modified {
		modifiedFiles = append(modifiedFiles, f)
	}
	slices.Sort(readFiles)
	slices.Sort(modifiedFiles)
	return readFiles, modifiedFiles
}

// FormatFileOperations 把两个列表写成摘要末尾的 XML 标签（pi 的 formatFileOperations）。
func FormatFileOperations(readFiles, modifiedFiles []string) string {
	var sections []string
	if len(readFiles) > 0 {
		sections = append(sections, "<read-files>\n"+strings.Join(readFiles, "\n")+"\n</read-files>")
	}
	if len(modifiedFiles) > 0 {
		sections = append(sections, "<modified-files>\n"+strings.Join(modifiedFiles, "\n")+"\n</modified-files>")
	}
	if len(sections) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(sections, "\n\n")
}

// toolResultMaxChars 是序列化时每个工具结果最多保留的字符数（pi 的 TOOL_RESULT_MAX_CHARS）。
// 工具结果（尤其是 read 和 bash）往往占上下文的大头，总结时不需要全文。
const toolResultMaxChars = 2000

// truncateForSummary 对应 pi 的 truncateForSummary。借鉴 dsh 的工具输出裁剪，保留首尾并标记省略的中段。
func truncateForSummary(text string, maxChars int) string {
	r := []rune(text)
	if len(r) <= maxChars {
		return text
	}
	head := maxChars / 2
	tail := maxChars - head
	return fmt.Sprintf("%s\n\n[... %d middle characters truncated]\n\n%s", string(r[:head]), len(r)-maxChars, string(r[len(r)-tail:]))
}

// textOf 把文字块用 sep 连起来（pi 的 contentText）。
func textOf(content []ai.Content, sep string) string {
	var parts []string
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, sep)
}

// SerializeConversation 对应 pi 的 serializeConversation，将历史消息转换成纯文本。
func SerializeConversation(messages []ai.Message) string {
	return serializeConversation(messages, nil)
}

// serializeConversation 是 goPi 的带来源 ID 的版本：
//
//	[User]: ……
//	[Assistant]: ……
//	[Assistant tool calls]: read(path="foo.go"); bash(command="go test")
//	[Tool result (id="...", name="...", isError=false)]: ……
//
// 为什么不直接把消息原样发过去：那样模型会以为这是一段要接着聊下去的对话，而不是一份要总结的材料。
// 思考块不放进来：provider 返回的思考往往只是摘要，放进来可能让总结请求比它要总结的上下文还大。
func serializeConversation(messages []ai.Message, sources map[ai.Message]string) string {
	var parts []string
	for _, message := range messages {
		if id := sources[message]; id != "" {
			parts = append(parts, "Original message ID: "+id)
		}
		switch m := message.(type) {
		case *ai.UserMessage:
			if t := textOf(m.Content, ""); t != "" {
				parts = append(parts, "[User]: "+t)
			}
		case *ai.AssistantMessage:
			var calls []string
			hasText := false
			for _, c := range m.Content {
				switch c := c.(type) {
				case ai.TextContent:
					hasText = true
				case ai.ToolCall:
					calls = append(calls, fmt.Sprintf("%s(%s) [id=%q]", c.Name, formatArgs(c.Arguments), c.ID))
				}
			}
			if hasText {
				parts = append(parts, "[Assistant]: "+textOf(m.Content, "\n"))
			}
			if len(calls) > 0 {
				parts = append(parts, "[Assistant tool calls]: "+strings.Join(calls, "; "))
			}
			if m.ErrorMessage != "" {
				parts = append(parts, "[Assistant error]: "+m.ErrorMessage)
			}
		case *ai.ToolResultMessage:
			t := truncateForSummary(textOf(m.Content, ""), toolResultMaxChars)
			parts = append(parts, fmt.Sprintf("[Tool result (id=%q, name=%q, isError=%t)]: %s", m.ToolCallID, m.ToolName, m.IsError, t))
		}
	}
	return strings.Join(parts, "\n\n")
}

// formatArgs 把工具参数写成 k=JSON值, …（pi 的 Object.entries(args).map(([k, v]) => `${k}=${JSON.stringify(v)}`)）。
// Go 解码 JSON 对象得到的 map 没有顺序，所以按参数在原文里出现的顺序逐个读出来。
func formatArgs(raw json.RawMessage) string {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return ""
	}
	var parts []string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			break
		}
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			break
		}
		compact, err := json.Marshal(v)
		if err != nil {
			compact = v
		}
		parts = append(parts, fmt.Sprintf("%v=%s", key, compact))
	}
	return strings.Join(parts, ", ")
}

// SummarizationSystemPrompt 是总结请求的 system prompt（pi 原文）。
const SummarizationSystemPrompt = `You are a context summarization assistant. Your task is to read a conversation between a user and an AI assistant, then produce a structured summary following the exact format specified.

Do NOT continue the conversation. Do NOT respond to any questions in the conversation. ONLY output the structured summary.`
