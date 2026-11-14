package session

// 会话管理器：内存里的一棵条目树，加上只追加写入的 JSONL 文件。
// 对应 pi 的 packages/coding-agent/src/core/session-manager.ts 的 SessionManager 类和几个模块级函数：
//
//	Manager                ← SessionManager
//	Create / Open          ← SessionManager.create / open
//	ContinueRecent         ← SessionManager.continueRecent
//	InMemory               ← SessionManager.inMemory
//	newSession             ← newSession
//	loadEntriesFromFile    ← loadEntriesFromFile
//	(*Manager).buildIndex  ← _buildIndex
//	(*Manager).persist     ← _persist（第一条对话消息出现前不建文件）
//	(*Manager).appendEntry ← _appendEntry（写失败时回滚内存）
//	AppendMessage …        ← appendMessage / appendModelChange / appendThinkingLevelChange / appendSessionInfo
//	SessionName            ← getSessionName
//	GetBranch / Branch     ← getBranch / branch（从某个条目走到根 / 把叶子移到某个条目）
//	ResetLeaf              ← resetLeaf
//	AppendCompaction       ← appendCompaction
//	EntryMessages          ← sessionEntryToContextMessages
//	ContextEntries         ← buildContextEntries（考虑压缩：最新的压缩条目 + 保留的条目 + 之后的条目）
//	BuildSessionContext    ← buildSessionContext
//	DefaultDir             ← getDefaultSessionDirPath
//	newSessionID / generateID / ValidID ← createSessionId（uuidv7）/ generateId / assertValidSessionId
//
// 为什么是"树 + 只追加"：
//   - 只追加：每条消息结束就往文件末尾写一行，进程随时被杀掉，已经写下的都在；从不改写旧行，
//     所以不会出现写到一半的文件。代价是文件只增不减，这对对话记录正好合适。
//   - 树：每个条目记着父条目的 id。"从历史中某条消息重新开始"（分支，阶段 5）只要把叶子指针挪回去，
//     接着追加就行，旧的那条路线原样留在文件里，随时能切回去。当前的对话 = 从叶子沿 parentId 走到根的那条路径。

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
)

// Manager 管理一个会话。所有方法都可以在多个 goroutine 里调用。
type Manager struct {
	mu         sync.Mutex
	cwd        string
	dir        string // 会话文件所在的目录；内存会话为空
	file       string // 会话文件；内存会话为空
	persistent bool
	// flushed 表示文件已经建好、之前的条目都写进去了。新会话在第一条对话消息出现前只在内存里（见 persist）。
	flushed bool
	header  Header
	entries []*Entry
	byID    map[string]*Entry
	leafID  string // 树上的当前位置；空表示还没有条目
}

// Create 新建一个会话，文件放在 dir 里（pi 的 SessionManager.create）。
// 文件要等第一条用户或 assistant 消息出现时才真正创建，所以打开又关掉、什么都没说的会话不会留下空文件。
func Create(cwd, dir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{cwd: absPath(cwd), dir: dir, persistent: true}
	m.newSession()
	return m, nil
}

// InMemory 新建一个不写文件的会话（pi 的 SessionManager.inMemory）：-no-session、演示模式和测试用。
func InMemory(cwd string) *Manager {
	m := &Manager{cwd: absPath(cwd)}
	m.newSession()
	return m
}

// Open 打开一个已有的会话文件（pi 的 SessionManager.open），之后的条目接着追加到这个文件。
// 文件不存在时报错（pi 会在这个路径上新建一个会话；goPi 只从列表里打开已有的会话，不存在就是出错了）。
func Open(path string) (*Manager, error) {
	header, entries, err := loadEntriesFromFile(path)
	if err != nil {
		return nil, err
	}
	m := &Manager{cwd: header.Cwd, dir: filepath.Dir(path), file: path, persistent: true, flushed: true, header: header, entries: entries}
	m.buildIndex()
	return m, nil
}

// ContinueRecent 打开 dir 里最近修改的、属于 cwd 的会话；一个都没有时新建（pi 的 SessionManager.continueRecent，即 -c）。
func ContinueRecent(cwd, dir string) (*Manager, error) {
	if path := FindMostRecent(dir, cwd); path != "" {
		return Open(path)
	}
	return Create(cwd, dir)
}

// newSession 生成新的会话 id 和文件头，清空条目（pi 的 newSession）。
func (m *Manager) newSession() {
	now := time.Now()
	m.header = Header{Type: TypeSession, Version: CurrentVersion, ID: newSessionID(now), Timestamp: isoTime(now), Cwd: m.cwd}
	m.entries = nil
	m.byID = map[string]*Entry{}
	m.leafID = ""
	m.flushed = false
	if m.persistent {
		// 文件名以创建时间开头，按名字排序就是按时间排序；":" 和 "." 在 Windows 文件名里不合法或容易出问题，换成 "-"。
		ts := strings.NewReplacer(":", "-", ".", "-").Replace(m.header.Timestamp)
		m.file = filepath.Join(m.dir, ts+"_"+m.header.ID+".jsonl")
	}
}

// buildIndex 建 id → 条目的索引，叶子是文件里最后一个条目（pi 的 _buildIndex）。
func (m *Manager) buildIndex() {
	m.byID = make(map[string]*Entry, len(m.entries))
	m.leafID = ""
	for _, e := range m.entries {
		m.byID[e.ID] = e
		m.leafID = e.ID
	}
}

// hasConversation 报告会话里有没有用户或 assistant 消息（pi 的 _hasConversation）。
// 从第一条用户消息起就写文件（而不是等第一条回复），这样第一回合没跑完就崩溃，用户说的话也还在。
func (m *Manager) hasConversation() bool {
	for _, e := range m.entries {
		if e.Type == TypeMessage && e.Message != nil && (e.Message.Role() == ai.RoleUser || e.Message.Role() == ai.RoleAssistant) {
			return true
		}
	}
	return false
}

// persist 把一个新条目写进文件（pi 的 _persist）。
//
// 第一次写（还没 flushed）：如果还没有对话，什么都不写，条目只留在内存里；有了对话，就用 O_EXCL 新建文件，
// 把文件头和目前所有条目一次写进去（O_EXCL 保证不会覆盖一个已经存在的同名文件）。之后每次只追加一行。
func (m *Manager) persist(e *Entry) error {
	if !m.persistent {
		return nil
	}
	if !m.flushed {
		if !m.hasConversation() {
			return nil
		}
		var buf bytes.Buffer
		if err := writeLine(&buf, m.header); err != nil {
			return err
		}
		for _, x := range m.entries {
			if err := writeLine(&buf, x); err != nil {
				return err
			}
		}
		f, err := os.OpenFile(m.file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := f.Write(buf.Bytes()); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		m.flushed = true
		return nil
	}
	var buf bytes.Buffer
	if err := writeLine(&buf, e); err != nil {
		return err
	}
	f, err := os.OpenFile(m.file, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeLine 把 v 序列化成一行 JSON。
func writeLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

// appendEntry 把条目挂到当前叶子下面，叶子前移到它，再写文件（pi 的 _appendEntry）。
// 写文件失败时把内存也恢复原样：没写进文件的条目不能成为之后条目的父条目，否则文件里会出现指向不存在的父条目的行。
func (m *Manager) appendEntry(e *Entry) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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

// AppendMessage 追加一条消息（pi 的 appendMessage），返回条目 id。
func (m *Manager) AppendMessage(msg ai.Message) (string, error) {
	return m.appendEntry(&Entry{Type: TypeMessage, Message: msg})
}

// AppendModelChange 记下"从这里开始换成了这个模型"（pi 的 appendModelChange）。
func (m *Manager) AppendModelChange(provider, modelID string) (string, error) {
	return m.appendEntry(&Entry{Type: TypeModelChange, Provider: provider, ModelID: modelID})
}

// AppendThinkingLevelChange 记下思考强度的变化（pi 的 appendThinkingLevelChange）。
func (m *Manager) AppendThinkingLevelChange(level string) (string, error) {
	return m.appendEntry(&Entry{Type: TypeThinkingLevelChange, ThinkingLevel: level})
}

// AppendSessionInfo 给会话起名字（pi 的 appendSessionInfo）；空字符串表示清除名字。换行换成空格。
func (m *Manager) AppendSessionInfo(name string) (string, error) {
	name = strings.TrimSpace(regexp.MustCompile(`[\r\n]+`).ReplaceAllString(name, " "))
	return m.appendEntry(&Entry{Type: TypeSessionInfo, Name: name})
}

// AppendCompaction 追加一个压缩条目（pi 的 appendCompaction）。之后 BuildSessionContext 就从它开始：
// 摘要替换掉 firstKeptEntryID 之前的消息。
func (m *Manager) AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details *CompactionDetails, usage *ai.Usage) (string, error) {
	return m.appendEntry(&Entry{Type: TypeCompaction, Summary: summary, FirstKeptEntryID: firstKeptEntryID, TokensBefore: tokensBefore, Details: details, Usage: usage})
}

// SessionName 返回最新的 session_info 里的名字（pi 的 getSessionName）。
func (m *Manager) SessionName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.entries) - 1; i >= 0; i-- {
		if m.entries[i].Type == TypeSessionInfo {
			return strings.TrimSpace(m.entries[i].Name)
		}
	}
	return ""
}

// ID 是会话 id（文件头里的 id）。
func (m *Manager) ID() string { m.mu.Lock(); defer m.mu.Unlock(); return m.header.ID }

// Header 返回文件头。
func (m *Manager) Header() Header { m.mu.Lock(); defer m.mu.Unlock(); return m.header }

// File 是会话文件的路径；内存会话为空。注意文件可能还不存在（还没有对话）。
func (m *Manager) File() string { m.mu.Lock(); defer m.mu.Unlock(); return m.file }

// Persisted 报告会话是不是写文件的。
func (m *Manager) Persisted() bool { return m.persistent }

// Cwd 是会话的工作目录。
func (m *Manager) Cwd() string { m.mu.Lock(); defer m.mu.Unlock(); return m.cwd }

// LeafID 是当前叶子的 id；空表示还没有条目。
func (m *Manager) LeafID() string { m.mu.Lock(); defer m.mu.Unlock(); return m.leafID }

// Entry 按 id 取条目；没有时返回 nil。
func (m *Manager) Entry(id string) *Entry { m.mu.Lock(); defer m.mu.Unlock(); return m.byID[id] }

// Entries 返回全部条目（按写入顺序，不含文件头）。
func (m *Manager) Entries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.entries)
}

// GetBranch 返回从根走到 fromID 的路径（pi 的 getBranch）；fromID 为空时从当前叶子开始。
func (m *Manager) GetBranch(fromID string) []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fromID == "" {
		fromID = m.leafID
	}
	return pathTo(m.byID, fromID)
}

// Branch 把叶子移到 id（pi 的 branch）：之后追加的条目都挂在它下面，形成一条新的分支。
// 旧的那条路线还在文件里，GetBranch 从它的叶子出发还能走出来。
func (m *Manager) Branch(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID[id] == nil {
		return fmt.Errorf("Entry %s not found", id)
	}
	m.leafID = id
	return nil
}

// ResetLeaf 把叶子清空（pi 的 resetLeaf）：下一个追加的条目成为一个新的根，parentId 为 null。
// 从第一条用户消息重新开始时用它。
func (m *Manager) ResetLeaf() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leafID = ""
}

// pathTo 从 id 沿 parentId 走到根，再倒过来（pi 的 buildSessionPath）。
// 父条目不存在（文件被手工改坏了）时就停在那里，而不是报错：能恢复多少恢复多少。
func pathTo(byID map[string]*Entry, id string) []*Entry {
	var path []*Entry
	seen := map[string]bool{}
	for e := byID[id]; e != nil && !seen[e.ID]; e = byID[e.ParentID] {
		seen[e.ID] = true // 防止手工改出来的环让这里死循环
		path = append(path, e)
		if e.ParentID == "" {
			break
		}
	}
	slices.Reverse(path)
	return path
}

// ModelRef 是会话记录的模型（pi 的 SessionContext.model）。
type ModelRef struct {
	Provider string
	ModelID  string
}

// Context 是从会话恢复出来的、要交给 agent 的东西（pi 的 SessionContext）。
type Context struct {
	Messages      []ai.Message
	ThinkingLevel string    // 路径上最后一次 thinking_level_change；没有时是 "off"
	Model         *ModelRef // 路径上最后一次 model_change 或 assistant 消息的模型；没有时为 nil
}

// BuildSessionContext 从当前叶子走到根，得出发给模型的消息和当时的设置（pi 的 buildSessionContext）。
func (m *Manager) BuildSessionContext() Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return BuildSessionContext(pathTo(m.byID, m.leafID))
}

// ContextEntries 返回当前路径上真正进上下文的条目（pi 的 buildContextEntries），压缩会用它找切分点。
func (m *Manager) ContextEntries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ContextEntries(pathTo(m.byID, m.leafID))
}

// EntryMessages 返回一个条目在上下文里变成的消息（pi 的 sessionEntryToContextMessages）：
// message 条目是它的消息，compaction 条目是一条压缩摘要消息，其他条目（设置变化、名字……）没有消息。
func EntryMessages(e *Entry) []ai.Message {
	switch e.Type {
	case TypeMessage:
		if e.Message != nil { // nil：不认识的消息角色（pi 的自定义消息），不进上下文
			return []ai.Message{e.Message}
		}
	case TypeCompaction:
		ts := int64(0)
		if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
			ts = t.UnixMilli()
		}
		return []ai.Message{CompactionSummaryMessage(e.Summary, ts)}
	}
	return nil
}

// ContextEntries 从一条路径里挑出进上下文的条目（pi 的 buildContextEntries）。
//
// 路径上没有压缩条目时就是整条路径。有的话用最新的那个：先放压缩条目本身（它变成摘要消息），
// 再放它之前、从 firstKeptEntryId 开始的条目（压缩时决定原样保留的最近几轮），最后是压缩条目之后的所有条目。
// firstKeptEntryId 之前的条目还在文件里，只是不再发给模型。
func ContextEntries(path []*Entry) []*Entry {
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
	kept := false
	for _, e := range path[:ci] {
		if e.ID == c.FirstKeptEntryID {
			kept = true
		}
		// 更早的压缩条目可能落在保留的范围里，它的摘要已经被新摘要包含了，不再放进来。
		if kept && e.Type != TypeCompaction {
			out = append(out, e)
		}
	}
	return append(out, path[ci+1:]...)
}

// BuildSessionContext 把一条路径变成上下文（pi 的 buildSessionContext + getSessionContextSettings）。
//
// 设置：沿整条路径往下走，最后一次 thinking_level_change 是思考强度；模型取最后一次 model_change，
// 或者 assistant 消息上写着的模型（谁在后面听谁的）。
//
// 消息：ContextEntries 挑出的条目各自变成的消息，按顺序。出错、被中断的 assistant 消息也在里面：
// 它们是历史的一部分（界面要显示），发给模型之前 ai.TransformMessages 会把它们去掉。
func BuildSessionContext(path []*Entry) Context {
	c := Context{ThinkingLevel: string(ai.ThinkingOff)}
	for _, e := range path {
		switch e.Type {
		case TypeThinkingLevelChange:
			c.ThinkingLevel = e.ThinkingLevel
		case TypeModelChange:
			c.Model = &ModelRef{Provider: e.Provider, ModelID: e.ModelID}
		case TypeMessage:
			if a, ok := e.Message.(*ai.AssistantMessage); ok {
				c.Model = &ModelRef{Provider: a.Provider, ModelID: a.Model}
			}
		}
	}
	for _, e := range ContextEntries(path) {
		c.Messages = append(c.Messages, EntryMessages(e)...)
	}
	return c
}

// LatestCompaction 返回当前路径上最新的压缩条目；没有时返回 nil（pi 的 getLatestCompactionEntry）。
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

// loadEntriesFromFile 读会话文件（pi 的 loadEntriesFromFile）：一行一个 JSON，空行和解析不了的行跳过。
//
// 第一行必须是文件头，否则不是会话文件。最后一行没有换行符（上次写到一半进程被杀了）时，补一个换行，
// 这样下一次追加的行不会和它粘在一起。半截的那一行解析失败，被跳过，前面的都还在：这就是只追加的好处。
func loadEntriesFromFile(path string) (Header, []*Entry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Header{}, nil, err
	}
	var (
		header  Header
		entries []*Entry
		first   = true
	)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024) // 一行可能很大（工具输出、图片）
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if first {
			if json.Unmarshal(line, &header) != nil || header.Type != TypeSession || header.ID == "" {
				return Header{}, nil, fmt.Errorf("%s is not a goPi/pi session file", path)
			}
			if header.Version != CurrentVersion {
				return Header{}, nil, fmt.Errorf("%s: session version %d is not supported (want %d)", path, header.Version, CurrentVersion)
			}
			first = false
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) != nil || e.ID == "" {
			continue // 损坏的行：跳过
		}
		entries = append(entries, &e)
	}
	if err := sc.Err(); err != nil {
		return Header{}, nil, err
	}
	if first {
		return Header{}, nil, fmt.Errorf("%s is empty", path)
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		if f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			f.Write([]byte("\n"))
			f.Close()
		}
	}
	return header, entries, nil
}

// DefaultRoot 是 goPi 存放会话的根目录：<用户配置目录>/gopi/sessions（pi 是 ~/.pi/agent/sessions）。
// 和设置文件放在一起（gopi/config.DefaultPath），都在仓库外面。
func DefaultRoot() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "gopi", "sessions"), nil
}

// DefaultDir 是某个工作目录的会话放在哪里（pi 的 getDefaultSessionDirPath）：每个工作目录一个子目录，
// 名字由路径变来：去掉开头的分隔符，把 / \ : 换成 -，两头加 --。例如 C:\work\goPi → --C--work-goPi--。
func DefaultDir(root, cwd string) string {
	p := absPath(cwd)
	p = strings.TrimLeft(p, `/\`)
	p = strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(p)
	return filepath.Join(root, "--"+p+"--")
}

// absPath 把路径变成绝对路径并清理；失败时原样返回。
func absPath(p string) string {
	if p == "" {
		p, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// isoTime 格式化成 pi 用的 ISO 8601（JavaScript 的 Date.toISOString：UTC，毫秒，Z 结尾）。
func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// newSessionID 生成 UUID v7（pi 的 createSessionId 用的也是 uuidv7）：前 48 位是毫秒时间戳，后面是随机数。
// 时间在前，id 按字符串排序就大致按创建时间排序；随机部分保证同一毫秒里创建的也不会重复。
func newSessionID(now time.Time) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	ms := uint64(now.UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (40 - 8*i))
	}
	b[6] = b[6]&0x0f | 0x70 // 版本 7
	b[8] = b[8]&0x3f | 0x80 // 变体 10xx（RFC 9562）
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// generateID 生成 8 个十六进制字符的条目 id，和已有的不重复（pi 的 generateId）。
// 8 位就够了：一个会话里最多几千个条目，撞上的概率极小，撞上了就再生成一个。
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
	return newSessionID(time.Now()) // 实在撞了 100 次：退回完整的 UUID（pi 也这样）
}

// validID 是 pi 的 assertValidSessionId 用的正则：字母数字开头和结尾，中间可以有 . _ -。
var validID = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// ErrInvalidID：会话 id 含有不允许的字符。
var ErrInvalidID = errors.New("Session id must be non-empty, contain only alphanumeric characters, '-', '_', and '.', and start and end with an alphanumeric character")

// ValidID 检查会话 id 的格式（pi 的 assertValidSessionId）。id 会拼进文件名，从网址里来的 id 必须先检查，
// 否则 "../../" 之类的 id 就能读到会话目录外面的文件。
func ValidID(id string) error {
	if !validID.MatchString(id) {
		return ErrInvalidID
	}
	return nil
}
