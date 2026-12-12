package session

// 会话管理器：内存里的一棵条目树，加上只追加写入的 JSONL 文件。
// 对应 pi 的 packages/coding-agent/src/core/session-manager.ts 的 SessionManager 类和几个模块级函数：
//
//	Manager                ← SessionManager
//	Create / Open          ← SessionManager.create / open
//	ContinueRecent         ← SessionManager.continueRecent
//	InMemory               ← SessionManager.inMemory
//	newSession             ← newSession
//	scanSessionFile        ← loadEntriesFromFile / buildSessionInfo
//	(*Manager).buildIndex  ← _buildIndex
//	(*Manager).persist     ← _persist（第一条对话消息出现前不建文件）
//	(*Manager).appendEntry ← _appendEntry（写失败时回滚内存）
//	AppendMessage …        ← appendMessage / appendModelChange / appendThinkingLevelChange / appendSessionInfo
//	SessionName            ← getSessionName
//	GetBranch / Branch     ← getBranch / branch（从某个条目走到根 / 把叶子移到某个条目）
//	ResetLeaf              ← resetLeaf
//	AppendCompaction       ← appendCompaction
//	OmitAttempt            ← AgentSession._omitRecoveryAttempt + appendContextEdit（只支持 replacement: null）
//	Transcript             ← （goPi 新增）界面要显示的完整路径
//	TaskDurations          ← （goPi 新增）当前路径上每个任务的用时，恢复会话时界面显示"用时"
//	Usage                  ← AgentSession.getSessionStats 里的用量合计
//	Stats                  ← AgentSession.getSessionStats 的计数部分
//	CreateBranchedSession  ← createBranchedSession（fork / clone）
//	lockSession            ← （goPi 新增）跨进程写锁，pi 没有
//	EntryMessages          ← sessionEntryToContextMessages
//	ContextEntries         ← buildContextEntries（考虑压缩：最新的压缩条目 + 保留的条目 + 之后的条目）
//	BuildSessionContext    ← buildSessionContext
//	DefaultDir             ← getDefaultSessionDirPath
//	newSessionID / generateID / ValidID ← createSessionId（uuidv7）/ generateId / assertValidSessionId
//
// 为什么是"树 + 只追加"：
//   - 只追加：每条消息结束就往文件末尾写一行，进程随时被杀掉，已经写下的都在；从不改写旧行，
//     所以异常退出最多留下不完整的尾行。代价是文件只增不减，这对对话记录正好合适。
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
	"gopi/internal/filelock"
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
	size    int64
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
func Open(path string) (*Manager, error) { return OpenForWorkspace(path, "") }

// OpenForWorkspace 在修复尾行之前核对会话归属。
func OpenForWorkspace(path, cwd string) (*Manager, error) { return openWorkspace(path, cwd, false) }

// OpenPaged 保持当前上下文完整。已压缩的历史工具结果通过 HistoryEntry.FullMessage 读取。
func OpenPaged(path, cwd string) (*Manager, error) { return openWorkspace(path, cwd, true) }

func openWorkspace(path, cwd string, paged bool) (*Manager, error) {
	if cwd != "" {
		h, ok := readHeader(path)
		if !ok || !samePath(h.Cwd, cwd) {
			return nil, fmt.Errorf("无法打开会话，文件头无效或不属于当前工作区 %s", cwd)
		}
	}
	// 读文件（以及补尾行的换行）时拿着锁，免得另一个进程正好在追加。pi 没有这把锁，见 lockSession。
	release, err := lockSession(path)
	if err != nil {
		return nil, err
	}
	defer release()
	var entries []*Entry
	header, err := scanWorkspaceFile(path, true, cwd, paged, func(e *Entry) {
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
	if paged {
		m.archiveResults()
	}
	return m, nil
}

// ContinueRecent 打开 dir 里最近修改的、属于 cwd 的会话；一个都没有时新建（pi 的 SessionManager.continueRecent，即 -c）。
func ContinueRecent(cwd, dir string) (*Manager, error) {
	if path := FindMostRecent(dir, cwd); path != "" {
		return OpenForWorkspace(path, cwd)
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
// 第一次写（还没 flushed）：如果还没有对话，什么都不写，条目只留在内存里；有了对话，先把文件头和目前所有条目
// 写进一个临时文件，再用 os.Link 发布成正式文件名（pi 用 "wx" 打开：同名文件已存在就失败；Link 同样不会覆盖，
// 而且别人永远看不到写了一半的文件）。之后每次只追加一行。
//
// 追加时拿着 lockSession 的锁，并检查文件长度还是不是我们上次写完时的长度：不是，说明另一个进程也在往
// 这个会话里写（比如同一个会话在两个 gopi 里打开），继续追加会把树弄乱，所以报错。pi 没有这项检查。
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
		return errors.New("session changed in another process; reopen it before continuing")
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return errors.Join(err, f.Truncate(m.size))
	}
	m.size += int64(buf.Len())
	return nil
}

// flushLocked 第一次建文件：文件头和目前所有条目先写进临时文件，再用 os.Link 发布成正式文件名
// （pi 的 _rewriteFile + "wx"：同名文件已存在就失败；Link 同样不会覆盖，而且别人永远看不到写了一半的文件）。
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
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), m.file); err != nil {
		return err
	}
	m.flushed = true
	m.size = int64(buf.Len())
	return nil
}

// lockSession 拿 <会话文件>.lock 上的排他锁（Windows 用 LockFileEx，Unix 用 flock，见 lock_*.go），
// 返回释放函数；锁被别的进程拿着时立刻失败，不等待。关闭文件句柄就释放了锁。
// pi 没有跨进程锁（goPi 新增）：CLAUDE.md 要求一个会话同一时刻只能被一个 agent 追加，进程内由 RPC 会话运行时保证，
// 跨进程（两个 gopi 打开同一个会话）靠这把锁和 persist 里的长度检查。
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
	return m.appendLocked(e)
}

// appendLocked 是 appendEntry 的主体，调用方已经拿着 m.mu（OmitAttempt 要在一把锁里连续追加几条）。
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

// AppendMessage 追加一条消息（pi 的 appendMessage），返回条目 id。
func (m *Manager) AppendMessage(msg ai.Message) (string, error) {
	return m.appendEntry(&Entry{Type: TypeMessage, Message: msg})
}

// AppendRunPrompt 是 goPi 对 pi 的 appendMessage 的扩展，标记一次运行的初始用户消息。
func (m *Manager) AppendRunPrompt(msg *ai.UserMessage) (string, error) {
	return m.appendEntry(&Entry{Type: TypeMessage, Message: msg, StartsRun: true})
}

// OmitAttempt 对应 pi 的 _omitRecoveryAttempt（agent-session.ts）+ appendContextEdit：
// 为失败的回复 msg 和它后面的工具结果各追加一条 context_edit 条目（replacement 为 null，即"从上下文里去掉"），
// 之后 ContextEntries 不再把它们发给模型。消息本身还在文件里（只追加，不删），界面照样能显示。
//
// 从叶子往回走：先收集路径末尾的 toolResult，遇到 msg 就连同它们一起排除；遇到别的消息说明 msg 不在末尾，什么都不做。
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
	return m.appendEntry(&Entry{Type: TypeSessionInfo, Name: name, HasName: true})
}

// AppendArchived 更新会话的归档状态（goPi 扩展，以 session_info 条目只追加写入，不影响会话名字）。
func (m *Manager) AppendArchived(archived bool) (string, error) {
	v := archived
	return m.appendEntry(&Entry{Type: TypeSessionInfo, Archived: &v})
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
		if m.entries[i].Type == TypeSessionInfo && (m.entries[i].HasName || m.entries[i].Archived == nil) {
			return strings.TrimSpace(m.entries[i].Name)
		}
	}
	return ""
}

// Archived 返回最新的 session_info 里的归档状态。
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

// Delete 安全删除一个会话文件（持跨进程锁后删除 .jsonl，释放锁后尽力清理 .lock）。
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
	if os.IsNotExist(rmErr) {
		return nil
	}
	return rmErr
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

// BranchMessage 是 goPi 对 pi 的 getBranch 的扩展，按 ID 取当前分支的原始消息。
// 已压缩的消息仍可读取，其他分支和被 context_edit 排除的消息不在读取范围内。
func (m *Manager) BranchMessage(id string) ai.Message {
	msg, _ := m.ReadBranchMessage(id)
	return msg
}

func (m *Manager) ReadBranchMessage(id string) (ai.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.byID[id]
	if target == nil || target.Type != TypeMessage {
		return nil, nil
	}
	for e, remaining := m.byID[m.leafID], len(m.byID); e != nil && remaining > 0; e, remaining = m.byID[e.ParentID], remaining-1 {
		if e.OmitTargetID == id {
			break
		}
		if e == target {
			return (HistoryEntry{Message: e.Message, source: e}).FullMessage()
		}
	}
	return nil, nil
}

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
//
// 和 pi 一样只改内存里的指针，不写文件：重新打开会话时叶子是文件里的最后一个条目，所以分支之后
// 一条消息都没发就退出，等于没分支。界面上分支之后总是接着发一条消息，这正是 pi 的用法。
func (m *Manager) Branch(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID[id] == nil {
		return fmt.Errorf("Entry %s not found", id)
	}
	// 切换到压缩前的分支时，先完整恢复即将进入上下文的记录，再提交新的叶子。
	replacements := make(map[string]*Entry)
	for _, e := range ContextEntries(pathTo(m.byID, id)) {
		if e.archive != nil {
			full, err := e.fullEntry()
			if err != nil {
				return err
			}
			replacements[e.ID] = full
		}
	}
	if len(replacements) > 0 {
		for i, e := range m.entries {
			if full := replacements[e.ID]; full != nil {
				m.entries[i] = full
				m.byID[e.ID] = full
			}
		}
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

// CreateBranchedSession 对应 pi 的 createBranchedSession：新建一个会话，里面只有从根走到 leafID 的那条路径
// （fork / clone 用）。新会话的文件头记着原会话的文件（parentSession）。
//
// 和 pi 的两处不同：
//   - pi 把自己这个 SessionManager 换成新会话；goPi 返回一个新的 Manager，原会话不动。
//   - leafID 为空表示"从第一条消息之前分叉"，得到一个只有文件头的空会话（pi 在这种情况下调用 newSession）。
//
// goPi 没有 label 条目，所以不用像 pi 那样把 label 拿掉再重新挂父条目：路径上的条目原样复制，id 和 parentId 都不变。
// 和 persist 的规则一样，路径上已经有对话时立刻写文件，否则等第一条消息。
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
	for _, e := range path {
		full, err := e.fullEntry()
		if err != nil {
			return nil, err
		}
		c := *full // 复制条目本身；里面的消息只读，可以共用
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

// Stats 对应 pi 的 getSessionStats 的计数部分：整个文件（所有分支）里各种消息的条数、工具调用数和用量合计。
// pi 还有费用和上下文占用；goPi 没有价格表，上下文占用由 coding.AgentSession 补上。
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

// Stats 统计整个会话（pi 的 getSessionStats）。用量和 Usage 一样，把压缩条目的用量也算进去。
func (m *Manager) Stats() Stats {
	total, _ := m.Usage()
	m.mu.Lock()
	defer m.mu.Unlock()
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
// 再按顺序放切分点之前固定的用户消息、从 firstKeptEntryId 开始的条目，最后是压缩之后的条目。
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

// Transcript 返回当前路径上的全部消息，包括压缩掉的和被 context_edit 排除的（给界面显示用，
// 对应 pi 的 TUI 恢复会话时显示完整历史；发给模型的是 BuildSessionContext）。
func (m *Manager) Transcript() []ai.Message {
	var messages []ai.Message
	for _, e := range m.GetBranch("") {
		messages = append(messages, EntryMessages(e)...)
	}
	return messages
}

// TaskDurations 是 goPi 新增的（pi 没有）：当前路径上每个任务用了多久，键是开始这个任务的用户消息的
// timestamp（Unix 毫秒），值是毫秒。恢复的会话没有事件，界面靠它在每个任务后面显示"用时"。
//
// 一个任务从用户消息的 timestamp（发出的时刻）开始，到它之后最后一个条目写入的时刻结束：条目在 message_end
// 时才写入（appendEntry 记下 Timestamp），所以最后一条回复的写入时间就是这个任务结束的时间。
//
// 插话和追加也是用户消息，但它们是运行中发出的，timestamp 早于上一个条目的写入时间——这样的用户消息
// 算进当前任务，不开新任务。界面上实时的用时也是按整次运行（agent_start 到 agent_settled）算的，两边一致。
func (m *Manager) TaskDurations() map[int64]int64 {
	out := map[int64]int64{}
	var start, end int64 // 当前任务的开始、目前为止的结束；start 为 0 表示还没有任务
	flush := func() {
		if start > 0 {
			out[start] = max(0, end-start) // 0：还没有回复（或时间对不上），界面不显示用时，但知道这里是新任务
		}
	}
	for _, e := range m.GetBranch("") {
		if e.Type != TypeMessage && e.Type != TypeCompaction {
			continue // 设置变化、名字这类条目不是任务的一部分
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

// Usage 对应 pi 的 getSessionStats（agent-session.ts）：整个文件（所有分支）里 assistant 消息和压缩条目的用量合计，
// 以及每次压缩各自的用量。恢复会话时随 session_loaded 返回。
func (m *Manager) Usage() (ai.Usage, []ai.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var total ai.Usage
	var compactions []ai.Usage
	for _, e := range m.entries {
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

// retainedEntries 是 ContextEntries 原来的主体（pi 的 buildContextEntries）：只考虑压缩，不考虑 context_edit。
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
		// 更早的压缩条目可能落在保留的范围里，它的摘要已经被新摘要包含了，不再放进来。
		_, isUser := e.Message.(*ai.UserMessage)
		if e.Type != TypeCompaction && (kept || (isUser && pinned[e.ID])) {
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

// scanSessionFile 验证每条记录和父链。只自动修复未换行的末尾记录，拒绝中间损坏。
func scanSessionFile(path string, repair bool, visit func(*Entry)) (Header, error) {
	return scanWorkspaceFile(path, repair, "", false, visit)
}

func scanWorkspaceFile(path string, repair bool, cwd string, paged bool, visit func(*Entry)) (Header, error) {
	file, err := os.Open(path)
	if err != nil {
		return Header{}, err
	}
	var (
		header Header
		first  = true
	)
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64*1024)
	seen := make(map[string]bool)
	var offset int64
	lineNo := 0
	pending := false
	for {
		lineNo++
		data, err := reader.ReadBytes('\n')
		offset += int64(len(data))
		if err == io.EOF && len(data) == 0 {
			break
		}
		if err != nil && err != io.EOF {
			return Header{}, err
		}
		pending = err == io.EOF // 最后一行没有换行符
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
		if err := json.Unmarshal(line, &e); err != nil || e.ID == "" || e.Type == "" || seen[e.ID] {
			return Header{}, fmt.Errorf("%s 第 %d 行损坏或 ID 重复，请从备份恢复，原文件未修改", path, lineNo)
		}
		if e.ParentID != "" && !seen[e.ParentID] {
			return Header{}, fmt.Errorf("%s 第 %d 行缺少父记录 %q，请从备份恢复，原文件未修改", path, lineNo, e.ParentID)
		}
		seen[e.ID] = true
		if paged {
			indexResult(path, offset-int64(len(data)), data, &e)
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

// 先保留中断的原始字节，再移除不完整尾行。完整记录永不截断。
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

// ValidID 检查会话 id 的格式（pi 的 assertValidSessionId）。id 会拼进文件名，使用前必须先检查，
// 否则 "../../" 之类的 id 就能读到会话目录外面的文件。
func ValidID(id string) error {
	if !validID.MatchString(id) {
		return ErrInvalidID
	}
	return nil
}
