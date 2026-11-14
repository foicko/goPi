package compaction

// 压缩和分支摘要共用的工具函数。对应 pi 的 packages/coding-agent/src/core/compaction/utils.ts：
//
//	FileOperations / NewFileOps        ← FileOperations / createFileOps
//	ExtractFileOpsFromMessage          ← extractFileOpsFromMessage
//	ComputeFileLists                   ← computeFileLists
//	FormatFileOperations               ← formatFileOperations
//	truncateForSummary                 ← truncateForSummary
//	SerializeConversation              ← serializeConversation
//	SummarizationSystemPrompt          ← SUMMARIZATION_SYSTEM_PROMPT
//
// pi 按 JavaScript 字符串的长度（UTF-16 码元）截断，goPi 按 rune 计数：中文一个字算一个，不会切开字符。

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopi/ai"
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

// ExtractFileOpsFromMessage 从 assistant 消息的工具调用里取出文件操作（pi 的 extractFileOpsFromMessage）。
// 看的是模型"想做"的调用（参数里的 path），不看结果：被拒绝的调用也记下，对"该回去看哪些文件"无害。
func ExtractFileOpsFromMessage(m ai.Message, ops *FileOperations) {
	a, ok := m.(*ai.AssistantMessage)
	if !ok {
		return
	}
	for _, tc := range a.ToolCalls() {
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(tc.Arguments, &args) != nil || args.Path == "" {
			continue
		}
		switch tc.Name {
		case "read":
			ops.Read[args.Path] = true
		case "write":
			ops.Written[args.Path] = true
		case "edit":
			ops.Edited[args.Path] = true
		}
	}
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

// truncateForSummary 保留开头 maxChars 个字符，后面换成一行说明（pi 的 truncateForSummary）。
func truncateForSummary(text string, maxChars int) string {
	r := []rune(text)
	if len(r) <= maxChars {
		return text
	}
	return fmt.Sprintf("%s\n\n[... %d more characters truncated]", string(r[:maxChars]), len(r)-maxChars)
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

// SerializeConversation 把消息写成纯文本给总结模型看（pi 的 serializeConversation）：
//
//	[User]: ……
//	[Assistant]: ……
//	[Assistant tool calls]: read(path="foo.go"); bash(command="go test")
//	[Tool result]: ……
//
// 为什么不直接把消息原样发过去：那样模型会以为这是一段要接着聊下去的对话，而不是一份要总结的材料。
// 思考块不放进来：provider 返回的思考往往只是摘要，放进来可能让总结请求比它要总结的上下文还大。
func SerializeConversation(messages []ai.Message) string {
	var parts []string
	for _, m := range messages {
		switch m := m.(type) {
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
					calls = append(calls, c.Name+"("+formatArgs(c.Arguments)+")")
				}
			}
			if hasText {
				parts = append(parts, "[Assistant]: "+textOf(m.Content, "\n"))
			}
			if len(calls) > 0 {
				parts = append(parts, "[Assistant tool calls]: "+strings.Join(calls, "; "))
			}
		case *ai.ToolResultMessage:
			if t := textOf(m.Content, ""); t != "" {
				parts = append(parts, "[Tool result]: "+truncateForSummary(t, toolResultMaxChars))
			}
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
