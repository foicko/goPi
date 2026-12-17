package compaction

import (
	"fmt"
	"regexp"
	"strings"

	"gopi/ai"
	"gopi/session"
)

const sourceInstructions = `In Key Decisions, unfinished work (including Next Steps), and errors or blockers, put [msg:ID] after each concrete claim supported by an original message. Use only IDs supplied with the source messages or carried by the previous checkpoint. Cite the user for their decision, and the tool result or error message for observed failures. When read_session_message reprints evidence, cite the original ID if supplied. Keep citations with facts that remain current. Identify proposals as proposals and cite their source if available. Never invent an ID.`

var sourceCitation = regexp.MustCompile(`\[msg:([^\]\r\n]*)\]`)

type summarySources struct {
	byMessage map[ai.Message]string
	allowed   map[string]bool
}

func newSummarySources(path, prefix []*session.Entry, previous string) summarySources {
	s := summarySources{byMessage: map[ai.Message]string{}, allowed: map[string]bool{}}
	previousIDs := map[string]bool{}
	for _, match := range sourceCitation.FindAllStringSubmatch(previous, -1) {
		previousIDs[match[1]] = true
	}
	omitted := map[string]bool{}
	for _, e := range path {
		if e.OmitTargetID != "" {
			omitted[e.OmitTargetID] = true
		}
	}
	for _, e := range path {
		if previousIDs[e.ID] && e.Type == session.TypeMessage && e.Message != nil && !omitted[e.ID] && session.ValidID(e.ID) == nil {
			s.allowed[e.ID] = true
		}
	}
	for _, e := range prefix {
		if e.Type == session.TypeMessage && e.Message != nil && !omitted[e.ID] && session.ValidID(e.ID) == nil {
			s.byMessage[e.Message] = e.ID
			s.allowed[e.ID] = true
		}
	}
	return s
}

func (s summarySources) validate(summary string) string {
	return sourceCitation.ReplaceAllStringFunc(summary, func(citation string) string {
		id := citation[len("[msg:") : len(citation)-1]
		if s.allowed[id] {
			return citation
		}
		return "[source unavailable]"
	})
}

func (s summarySources) prefixIndex(messages []ai.Message) string {
	var index strings.Builder
	for _, m := range messages {
		id := s.byMessage[m]
		if id == "" {
			continue
		}
		var preview string
		switch m := m.(type) {
		case *ai.UserMessage:
			preview = textOf(m.Content, "")
		case *ai.AssistantMessage:
			preview = m.Text()
			if m.ErrorMessage != "" {
				preview = m.ErrorMessage
			} else if preview == "" {
				for _, c := range m.ToolCalls() {
					preview += c.Name + ":" + c.ID + " "
				}
			}
		case *ai.ToolResultMessage:
			preview = fmt.Sprintf("%s id=%s isError=%t", m.ToolName, m.ToolCallID, m.IsError)
		}
		chars := []rune(preview)
		fmt.Fprintf(&index, "%s %s %q\n", id, m.Role(), string(chars[:min(len(chars), 96)]))
	}
	if index.Len() == 0 {
		return ""
	}
	return "\n\nOriginal message IDs in conversation order (role and identifying excerpt):\n" + index.String()
}
