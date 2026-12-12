package compaction

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopi/ai"
	"gopi/session"
)

type FileOperations struct {
	Read, Written, Edited map[string]bool
}

func NewFileOps() *FileOperations {
	return &FileOperations{Read: map[string]bool{}, Written: map[string]bool{}, Edited: map[string]bool{}}
}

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

const toolResultMaxChars = 2000

func truncateForSummary(text string, maxChars int) string {
	r := []rune(text)
	if len(r) <= maxChars {
		return text
	}
	head := maxChars / 2
	tail := maxChars - head
	return fmt.Sprintf("%s\n\n[... %d middle characters truncated]\n\n%s", string(r[:head]), len(r)-maxChars, string(r[len(r)-tail:]))
}

func textOf(content []ai.Content, sep string) string {
	var parts []string
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, sep)
}

func SerializeConversation(messages []ai.Message) string {
	return serializeConversation(messages, nil)
}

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

const SummarizationSystemPrompt = `You are a context summarization assistant. Your task is to read a conversation between a user and an AI assistant, then produce a structured summary following the exact format specified.

Do NOT continue the conversation. Do NOT respond to any questions in the conversation. ONLY output the structured summary.`
