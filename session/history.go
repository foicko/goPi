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

// HistoryImage finds an image in an immutable entry. Old branch entries remain
// addressable for an image request already queued by the browser.
func (m *Manager) HistoryImage(id string, part int) (ai.ImageContent, bool) {
	m.mu.Lock()
	entry := m.byID[id]
	m.mu.Unlock()
	if entry == nil {
		return ai.ImageContent{}, false
	}
	var content []ai.Content
	switch message := entry.Message.(type) {
	case *ai.UserMessage:
		content = message.Content
	case *ai.ToolResultMessage:
		content = message.Content
	}
	if part < 0 || part >= len(content) {
		return ai.ImageContent{}, false
	}
	image, ok := content[part].(ai.ImageContent)
	return image, ok
}
