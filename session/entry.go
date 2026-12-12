package session

// 会话文件里的一行：文件头（SessionHeader）或者一个条目（SessionEntry）。
// 对应 pi 的 packages/coding-agent/src/core/session-manager.ts 开头的类型定义：
//
//	Header                         ← SessionHeader
//	Entry                          ← SessionEntry（联合类型，Go 里写成一个扁平的结构体，按 Type 用到不同字段）
//	TypeMessage …                  ← 各个 *Entry 接口的 type 字面量
//
// 格式兼容 pi 的 v3（pi 的 packages/coding-agent/docs/session-format.md），goPi 的额外字段用于恢复本地上下文。
// goPi 写 message、model_change、thinking_level_change、session_info、compaction 五种；
// 不认识的条目（branch_summary、label、custom……）原样保留（写回时不丢），在树里照常占一个位置，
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
	TypeCompaction          = "compaction"
	TypeContextEdit         = "context_edit"
)

// CompactionDetails 是 goPi（和 pi 的默认实现）生成的压缩条目的 details：被总结掉的那段对话读过、改过哪些文件。
// RetainedUserIDs 是 goPi 扩展，引用切分点之前需要原样续用的用户消息。
type CompactionDetails struct {
	ReadFiles       []string `json:"readFiles"`
	ModifiedFiles   []string `json:"modifiedFiles"`
	RetainedUserIDs []string `json:"retainedUserIds,omitempty"`
}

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
	StartsRun     bool       // message：goPi 的顶层用户请求标记，运行中的插话和追加不标记
	Provider      string     // model_change
	ModelID       string     // model_change
	ThinkingLevel string     // thinking_level_change
	Name          string     // session_info：用户给会话起的名字；空表示清除
	HasName       bool       // session_info：这条记录是否携带了 name 字段（区分"清除名字"和"仅更新 archived"）
	Archived      *bool      // session_info：归档状态（goPi 扩展，nil 表示这条记录未修改归档状态）
	OmitTargetID  string     // context_edit：只支持 pi 的 replacement: null

	// compaction（pi 的 CompactionEntry）：
	Summary          string             // 被总结掉的那段对话的摘要
	FirstKeptEntryID string             // 压缩之后，从这个条目开始的消息原样保留
	TokensBefore     int                // 压缩前上下文的 token 数（估算）
	Details          *CompactionDetails // 读过、改过的文件；扩展生成的压缩可能没有
	Usage            *ai.Usage          // 生成摘要花掉的用量
	FromHook         bool               // 由扩展生成（pi 的字段，goPi 不会写 true）

	// raw 是读进来的原始 JSON。不认识的条目类型靠它原样写回去；认识的类型写的时候重新序列化。
	raw     json.RawMessage
	archive *archivedResult
}

// entryJSON 是 Entry 在文件里的样子。parentId 用 *string：根条目要写成 null，而不是省略或者 ""。
type entryJSON struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	ParentID      *string         `json:"parentId"`
	Timestamp     string          `json:"timestamp"`
	Message       json.RawMessage `json:"message,omitempty"`
	StartsRun     bool            `json:"startsRun,omitempty"`
	Provider      string          `json:"provider,omitempty"`
	ModelID       string          `json:"modelId,omitempty"`
	ThinkingLevel string          `json:"thinkingLevel,omitempty"`
	Name          *string         `json:"name,omitempty"`
	Archived      *bool           `json:"archived,omitempty"`
	TargetID      string          `json:"targetId,omitempty"`
	Replacement   json.RawMessage `json:"replacement,omitempty"`

	Summary          string             `json:"summary,omitempty"`
	FirstKeptEntryID string             `json:"firstKeptEntryId,omitempty"`
	TokensBefore     *int               `json:"tokensBefore,omitempty"`
	Details          *CompactionDetails `json:"details,omitempty"`
	Usage            *ai.Usage          `json:"usage,omitempty"`
	FromHook         bool               `json:"fromHook,omitempty"`
}

func (e Entry) MarshalJSON() ([]byte, error) {
	if e.archive != nil {
		full, err := e.fullEntry()
		if err != nil {
			return nil, err
		}
		return full.MarshalJSON()
	}
	known := e.Type == TypeModelChange || e.Type == TypeThinkingLevelChange || e.Type == TypeSessionInfo ||
		e.Type == TypeCompaction || e.OmitTargetID != "" || (e.Type == TypeMessage && e.Message != nil)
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
		j.StartsRun = e.StartsRun
	case TypeModelChange:
		j.Provider, j.ModelID = e.Provider, e.ModelID
	case TypeThinkingLevelChange:
		j.ThinkingLevel = e.ThinkingLevel
	case TypeSessionInfo:
		if e.HasName || e.Archived == nil {
			name := e.Name
			j.Name = &name
		}
		j.Archived = e.Archived
	case TypeCompaction:
		tokens := e.TokensBefore
		j.Summary, j.FirstKeptEntryID, j.TokensBefore = e.Summary, e.FirstKeptEntryID, &tokens
		j.Details, j.Usage, j.FromHook = e.Details, e.Usage, e.FromHook
	case TypeContextEdit:
		j.TargetID, j.Replacement = e.OmitTargetID, json.RawMessage("null")
	}
	return json.Marshal(j)
}

func (e *Entry) UnmarshalJSON(b []byte) error {
	var j entryJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*e = Entry{Type: j.Type, ID: j.ID, Timestamp: j.Timestamp}
	if j.ParentID != nil {
		e.ParentID = *j.ParentID
	}
	switch j.Type {
	case TypeMessage:
		// pi 的消息还有 custom、bashExecution 等自定义角色；ai.DecodeMessage 不认识它们，会返回错误。
		// 这种条目保留 raw、Message 为 nil，不进上下文（和不认识的条目类型一样处理），而不是让整个文件打不开。
		if m, err := ai.DecodeMessage(j.Message); err == nil {
			e.Message = m
			e.StartsRun = j.StartsRun
		} else {
			var msg struct {
				Role string `json:"role"`
			}
			if json.Unmarshal(j.Message, &msg) != nil || msg.Role == "" || msg.Role == ai.RoleUser || msg.Role == ai.RoleAssistant || msg.Role == ai.RoleToolResult {
				return fmt.Errorf("invalid session message: %w", err)
			}
		}
	case TypeModelChange:
		e.Provider, e.ModelID = j.Provider, j.ModelID
	case TypeThinkingLevelChange:
		e.ThinkingLevel = j.ThinkingLevel
	case TypeSessionInfo:
		if j.Name != nil {
			e.Name = *j.Name
			e.HasName = true
		}
		e.Archived = j.Archived
	case TypeCompaction:
		e.Summary, e.FirstKeptEntryID, e.Details, e.Usage, e.FromHook = j.Summary, j.FirstKeptEntryID, j.Details, j.Usage, j.FromHook
		if j.TokensBefore != nil {
			e.TokensBefore = *j.TokensBefore
		}
		// pi 的 details 是任意 JSON（扩展可以放自己的格式）；解析不成 CompactionDetails 时 Details 为 nil，raw 里还有原文。
	case TypeContextEdit:
		if string(j.Replacement) == "null" {
			e.OmitTargetID = j.TargetID
		}
	}
	// 已解码消息（尤其是图片）不再额外保存一份原始 JSON。
	if e.Message == nil {
		e.raw = append(json.RawMessage(nil), b...)
	}
	return nil
}
