package session

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"gopi/ai"
)

// HistoryEntry identifies a displayed message on the current branch.
type HistoryEntry struct {
	ID      string
	Message ai.Message
	source  *Entry
}

// CompactionSummary uses the stored entry type. User text can match the model's wrapper.
func (e HistoryEntry) CompactionSummary() (string, bool) {
	if e.source == nil || e.source.Type != TypeCompaction {
		return "", false
	}
	return e.source.Summary, true
}

func (e HistoryEntry) UserMessage() (*ai.UserMessage, bool) {
	if _, summary := e.CompactionSummary(); summary {
		return nil, false
	}
	u, ok := e.Message.(*ai.UserMessage)
	return u, ok
}

func (m *Manager) HistoryEntries() []HistoryEntry {
	var history []HistoryEntry
	for _, entry := range m.GetBranch("") {
		for _, message := range EntryMessages(entry) {
			history = append(history, HistoryEntry{ID: entry.ID, Message: message, source: entry})
		}
	}
	return history
}

// Verify the original line before serving lazy details from a file that may have changed.
type archivedResult struct {
	path   string
	offset int64
	size   int
	digest [32]byte
}

func (e *Entry) fullEntry() (*Entry, error) {
	ref := e.archive
	if ref == nil {
		return e, nil
	}
	f, err := os.Open(ref.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, ref.size)
	if _, err = f.ReadAt(b, ref.offset); err != nil {
		return nil, err
	}
	if sha256.Sum256(b) != ref.digest {
		return nil, fmt.Errorf("历史记录 %s 已变更，请重新打开会话", e.ID)
	}
	var full Entry
	if err = json.Unmarshal(b, &full); err != nil {
		return nil, err
	}
	return &full, nil
}

func (e HistoryEntry) FullMessage() (ai.Message, error) {
	if e.source == nil || e.source.archive == nil {
		return e.Message, nil
	}
	full, err := e.source.fullEntry()
	if err != nil {
		return nil, err
	}
	return full.Message, nil
}

func (m *Manager) archiveResults() {
	path := pathTo(m.byID, m.leafID)
	live := map[*Entry]bool{}
	for _, e := range ContextEntries(path) {
		live[e] = true
	}
	for _, e := range m.entries {
		if e.archive == nil {
			continue
		}
		if live[e] {
			e.archive = nil
			continue
		}
		msg := e.Message.(*ai.ToolResultMessage)
		msg.Content = nil
		msg.Details = nil
	}
}

func indexResult(path string, offset int64, data []byte, e *Entry) {
	if _, ok := e.Message.(*ai.ToolResultMessage); ok && len(data) >= 32<<10 {
		e.archive = &archivedResult{path, offset, len(data), sha256.Sum256(data)}
	}
}
