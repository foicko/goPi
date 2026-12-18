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

// CompactionTokensBefore is the context size the compaction replaced, or 0.
func (e HistoryEntry) CompactionTokensBefore() int {
	if e.source == nil || e.source.Type != TypeCompaction {
		return 0
	}
	return e.source.TokensBefore
}

func (e HistoryEntry) UserMessage() (*ai.UserMessage, bool) {
	if _, summary := e.CompactionSummary(); summary {
		return nil, false
	}
	u, ok := e.Message.(*ai.UserMessage)
	return u, ok
}

// History uses the current branch for display and the entire session for token totals.
type History struct {
	SessionID, SessionFile string
	Entries                []HistoryEntry
	TaskDurations          map[int64]int64
	Usage                  *ai.Usage
	CompactionUsage        []ai.Usage
}

func (m *Manager) History() History {
	m.mu.Lock()
	h := History{SessionID: m.header.ID}
	if m.flushed {
		h.SessionFile = m.file
	}
	branch := pathTo(m.byID, m.leafID)
	total, compactions := usage(m.entries)
	h.Usage, h.CompactionUsage = &total, compactions
	m.mu.Unlock()
	h.Entries = historyEntries(branch)
	h.TaskDurations = taskDurations(branch)
	return h
}

func (m *Manager) HistoryEntries() []HistoryEntry {
	return historyEntries(m.GetBranch(""))
}

func historyEntries(path []*Entry) []HistoryEntry {
	history := make([]HistoryEntry, 0, len(path))
	for _, entry := range path {
		if message := EntryMessage(entry); message != nil {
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

// FullTranscript rehydrates archived tool results only on explicit full-history requests.
func (m *Manager) FullTranscript() ([]ai.Message, error) {
	path := m.GetBranch("")
	messages := make([]ai.Message, 0, len(path))
	for _, e := range path {
		full, err := e.fullEntry()
		if err != nil {
			return nil, err
		}
		if msg := EntryMessage(full); msg != nil {
			messages = append(messages, msg)
		}
	}
	return messages, nil
}
