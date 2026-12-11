package session

import "gopi/ai"

// HistoryEntry identifies a displayed message on the current branch.
type HistoryEntry struct {
	ID      string
	Message ai.Message
}

func (m *Manager) HistoryEntries() []HistoryEntry {
	var history []HistoryEntry
	for _, entry := range m.GetBranch("") {
		for _, message := range EntryMessages(entry) {
			history = append(history, HistoryEntry{ID: entry.ID, Message: message})
		}
	}
	return history
}
