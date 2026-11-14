package session

// 会话文件里的一行：文件头（SessionHeader）或者一个条目（SessionEntry）。
// 对应 pi 的 packages/coding-agent/src/core/session-manager.ts 开头的类型定义：
//
//	Header                         ← SessionHeader
//	Entry                          ← SessionEntry（联合类型，Go 里写成一个扁平的结构体，按 Type 用到不同字段）
//	TypeMessage …                  ← 各个 *Entry 接口的 type 字面量
//
// 格式和 pi 的 v3 完全一样（study/06-session/session-format.md），所以 pi 的会话文件 goPi 也能打开，反过来也行。
// goPi 目前只写 message、model_change、thinking_level_change、session_info 四种；
// compaction、branch_summary 等在阶段 5 加。不认识的条目原样保留（写回时不丢），在树里照常占一个位置，
// 但不进模型的上下文。

import (
	"encoding/json"
	"fmt"

	"gopi/ai"
)

// CurrentVersion 是会话文件的格式版本（pi 的 CURRENT_SESSION_VERSION）。
// v1 是线性的、没有 id/parentId；v2 加了树结构；v3 把 hookMessage 改名成 custom。
// goPi 只写 v3，打开旧版本的文件时报错（pi 会自动迁移；goPi 不会遇到 pi 很早以前的文件，迁移先不移植）。
const CurrentVersion = 3

// 条目类型。
const (
	TypeSession             = "session" // 只用于文件头
	TypeMessage             = "message"
	TypeModelChange         = "model_change"
	TypeThinkingLevelChange = "thinking_level_change"
	TypeSessionInfo         = "session_info"
)

// Header 是文件的第一行（pi 的 SessionHeader）。它只是元数据，不属于树（没有 id/parentId）。
type Header struct {
	Type          string `json:"type"` // 总是 "session"
	Version       int    `json:"version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"` // ISO 8601
	Cwd           string `json:"cwd"`
	ParentSession string `json:"parentSession,omitempty"` // 从别的会话分叉出来时，原会话文件的路径
}

// Entry 是树上的一个节点（pi 的 SessionEntry）。
//
// pi 的 SessionEntry 是十来种 *Entry 接口的联合类型。Go 没有联合类型，这里用一个扁平的结构体：
// 公共字段（Type、ID、ParentID、Timestamp）加上每种条目自己的字段，按 Type 只用其中几个，
// 和 ai.Event 的做法一样。比起"每种条目一个类型 + 接口"，这样读写都直接，条目种类也不多。
type Entry struct {
	Type string
	ID   string
	// ParentID 是父条目的 id；空字符串表示根（JSON 里是 null）。
	ParentID  string
	Timestamp string // ISO 8601，条目写入的时间（消息自己的时间戳在 Message 里，是 Unix 毫秒）

	Message       ai.Message // message
	Provider      string     // model_change
	ModelID       string     // model_change
	ThinkingLevel string     // thinking_level_change
	Name          string     // session_info：用户给会话起的名字；空表示清除

	// raw 是读进来的原始 JSON。不认识的条目类型靠它原样写回去；认识的类型写的时候重新序列化。
	raw json.RawMessage
}

// entryJSON 是 Entry 在文件里的样子。parentId 用 *string：根条目要写成 null，而不是省略或者 ""。
type entryJSON struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	ParentID      *string         `json:"parentId"`
	Timestamp     string          `json:"timestamp"`
	Message       json.RawMessage `json:"message,omitempty"`
	Provider      string          `json:"provider,omitempty"`
	ModelID       string          `json:"modelId,omitempty"`
	ThinkingLevel string          `json:"thinkingLevel,omitempty"`
	Name          *string         `json:"name,omitempty"`
}

func (e Entry) MarshalJSON() ([]byte, error) {
	known := e.Type == TypeModelChange || e.Type == TypeThinkingLevelChange || e.Type == TypeSessionInfo ||
		(e.Type == TypeMessage && e.Message != nil)
	if !known && len(e.raw) > 0 {
		return e.raw, nil
	}
	j := entryJSON{Type: e.Type, ID: e.ID, Timestamp: e.Timestamp}
	if e.ParentID != "" {
		p := e.ParentID
		j.ParentID = &p
	}
	switch e.Type {
	case TypeMessage:
		if e.Message == nil {
			return nil, fmt.Errorf("session: message entry %s has no message", e.ID)
		}
		data, err := json.Marshal(e.Message)
		if err != nil {
			return nil, err
		}
		j.Message = data
	case TypeModelChange:
		j.Provider, j.ModelID = e.Provider, e.ModelID
	case TypeThinkingLevelChange:
		j.ThinkingLevel = e.ThinkingLevel
	case TypeSessionInfo:
		name := e.Name
		j.Name = &name
	}
	return json.Marshal(j)
}

func (e *Entry) UnmarshalJSON(b []byte) error {
	var j entryJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*e = Entry{Type: j.Type, ID: j.ID, Timestamp: j.Timestamp, raw: append(json.RawMessage(nil), b...)}
	if j.ParentID != nil {
		e.ParentID = *j.ParentID
	}
	switch j.Type {
	case TypeMessage:
		// pi 的消息还有 custom、bashExecution 等自定义角色；ai.DecodeMessage 不认识它们，会返回错误。
		// 这种条目保留 raw、Message 为 nil，不进上下文（和不认识的条目类型一样处理），而不是让整个文件打不开。
		if m, err := ai.DecodeMessage(j.Message); err == nil {
			e.Message = m
		}
	case TypeModelChange:
		e.Provider, e.ModelID = j.Provider, j.ModelID
	case TypeThinkingLevelChange:
		e.ThinkingLevel = j.ThinkingLevel
	case TypeSessionInfo:
		if j.Name != nil {
			e.Name = *j.Name
		}
	}
	return nil
}
