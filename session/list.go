package session

// 找会话：列出一个目录里的会话、找最近的一个、按 id 找。
// 对应 pi 的 session-manager.ts：
//
//	Info            ← SessionInfo
//	List            ← SessionManager.list（+ listSessionsFromDir、sortSessionInfos）
//	ReadInfo        ← buildSessionInfo
//	FindMostRecent  ← findMostRecentSession
//	FindByID        ← SessionManager.findById
//	readHeader      ← readSessionHeader
//
// pi 的 list 会并发读文件、报告进度（会话可能有上千个）；goPi 的会话少，按顺序读就够了。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopi/ai"
)

// Info 是会话列表里的一项（pi 的 SessionInfo）。
type Info struct {
	Path              string
	ID                string
	Cwd               string
	Name              string // session_info 起的名字；没有时为空
	Archived          bool   // session_info 里的归档状态
	ParentSessionPath string
	Created           time.Time
	Modified          time.Time // 最后一条用户或 assistant 消息的时间
	MessageCount      int
	FirstMessage      string // 第一条用户消息的文字；没有时是 "(no messages)"
}

// Title 是界面上显示的标题：起过名字用名字，否则用第一条用户消息。
func (i Info) Title() string {
	if i.Name != "" {
		return i.Name
	}
	return i.FirstMessage
}

// List 列出 dir 里的所有会话，最近修改的在前（pi 的 SessionManager.list）。目录不存在时返回空列表。
// cwd 不为空时只要工作目录是它的会话（pi 在用了自定义会话目录时才过滤；DefaultDir 本来就按 cwd 分开了）。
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

// sessionFiles 返回 dir 里的 .jsonl 文件。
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

// ReadInfo 读一个会话文件的列表信息（标题、时间、消息数）。
func ReadInfo(path string) (Info, error) {
	info, ok := buildInfo(path)
	if !ok {
		return Info{}, fmt.Errorf("%s is not a session file", path)
	}
	return info, nil
}

// buildInfo 读一个会话文件，算出列表要显示的信息（pi 的 buildSessionInfo）。不是会话文件时 ok 为 false。
func buildInfo(path string) (info Info, ok bool) {
	var summary infoSummary
	header, err := scanSessionFile(path, false, summary.add)
	if err != nil {
		return Info{}, false
	}
	return summary.finish(path, header), true
}

// Info describes an already opened file without reading it again.
func (m *Manager) Info() Info {
	m.mu.Lock()
	defer m.mu.Unlock()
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
			info.Name = strings.TrimSpace(e.Name) // 用最后一次的（包括清除）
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
			return // toolResult 不算"活动"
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

// textOf 把文字块用空格连起来（pi 的 extractTextContent）。
func textOf(content []ai.Content) string {
	var parts []string
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, " ")
}

// FindMostRecent 返回 dir 里最近修改（按文件的修改时间）、属于 cwd 的会话文件；没有时返回 ""（pi 的 findMostRecentSession）。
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

// FindByID 在 dir 里找 id 对应的会话文件；没有时返回 ""（pi 的 SessionManager.findById）。
// 文件名是 <时间>_<id>.jsonl，先按文件名筛，再读文件头确认，不用把每个文件都读一遍。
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

// readHeader 只读文件的第一行（pi 的 readSessionHeader）。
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

// samePath 比较两个路径是否指向同一个地方（pi 的 pathsEqual）。Windows 的路径不分大小写。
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
