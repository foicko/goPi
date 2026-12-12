// 对应 pi 的 session-manager.ts；桌面端扩展了历史工具输出按需读取。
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

func (m *Manager) HistoryEntries() []HistoryEntry {
	var history []HistoryEntry
	for _, entry := range m.GetBranch("") {
		for _, message := range EntryMessages(entry) {
			history = append(history, HistoryEntry{ID: entry.ID, Message: message, source: entry})
		}
	}
	return history
}

// archivedResult 是桌面端的内存索引，只在压缩后不再进入模型上下文的工具输出上使用。
// 文件可继续追加。按偏移读取前验证原行摘要，禁止误读被替换的会话。
type archivedResult struct {
	path   string
	offset int64
	size   int
	digest [32]byte
}

// fullEntry 只在访问原文时取回工具输出，保留快照的不可变性。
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

// FullMessage 对应 pi 的原始历史消息，文件变化会显式返回错误。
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

// 只对已压缩的历史内容卸载正文，保留工具名、调用 ID、状态等统计和展示需要的信息。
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

// indexResult 为超过 32 KiB 的工具结果建立内存索引，不写额外的磁盘缓存。
func indexResult(path string, offset int64, data []byte, e *Entry) {
	if _, ok := e.Message.(*ai.ToolResultMessage); ok && len(data) >= 32<<10 {
		e.archive = &archivedResult{path, offset, len(data), sha256.Sum256(data)}
	}
}
