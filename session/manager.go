package session

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gopi/ai"
	"gopi/internal/filelock"
	"gopi/internal/storage"
)

var ErrChanged = errors.New("session changed in another process; reopen it before continuing")

type Manager struct {
	mu         sync.Mutex
	cwd        string
	dir        string
	file       string
	persistent bool
	flushed    bool
	size       int64
	header     Header
	entries    []*Entry
	byID       map[string]*Entry
	leafID     string
}

func Create(cwd, dir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{cwd: absPath(cwd), dir: dir, persistent: true}
	m.newSession()
	return m, nil
}

func InMemory(cwd string) *Manager {
	m := &Manager{cwd: absPath(cwd)}
	m.newSession()
	return m
}

func Open(path string) (*Manager, error) { return OpenForWorkspace(path, "") }

func OpenForWorkspace(path, cwd string) (*Manager, error) { return openWorkspace(path, cwd, false) }

func OpenPaged(path, cwd string) (*Manager, error) { return openWorkspace(path, cwd, true) }

func openWorkspace(path, cwd string, paged bool) (*Manager, error) {
	if cwd != "" {
		h, ok := readHeader(path)
		if !ok || !samePath(h.Cwd, cwd) {
			return nil, fmt.Errorf("无法打开会话，文件头无效或不属于当前工作区 %s", cwd)
		}
	}
	release, err := lockSession(path)
	if err != nil {
		return nil, err
	}
	defer release()
	var entries []*Entry
	mode := scanFull
	if paged {
		mode = scanPaged
	}
	header, err := scanWorkspaceFile(path, true, cwd, mode, func(e *Entry) {
		entries = append(entries, e)
	})
	if err != nil {
		return nil, err
	}
	m := &Manager{cwd: header.Cwd, dir: filepath.Dir(path), file: path, persistent: true, flushed: true, header: header, entries: entries}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	m.size = st.Size()
	m.buildIndex()
	return m, nil
}

func (m *Manager) newSession() {
	now := time.Now()
	m.header = Header{Type: TypeSession, Version: CurrentVersion, ID: newSessionID(now), Timestamp: isoTime(now), Cwd: m.cwd}
	m.entries = nil
	m.byID = map[string]*Entry{}
	m.leafID = ""
	m.flushed = false
	if m.persistent {
		ts := strings.NewReplacer(":", "-", ".", "-").Replace(m.header.Timestamp)
		m.file = filepath.Join(m.dir, ts+"_"+m.header.ID+".jsonl")
	}
}

func (m *Manager) buildIndex() {
	m.byID = make(map[string]*Entry, len(m.entries))
	m.leafID = ""
	for _, e := range m.entries {
		m.byID[e.ID] = e
		m.leafID = e.ID
	}
}

func (m *Manager) hasConversation() bool {
	for _, e := range m.entries {
		if e.Type == TypeMessage && e.Message != nil && (e.Message.Role() == ai.RoleUser || e.Message.Role() == ai.RoleAssistant) {
			return true
		}
	}
	return false
}

func (m *Manager) persist(e *Entry) error {
	if !m.persistent {
		return nil
	}
	if !m.flushed {
		if !m.hasConversation() {
			return nil
		}
		return m.flushLocked()
	}
	var buf bytes.Buffer
	if err := writeLine(&buf, e); err != nil {
		return err
	}
	release, err := lockSession(m.file)
	if err != nil {
		return err
	}
	defer release()
	f, err := os.OpenFile(m.file, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if end != m.size {
		return ErrChanged
	}
	if _, err = f.Write(buf.Bytes()); err == nil {
		err = f.Sync()
	}
	if err != nil {
		return errors.Join(err, f.Truncate(m.size))
	}
	m.size += int64(buf.Len())
	return nil
}

func (m *Manager) flushLocked() error {
	var buf bytes.Buffer
	if err := writeLine(&buf, m.header); err != nil {
		return err
	}
	for _, x := range m.entries {
		if err := writeLine(&buf, x); err != nil {
			return err
		}
	}
	release, err := lockSession(m.file)
	if err != nil {
		return err
	}
	defer release()
	f, err := os.CreateTemp(m.dir, ".gopi-session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(buf.Bytes())
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), m.file); err != nil {
		return err
	}
	m.flushed = true
	m.size = int64(buf.Len())
	return nil
}

func lockSession(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Exclusive(f, false); err != nil {
		f.Close()
		return nil, fmt.Errorf("session is being written by another process: %w", err)
	}
	return func() { f.Close() }, nil
}

func writeLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

func (m *Manager) appendEntry(e *Entry) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.appendLocked(e)
}

func (m *Manager) appendLocked(e *Entry) (string, error) {
	e.ID = generateID(m.byID)
	e.ParentID = m.leafID
	e.Timestamp = isoTime(time.Now())
	prevLeaf := m.leafID
	m.entries = append(m.entries, e)
	m.byID[e.ID] = e
	m.leafID = e.ID
	if err := m.persist(e); err != nil {
		m.entries = m.entries[:len(m.entries)-1]
		delete(m.byID, e.ID)
		m.leafID = prevLeaf
		return "", fmt.Errorf("session: write %s: %w", m.file, err)
	}
	return e.ID, nil
}

func (m *Manager) AppendMessage(msg ai.Message) (string, error) {
	return m.appendEntry(&Entry{Type: TypeMessage, Message: msg})
}

func (m *Manager) AppendRunPrompt(msg *ai.UserMessage) (string, error) {
	return m.appendEntry(&Entry{Type: TypeMessage, Message: msg, StartsRun: true})
}

func (m *Manager) OmitAttempt(msg *ai.AssistantMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var results []string
	for e := m.byID[m.leafID]; e != nil; e = m.byID[e.ParentID] {
		if _, ok := e.Message.(*ai.ToolResultMessage); ok {
			results = append(results, e.ID)
		} else if e.Message == msg {
			for _, id := range append(results, e.ID) {
				if _, err := m.appendLocked(&Entry{Type: TypeContextEdit, OmitTargetID: id}); err != nil {
					return err
				}
			}
			break
		} else if e.Message != nil {
			break
		}
	}
	return nil
}

func (m *Manager) AppendModelChange(provider, modelID string) (string, error) {
	return m.appendEntry(&Entry{Type: TypeModelChange, Provider: provider, ModelID: modelID})
}

func (m *Manager) AppendThinkingLevelChange(level string) (string, error) {
	return m.appendEntry(&Entry{Type: TypeThinkingLevelChange, ThinkingLevel: level})
}

var lineBreaks = regexp.MustCompile(`[\r\n]+`)

func normalizeSessionName(name string) string {
	return strings.TrimSpace(lineBreaks.ReplaceAllString(name, " "))
}

func (m *Manager) AppendSessionInfo(name string) (string, error) {
	return m.appendEntry(&Entry{Type: TypeSessionInfo, Name: normalizeSessionName(name), HasName: true})
}

func (m *Manager) AppendArchived(archived bool) (string, error) {
	v := archived
	return m.appendEntry(&Entry{Type: TypeSessionInfo, Archived: &v})
}

// AppendSessionInfoToFile appends a rename entry to a closed session without decoding message payloads.
func AppendSessionInfoToFile(path, cwd, expectedID, name string) error {
	return appendMetaToFile(path, cwd, expectedID, &Entry{Type: TypeSessionInfo, Name: normalizeSessionName(name), HasName: true})
}

// AppendArchivedToFile appends an archive flag to a closed session without decoding message payloads.
func AppendArchivedToFile(path, cwd, expectedID string, archived bool) error {
	v := archived
	return appendMetaToFile(path, cwd, expectedID, &Entry{Type: TypeSessionInfo, Archived: &v})
}

func appendMetaToFile(path, cwd, expectedID string, entry *Entry) error {
	if cwd != "" {
		h, ok := readHeader(path)
		if !ok || !samePath(h.Cwd, cwd) {
			return fmt.Errorf("无法打开会话，文件头无效或不属于当前工作区 %s", cwd)
		}
	}
	release, err := lockSession(path)
	if err != nil {
		return err
	}
	defer release()

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 256*1024)
	var lineBuf []byte
	seen := make(map[string]bool)
	var (
		header  Header
		first   = true
		lastID  string
		offset  int64
		lineNo  int
		pending bool
	)
	for {
		lineNo++
		var data []byte
		var readErr error
		data, lineBuf, readErr = readLine(reader, lineBuf)
		offset += int64(len(data))
		if isEOF(data, readErr) {
			break
		}
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		pending = readErr == io.EOF
		line := bytes.TrimSpace(data)
		if len(line) == 0 {
			continue
		}
		if first {
			if json.Unmarshal(line, &header) != nil || header.Type != TypeSession || header.ID == "" {
				return fmt.Errorf("%s is not a goPi/pi session file", path)
			}
			if header.Version != CurrentVersion {
				return fmt.Errorf("%s: session version %d is not supported (want %d)", path, header.Version, CurrentVersion)
			}
			if cwd != "" && !samePath(header.Cwd, cwd) {
				return fmt.Errorf("会话不属于当前工作区 %s", cwd)
			}
			if expectedID != "" && header.ID != expectedID {
				return errors.New("会话文件已变化，请刷新后重试")
			}
			first = false
			continue
		}
		if pending && incompleteRecord(line) {
			if err := savePartial(path, data, offset-int64(len(data))); err != nil {
				return err
			}
			offset -= int64(len(data))
			pending = false
			break
		}
		var meta struct {
			Type     string  `json:"type"`
			ID       string  `json:"id"`
			ParentID *string `json:"parentId"`
		}
		if err := json.Unmarshal(line, &meta); err != nil || meta.ID == "" || meta.Type == "" || seen[meta.ID] {
			return fmt.Errorf("%s 第 %d 行损坏或 ID 重复，请从备份恢复，原文件未修改", path, lineNo)
		}
		if meta.ParentID != nil && *meta.ParentID != "" && !seen[*meta.ParentID] {
			return fmt.Errorf("%s 第 %d 行缺少父记录 %q，请从备份恢复，原文件未修改", path, lineNo, *meta.ParentID)
		}
		seen[meta.ID] = true
		lastID = meta.ID
	}
	if first {
		return fmt.Errorf("%s is empty", path)
	}

	entry.ID = generateIDFromSet(seen)
	entry.ParentID = lastID
	entry.Timestamp = isoTime(time.Now())
	var buf bytes.Buffer
	if pending {
		buf.WriteByte('\n')
	}
	if err := writeLine(&buf, entry); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err = f.Write(buf.Bytes()); err == nil {
		err = f.Sync()
	}
	if err != nil {
		return errors.Join(err, f.Truncate(offset))
	}
	return nil
}

func (m *Manager) AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details *CompactionDetails, usage *ai.Usage) (string, error) {
	return m.appendEntry(&Entry{Type: TypeCompaction, Summary: summary, FirstKeptEntryID: firstKeptEntryID, TokensBefore: tokensBefore, Details: details, Usage: usage})
}

func (m *Manager) SessionName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.entries) - 1; i >= 0; i-- {
		if m.entries[i].Type == TypeSessionInfo && (m.entries[i].HasName || m.entries[i].Archived == nil) {
			return strings.TrimSpace(m.entries[i].Name)
		}
	}
	return ""
}

func (m *Manager) Archived() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.entries) - 1; i >= 0; i-- {
		if m.entries[i].Type == TypeSessionInfo && m.entries[i].Archived != nil {
			return *m.entries[i].Archived
		}
	}
	return false
}

func Delete(path string) error {
	if path == "" {
		return nil
	}
	release, err := lockSession(path)
	if err != nil {
		return err
	}
	rmErr := os.Remove(path)
	release()
	_ = os.Remove(path + ".lock")
	RemoveListIndex(path)
	if os.IsNotExist(rmErr) {
		return nil
	}
	return rmErr
}

func (m *Manager) ID() string { m.mu.Lock(); defer m.mu.Unlock(); return m.header.ID }

func (m *Manager) Header() Header { m.mu.Lock(); defer m.mu.Unlock(); return m.header }

func (m *Manager) File() string { m.mu.Lock(); defer m.mu.Unlock(); return m.file }

func (m *Manager) Cwd() string { m.mu.Lock(); defer m.mu.Unlock(); return m.cwd }

func (m *Manager) LeafID() string { m.mu.Lock(); defer m.mu.Unlock(); return m.leafID }

func (m *Manager) Entry(id string) *Entry { m.mu.Lock(); defer m.mu.Unlock(); return m.byID[id] }

func (m *Manager) ReadBranchMessage(id string) (ai.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.branchMessage(id)
	if e == nil {
		return nil, nil
	}
	return (HistoryEntry{Message: e.Message, source: e}).FullMessage()
}

// BranchUser returns the original user message and its parent on the active branch.
func (m *Manager) BranchUser(id string) (*ai.UserMessage, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.branchMessage(id)
	if e == nil {
		return nil, ""
	}
	u, _ := e.Message.(*ai.UserMessage)
	return u, e.ParentID
}

func (m *Manager) branchMessage(id string) *Entry {
	target := m.byID[id]
	if target == nil || target.Type != TypeMessage {
		return nil
	}
	for e, remaining := m.byID[m.leafID], len(m.byID); e != nil && remaining > 0; e, remaining = m.byID[e.ParentID], remaining-1 {
		if e.OmitTargetID == id {
			break
		}
		if e == target {
			return e
		}
	}
	return nil
}

func (m *Manager) Entries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.entries)
}

func (m *Manager) GetBranch(fromID string) []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fromID == "" {
		fromID = m.leafID
	}
	return pathTo(m.byID, fromID)
}

func (m *Manager) Branch(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID[id] == nil {
		return fmt.Errorf("Entry %s not found", id)
	}
	if _, err := m.hydrateEntries(ContextEntries(pathTo(m.byID, id))); err != nil {
		return err
	}
	m.leafID = id
	return nil
}

func (m *Manager) ResetLeaf() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leafID = ""
}

func (m *Manager) CreateBranchedSession(leafID string) (*Manager, error) {
	m.mu.Lock()
	var path []*Entry
	if leafID != "" {
		if m.byID[leafID] == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("Entry %s not found", leafID)
		}
		path = pathTo(m.byID, leafID)
	}
	parent := ""
	if m.persistent {
		parent = m.file
	}
	n := &Manager{cwd: m.cwd, dir: m.dir, persistent: m.persistent}
	m.mu.Unlock()

	n.newSession()
	n.header.ParentSession = parent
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
		c := *full
		n.entries = append(n.entries, &c)
	}
	n.buildIndex()
	if n.persistent && n.hasConversation() {
		if err := n.flushLocked(); err != nil {
			return nil, fmt.Errorf("session: write %s: %w", n.file, err)
		}
	}
	return n, nil
}

type Stats struct {
	SessionFile       string   `json:"sessionFile,omitempty"`
	SessionID         string   `json:"sessionId"`
	UserMessages      int      `json:"userMessages"`
	AssistantMessages int      `json:"assistantMessages"`
	ToolCalls         int      `json:"toolCalls"`
	ToolResults       int      `json:"toolResults"`
	TotalMessages     int      `json:"totalMessages"`
	Tokens            ai.Usage `json:"tokens"`
}

func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statsLocked()
}

// StatsWithBranch keeps file totals and the active branch at the same revision.
func (m *Manager) StatsWithBranch() (Stats, []*Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statsLocked(), pathTo(m.byID, m.leafID)
}

func (m *Manager) statsLocked() Stats {
	total, _ := usage(m.entries)
	st := Stats{SessionID: m.header.ID, Tokens: total}
	if m.flushed {
		st.SessionFile = m.file
	}
	for _, e := range m.entries {
		if e.Type != TypeMessage || e.Message == nil {
			continue
		}
		st.TotalMessages++
		switch msg := e.Message.(type) {
		case *ai.UserMessage:
			st.UserMessages++
		case *ai.ToolResultMessage:
			st.ToolResults++
		case *ai.AssistantMessage:
			st.AssistantMessages++
			st.ToolCalls += len(msg.ToolCalls())
		}
	}
	return st
}

func pathTo(byID map[string]*Entry, id string) []*Entry {
	var path []*Entry
	seen := map[string]bool{}
	for e := byID[id]; e != nil && !seen[e.ID]; e = byID[e.ParentID] {
		seen[e.ID] = true
		path = append(path, e)
		if e.ParentID == "" {
			break
		}
	}
	slices.Reverse(path)
	return path
}

type ModelRef struct {
	Provider string
	ModelID  string
}

type Context struct {
	Messages      []ai.Message
	ThinkingLevel string
	Model         *ModelRef
}

func (m *Manager) BuildSessionContext() Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return BuildSessionContext(pathTo(m.byID, m.leafID))
}

func (m *Manager) ContextEntries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ContextEntries(pathTo(m.byID, m.leafID))
}

func (e *Entry) HasMessage() bool {
	return e.Type == TypeCompaction || (e.Type == TypeMessage && e.Message != nil)
}

func EntryMessage(e *Entry) ai.Message {
	switch e.Type {
	case TypeMessage:
		return e.Message
	case TypeCompaction:
		ts := int64(0)
		if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
			ts = t.UnixMilli()
		}
		return CompactionSummaryMessage(e.Summary, ts)
	}
	return nil
}

func ContextEntries(path []*Entry) []*Entry {
	entries := retainedEntries(path)
	omitted := map[string]bool{}
	for _, e := range path {
		if e.OmitTargetID != "" {
			omitted[e.OmitTargetID] = true
		}
	}
	if len(omitted) == 0 {
		return entries
	}
	return slices.DeleteFunc(slices.Clone(entries), func(e *Entry) bool { return omitted[e.ID] })
}

func (m *Manager) Transcript() []ai.Message {
	var messages []ai.Message
	for _, e := range m.GetBranch("") {
		if msg := EntryMessage(e); msg != nil {
			messages = append(messages, msg)
		}
	}
	return messages
}

func (m *Manager) TaskDurations() map[int64]int64 {
	return taskDurations(m.GetBranch(""))
}

func taskDurations(path []*Entry) map[int64]int64 {
	out := map[int64]int64{}
	var start, end int64
	flush := func() {
		if start > 0 {
			out[start] = max(0, end-start)
		}
	}
	for _, e := range path {
		if e.Type != TypeMessage && e.Type != TypeCompaction {
			continue
		}
		written := int64(0)
		if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
			written = t.UnixMilli()
		}
		if u, ok := e.Message.(*ai.UserMessage); ok && (start == 0 || u.Timestamp >= end) {
			flush()
			start, end = u.Timestamp, 0
			continue
		}
		if start > 0 && written > end {
			end = written
		}
	}
	flush()
	return out
}

func usage(entries []*Entry) (ai.Usage, []ai.Usage) {
	var total ai.Usage
	var compactions []ai.Usage
	for _, e := range entries {
		u := e.Usage
		if a, ok := e.Message.(*ai.AssistantMessage); ok {
			u = &a.Usage
		}
		if u != nil {
			if e.Type == TypeCompaction {
				compactions = append(compactions, *u)
			}
			total.Input += u.Input
			total.Output += u.Output
			total.CacheRead += u.CacheRead
			total.CacheWrite += u.CacheWrite
		}
	}
	total.TotalTokens = total.Input + total.Output + total.CacheRead + total.CacheWrite
	return total, compactions
}

func retainedEntries(path []*Entry) []*Entry {
	ci := -1
	for i, e := range path {
		if e.Type == TypeCompaction {
			ci = i
		}
	}
	if ci < 0 {
		return path
	}
	c := path[ci]
	out := []*Entry{c}
	pinned := map[string]bool{}
	if c.Details != nil {
		for _, id := range c.Details.RetainedUserIDs {
			pinned[id] = true
		}
	}
	kept := false
	for _, e := range path[:ci] {
		if e.ID == c.FirstKeptEntryID {
			kept = true
		}
		_, isUser := e.Message.(*ai.UserMessage)
		if e.Type != TypeCompaction && (kept || (isUser && pinned[e.ID])) {
			out = append(out, e)
		}
	}
	return append(out, path[ci+1:]...)
}

func (m *Manager) RecordedModel() (*ModelRef, string) {
	return recordedModel(m.GetBranch(""))
}

func recordedModel(path []*Entry) (*ModelRef, string) {
	var model *ModelRef
	level := string(ai.ThinkingOff)
	foundLevel := false
	for i := len(path) - 1; i >= 0 && (model == nil || !foundLevel); i-- {
		e := path[i]
		switch e.Type {
		case TypeThinkingLevelChange:
			if !foundLevel {
				level = e.ThinkingLevel
				foundLevel = true
			}
		case TypeModelChange:
			if model == nil {
				model = &ModelRef{Provider: e.Provider, ModelID: e.ModelID}
			}
		case TypeMessage:
			if a, ok := e.Message.(*ai.AssistantMessage); ok && model == nil {
				model = &ModelRef{Provider: a.Provider, ModelID: a.Model}
			}
		}
	}
	return model, level
}

func BuildSessionContext(path []*Entry) Context {
	var c Context
	c.Model, c.ThinkingLevel = recordedModel(path)
	for _, e := range ContextEntries(path) {
		if msg := EntryMessage(e); msg != nil {
			c.Messages = append(c.Messages, msg)
		}
	}
	return c
}

func (m *Manager) LatestCompaction() *Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	path := pathTo(m.byID, m.leafID)
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Type == TypeCompaction {
			return path[i]
		}
	}
	return nil
}

type scanMode uint8

const (
	scanFull scanMode = iota
	scanPaged
	scanList
)

func scanSessionFile(path string, repair bool, visit func(*Entry)) (Header, error) {
	return scanWorkspaceFile(path, repair, "", scanFull, visit)
}

func scanWorkspaceFile(path string, repair bool, cwd string, mode scanMode, visit func(*Entry)) (Header, error) {
	file, err := os.Open(path)
	if err != nil {
		return Header{}, err
	}
	var (
		header Header
		first  = true
	)
	defer file.Close()
	reader := bufio.NewReaderSize(file, 256*1024)
	var lineBuf []byte
	seen := make(map[string]bool)
	var offset int64
	lineNo := 0
	pending := false
	for {
		lineNo++
		var data []byte
		data, lineBuf, err = readLine(reader, lineBuf)
		offset += int64(len(data))
		if isEOF(data, err) {
			break
		}
		if err != nil && err != io.EOF {
			return Header{}, err
		}
		pending = err == io.EOF
		line := bytes.TrimSpace(data)
		if len(line) == 0 {
			continue
		}
		if first {
			if json.Unmarshal(line, &header) != nil || header.Type != TypeSession || header.ID == "" {
				return Header{}, fmt.Errorf("%s is not a goPi/pi session file", path)
			}
			if header.Version != CurrentVersion {
				return Header{}, fmt.Errorf("%s: session version %d is not supported (want %d)", path, header.Version, CurrentVersion)
			}
			if cwd != "" && !samePath(header.Cwd, cwd) {
				return Header{}, fmt.Errorf("会话不属于当前工作区 %s", cwd)
			}
			first = false
			continue
		}
		var e Entry
		if pending && incompleteRecord(line) {
			if repair {
				if err := savePartial(path, data, offset-int64(len(data))); err != nil {
					return Header{}, err
				}
			}
			pending = false
			break
		}
		fastDecoded := false
		estChars := -1
		if mode != scanFull && len(line) >= archiveThreshold {
			if stub, chars, ok := decodePagedToolResult(line); ok {
				e = stub
				estChars = chars
				fastDecoded = true
			}
		}
		if !fastDecoded {
			if err := json.Unmarshal(line, &e); err != nil {
				return Header{}, fmt.Errorf("%s 第 %d 行损坏或 ID 重复，请从备份恢复，原文件未修改", path, lineNo)
			}
		}
		if e.ID == "" || e.Type == "" || seen[e.ID] {
			return Header{}, fmt.Errorf("%s 第 %d 行损坏或 ID 重复，请从备份恢复，原文件未修改", path, lineNo)
		}
		if e.ParentID != "" && !seen[e.ParentID] {
			return Header{}, fmt.Errorf("%s 第 %d 行缺少父记录 %q，请从备份恢复，原文件未修改", path, lineNo, e.ParentID)
		}
		seen[e.ID] = true
		if mode == scanPaged {
			indexResult(path, offset-int64(len(data)), data, estChars, &e)
			if e.archive != nil && !fastDecoded {
				msg := e.Message.(*ai.ToolResultMessage)
				msg.Content = nil
				msg.Details = nil
			}
		}
		visit(&e)
	}
	if first {
		return Header{}, fmt.Errorf("%s is empty", path)
	}
	if repair && pending {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return Header{}, err
		}
		_, writeErr := f.Write([]byte("\n"))
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return Header{}, err
		}
	}
	return header, nil
}

func incompleteRecord(line []byte) bool {
	if len(line) == 0 || line[0] != '{' {
		return false
	}
	err := json.NewDecoder(bytes.NewReader(line)).Decode(new(json.RawMessage))
	return errors.Is(err, io.ErrUnexpectedEOF)
}

func savePartial(path string, data []byte, offset int64) error {
	backup, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".partial-*")
	if err != nil {
		return err
	}
	_, err = backup.Write(data)
	if err = errors.Join(err, backup.Sync(), backup.Close()); err != nil {
		return err
	}
	return os.Truncate(path, offset)
}

func DefaultRoot() (string, error) {
	base, err := storage.Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "sessions"), nil
}

func DefaultDir(root, cwd string) string {
	p := absPath(cwd)
	p = strings.TrimLeft(p, `/\`)
	p = strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(p)
	return filepath.Join(root, "--"+p+"--")
}

func absPath(p string) string {
	if p == "" {
		p, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func newSessionID(now time.Time) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	ms := uint64(now.UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (40 - 8*i))
	}
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func generateID(byID map[string]*Entry) string {
	for i := 0; i < 100; i++ {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			panic(err)
		}
		if id := hex.EncodeToString(b[:]); byID[id] == nil {
			return id
		}
	}
	return newSessionID(time.Now())
}

func generateIDFromSet(seen map[string]bool) string {
	for i := 0; i < 100; i++ {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			panic(err)
		}
		if id := hex.EncodeToString(b[:]); !seen[id] {
			return id
		}
	}
	return newSessionID(time.Now())
}

var validID = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)

var ErrInvalidID = errors.New("Session id must be non-empty, contain only alphanumeric characters, '-', '_', and '.', and start and end with an alphanumeric character")

func ValidID(id string) error {
	if !validID.MatchString(id) {
		return ErrInvalidID
	}
	return nil
}
