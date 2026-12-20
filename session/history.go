package session

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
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

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// Verify the original line before serving lazy details from a file that may have changed.
type archivedResult struct {
	path     string
	offset   int64
	size     int
	crc32c   uint32
	estChars int
}

// ArchivedChars reports the estimated content character count for a deferred
// toolResult entry without reading its payload from disk.
func (e *Entry) ArchivedChars() (int, bool) {
	if e == nil || e.archive == nil {
		return 0, false
	}
	return e.archive.estChars, true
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
	return e.fullEntryFrom(f)
}

func (e *Entry) fullEntryFrom(f *os.File) (*Entry, error) {
	ref := e.archive
	if ref == nil {
		return e, nil
	}
	b := make([]byte, ref.size)
	if _, err := f.ReadAt(b, ref.offset); err != nil {
		return nil, err
	}
	if crc32.Checksum(b, crc32cTable) != ref.crc32c {
		return nil, fmt.Errorf("历史记录 %s 已变更，请重新打开会话", e.ID)
	}
	var full Entry
	if err := json.Unmarshal(b, &full); err != nil {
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

// hydrateEntries loads any archived entries in targets using a single open file
// handle and replaces them in the manager's entry slice and index.
func (m *Manager) hydrateEntries(targets []*Entry) (bool, error) {
	type pending struct {
		id  string
		ref *archivedResult
		src *Entry
	}
	var list []pending
	for _, e := range targets {
		if e.archive != nil {
			list = append(list, pending{id: e.ID, ref: e.archive, src: e})
		}
	}
	if len(list) == 0 {
		return false, nil
	}
	replacements := make(map[string]*Entry, len(list))
	var (
		openPath string
		file     *os.File
	)
	defer func() {
		if file != nil {
			file.Close()
		}
	}()
	for _, item := range list {
		if item.ref.path != openPath {
			if file != nil {
				file.Close()
				file = nil
			}
			f, err := os.Open(item.ref.path)
			if err != nil {
				return false, err
			}
			file = f
			openPath = item.ref.path
		}
		full, err := item.src.fullEntryFrom(file)
		if err != nil {
			return false, err
		}
		replacements[item.id] = full
	}
	for i, e := range m.entries {
		if full := replacements[e.ID]; full != nil {
			m.entries[i] = full
			m.byID[e.ID] = full
		}
	}
	return true, nil
}

// HydrateContext loads any deferred tool results on the active model context
// branch. It is called lazily before running a model turn or compaction.
func (m *Manager) HydrateContext() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hydrateEntries(ContextEntries(pathTo(m.byID, m.leafID)))
}

func indexResult(path string, offset int64, data []byte, estChars int, e *Entry) {
	if tr, ok := e.Message.(*ai.ToolResultMessage); ok && len(data) >= archiveThreshold {
		if estChars < 0 {
			estChars = 0
			for _, c := range tr.Content {
				switch c := c.(type) {
				case ai.TextContent:
					estChars += len(c.Text)
				case ai.ImageContent:
					estChars += estimatedImageChars
				}
			}
		}
		e.archive = &archivedResult{path, offset, len(data), crc32.Checksum(data, crc32cTable), estChars}
	}
}

// FullTranscript rehydrates archived tool results only on explicit full-history requests.
func (m *Manager) FullTranscript() ([]ai.Message, error) {
	path := m.GetBranch("")
	messages := make([]ai.Message, 0, len(path))
	var (
		openPath string
		file     *os.File
	)
	defer func() {
		if file != nil {
			file.Close()
		}
	}()
	for _, e := range path {
		full := e
		if e.archive != nil {
			if e.archive.path != openPath {
				if file != nil {
					file.Close()
					file = nil
				}
				f, err := os.Open(e.archive.path)
				if err != nil {
					return nil, err
				}
				file = f
				openPath = e.archive.path
			}
			var err error
			full, err = e.fullEntryFrom(file)
			if err != nil {
				return nil, err
			}
		}
		if msg := EntryMessage(full); msg != nil {
			messages = append(messages, msg)
		}
	}
	return messages, nil
}
