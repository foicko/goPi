package session

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopi/ai"
)

type Info struct {
	Path              string
	ID                string
	Cwd               string
	Name              string
	Archived          bool
	ParentSessionPath string
	Created           time.Time
	Modified          time.Time
	MessageCount      int
	FirstMessage      string
}

func (i Info) Title() string {
	if i.Name != "" {
		return i.Name
	}
	return i.FirstMessage
}

func List(dir, cwd string) ([]Info, error) {
	files, err := sessionFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, f := range files {
		info, ok := listInfo(f)
		if !ok {
			continue
		}
		if cwd != "" && !samePath(info.Cwd, cwd) {
			continue
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b Info) int { return b.Modified.Compare(a.Modified) })
	return out, nil
}

func listInfo(path string) (Info, bool) {
	if info, ok := buildInfo(path); ok {
		return info, true
	}
	// Keep a recognizable broken session accessible so Open can report its error.
	header, ok := readHeader(path)
	if !ok {
		return Info{}, false
	}
	created, _ := time.Parse(time.RFC3339Nano, header.Timestamp)
	return Info{Path: path, ID: header.ID, Cwd: header.Cwd, Created: created, Modified: created, Name: "会话文件读取失败"}, true
}

func sessionFiles(dir string) ([]string, error) {
	des, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, de := range des {
		if !de.IsDir() && strings.HasSuffix(de.Name(), ".jsonl") {
			out = append(out, filepath.Join(dir, de.Name()))
		}
	}
	return out, nil
}

func buildInfo(path string) (info Info, ok bool) {
	var summary infoSummary
	header, err := scanWorkspaceFile(path, false, "", scanList, summary.add)
	if err != nil {
		return Info{}, false
	}
	return summary.finish(path, header), true
}

// Info describes an already opened file without reading it again.
func (m *Manager) Info() Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked()
}

// PersistedInfo describes an opened session that has already been written to disk.
func (m *Manager) PersistedInfo() (Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.flushed || m.file == "" {
		return Info{}, false
	}
	return m.infoLocked(), true
}

func (m *Manager) infoLocked() Info {
	var summary infoSummary
	for _, entry := range m.entries {
		summary.add(entry)
	}
	return summary.finish(m.file, m.header)
}

type infoSummary struct {
	Info
	lastActivity int64
}

func (info *infoSummary) add(e *Entry) {
	switch e.Type {
	case TypeSessionInfo:
		if e.HasName || e.Archived == nil {
			info.Name = strings.TrimSpace(e.Name)
		}
		if e.Archived != nil {
			info.Archived = *e.Archived
		}
	case TypeMessage:
		info.MessageCount++
		if e.Message == nil {
			return
		}
		var ts int64
		var text string
		switch m := e.Message.(type) {
		case *ai.UserMessage:
			ts, text = m.Timestamp, textOf(m.Content)
			if info.FirstMessage == "" {
				info.FirstMessage = strings.TrimSpace(text)
			}
		case *ai.AssistantMessage:
			ts = m.Timestamp
		default:
			return
		}
		info.lastActivity = max(info.lastActivity, ts)
	}
}

func (info infoSummary) finish(path string, header Header) Info {
	info.Path, info.ID, info.Cwd, info.ParentSessionPath = path, header.ID, header.Cwd, header.ParentSession
	info.Created, _ = time.Parse(time.RFC3339Nano, header.Timestamp)
	switch {
	case info.lastActivity > 0:
		info.Modified = time.UnixMilli(info.lastActivity)
	case !info.Created.IsZero():
		info.Modified = info.Created
	default:
		if st, err := os.Stat(path); err == nil {
			info.Modified = st.ModTime()
		}
	}
	if info.FirstMessage == "" {
		info.FirstMessage = "(no messages)"
	}
	return info.Info
}

func textOf(content []ai.Content) string {
	var parts []string
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, " ")
}

func FindMostRecent(dir, cwd string) string {
	files, err := sessionFiles(dir)
	if err != nil {
		return ""
	}
	type cand struct {
		path  string
		mtime time.Time
	}
	var cands []cand
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			cands = append(cands, cand{f, st.ModTime()})
		}
	}
	slices.SortFunc(cands, func(a, b cand) int { return b.mtime.Compare(a.mtime) })
	for _, c := range cands {
		if h, ok := readHeader(c.path); ok && (cwd == "" || samePath(h.Cwd, cwd)) {
			return c.path
		}
	}
	return ""
}

func FindByID(dir, id string) string {
	if ValidID(id) != nil {
		return ""
	}
	files, _ := sessionFiles(dir)
	for _, f := range files {
		if !strings.HasSuffix(filepath.Base(f), "_"+id+".jsonl") {
			continue
		}
		if h, ok := readHeader(f); ok && h.ID == id {
			return f
		}
	}
	return ""
}

func readHeader(path string) (Header, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Header{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var h Header
		if json.Unmarshal([]byte(line), &h) != nil || h.Type != TypeSession || h.ID == "" {
			return Header{}, false
		}
		return h, true
	}
	return Header{}, false
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = absPath(a), absPath(b)
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}
