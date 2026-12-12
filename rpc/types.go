// 【RPC 模式】本文件属于 2026-12-10 移植的 RPC 模式（分支 rpc-mode，回退点是标签 pre-rpc-mode）。
//
// 对应 pi 的 packages/coding-agent/src/modes/rpc/rpc-types.ts：
//
//	Command      ← RpcCommand（pi 是按 type 区分的联合类型，这里是一个扁平的结构体，见下面的说明）
//	Response     ← RpcResponse
//	SessionState ← RpcSessionState
//	Host         ← pi 的 AgentSessionRuntime 里 RPC 模式用到的那几个方法（newSession / switchSession）
//	               和 modelRuntime、settingsManager 的一部分
//
// 和 pi 的差别（都是有意的）：
//   - 没有扩展 UI（extension_ui_request / extension_ui_response）：goPi 没有扩展系统。
//   - 多了 goPi 的命令：approve（工具审批，pi 没有审批）、branch（从某条用户消息重新开始）、
//     reload_context（重读 AGENTS.md 等）、list_sessions（列出这个工作目录的会话，桌面端的侧栏要用）。
//   - 没有实现的 pi 命令：cycle_model、set_steering_mode、set_follow_up_mode、bash、abort_bash、
//     export_html、get_entries、get_tree。收到时回 success:false，error 写明 goPi 不支持。
package rpc

import (
	"context"
	"encoding/json"

	"gopi/ai"
	"gopi/config"
	"gopi/protocol"
)

// Command 是 stdin 上的一条命令（pi 的 RpcCommand）。
//
// pi 的 RpcCommand 是 TypeScript 的联合类型：每种 type 只有自己的字段。Go 没有联合类型，
// goPi 在 ai 包里用"密封接口 + 按 type 分派的 UnmarshalJSON"表示消息和内容块，
// 这里却用一个扁平的结构体：命令只从 stdin 读进来、不会再写出去，字段之间也不冲突，
// 一个结构体 + 按 Type 分派的 switch 就够了，读代码时也能一眼看到所有命令的全部字段。
type Command struct {
	ID   string `json:"id,omitempty"` // 可选，回应里原样带回来
	Type string `json:"type"`

	// prompt / steer / follow_up
	Message           string            `json:"message,omitempty"`
	Images            []ai.ImageContent `json:"images,omitempty"`
	StreamingBehavior string            `json:"streamingBehavior,omitempty"` // prompt 在运行中时："steer" 或 "followUp"

	// set_model
	Provider string `json:"provider,omitempty"`
	ModelID  string `json:"modelId,omitempty"`
	// set_thinking_level
	Level string `json:"level,omitempty"`

	// compact
	CustomInstructions string `json:"customInstructions,omitempty"`
	// set_auto_compaction / set_auto_retry
	Enabled *bool `json:"enabled,omitempty"`
	// set_approval_mode（goPi）："default" 或 "turbo"
	Mode string `json:"mode,omitempty"`

	// 设置命令（goPi，见 settings.go）
	Defaults       *config.DefaultsUpdate `json:"defaults,omitempty"`       // set_defaults：nil 字段不改
	ProviderID     string                 `json:"providerId,omitempty"`     // put_provider / delete_provider / discover_models
	ProviderUpdate *config.ProviderUpdate `json:"providerUpdate,omitempty"` // put_provider：整个替换；apiKey 为空表示不改
	API            string                 `json:"api,omitempty"`            // discover_models：表单里当前的协议、地址和新填的 key
	BaseURL        string                 `json:"baseUrl,omitempty"`
	APIKey         string                 `json:"apiKey,omitempty"`

	EditTimestamp int64  `json:"editTimestamp,omitempty"`
	Before        int    `json:"before,omitempty"`
	HistoryID     uint64 `json:"historyId,omitempty"`
	Index         int    `json:"index,omitempty"`
	// switch_session
	SessionPath string `json:"sessionPath,omitempty"`
	// delete_session：list_sessions 返回的会话 ID。
	SessionID string `json:"sessionId,omitempty"`
	// fork / branch（goPi）：会话条目 ID，从 get_fork_messages 拿到
	EntryID string `json:"entryId,omitempty"`
	// set_session_archived
	Archived *bool `json:"archived,omitempty"`
	// set_session_name
	Name string `json:"name,omitempty"`

	// approve（goPi）
	ToolCallID string `json:"toolCallId,omitempty"`
	Decision   string `json:"decision,omitempty"` // once / always / deny
}

// Response 是 stdout 上的一条回应（pi 的 RpcResponse）：type 固定是 "response"，command 是对应的命令类型，
// id 和命令的 id 相同。成功时 data 可选；失败时 success 为 false，error 说明原因。
type Response struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Command string `json:"command"`
	Success bool   `json:"success"`
	Data    any    `json:"data,omitempty"`
	Error   string `json:"error,omitempty"`
}

// jsonNull 让 data 明确写成 null（pi 的 cycle_thinking_level 在没法切换时回 data: null）。
// Data 是 any 加 omitempty：nil 会被省略，而一个非 nil 的 json.RawMessage("null") 会写出 null。
var jsonNull = json.RawMessage("null")

// SessionState 是 get_state 的结果（pi 的 RpcSessionState）。
//
// Model 是 goPi 的 protocol.ModelChoice（服务商、模型、思考强度、显示名），不是 pi 的完整 Model 对象：
// goPi 没有模型目录，模型的其余信息在 get_available_models 里。
type SessionState struct {
	Model                 *protocol.ModelChoice `json:"model,omitempty"`
	ThinkingLevel         string                `json:"thinkingLevel"`
	IsStreaming           bool                  `json:"isStreaming"`
	IsCompacting          bool                  `json:"isCompacting"`
	SteeringMode          string                `json:"steeringMode"`
	FollowUpMode          string                `json:"followUpMode"`
	SessionFile           string                `json:"sessionFile,omitempty"`
	SessionID             string                `json:"sessionId"`
	SessionName           string                `json:"sessionName,omitempty"`
	AutoCompactionEnabled bool                  `json:"autoCompactionEnabled"`
	ApprovalMode          string                `json:"approvalMode,omitempty"` // goPi：default / turbo（没有 Host 时不写）
	MessageCount          int                   `json:"messageCount"`
	PendingMessageCount   int                   `json:"pendingMessageCount"`
}

// ModelInfo 是 get_available_models 里的一个模型。pi 返回完整的 Model 对象；goPi 的模型信息来自设置文件，
// 这里列出设置里有的字段，再加上服务商有没有 key（没有 key 的模型选了也跑不起来）。
type ModelInfo struct {
	Provider      string   `json:"provider"`
	ProviderName  string   `json:"providerName"`
	API           string   `json:"api"`
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Reasoning     bool     `json:"reasoning"`
	Input         []string `json:"input"`
	ContextWindow int      `json:"contextWindow"`
	MaxTokens     int      `json:"maxTokens"`
	HasAPIKey     bool     `json:"hasApiKey"`
}

// SessionSummary 是 list_sessions（goPi）里的一个会话，字段取自 session.Info。
type SessionSummary struct {
	Path         string `json:"path"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Name         string `json:"name,omitempty"`
	Archived     bool   `json:"archived,omitempty"`
	Created      int64  `json:"created"`  // Unix 毫秒
	Modified     int64  `json:"modified"` // Unix 毫秒
	MessageCount int    `json:"messageCount"`
}

// Host 是 RPC 模式背后的"会话工厂"：创建、切换会话，读写和会话无关的设置。
// 对应 pi 的 AgentSessionRuntime（runtimeHost）。它由 cmd/gopi 实现，因为怎么创建一个会话
// （模型、工具、技能、设置文件）是命令行接线的事；rpc 包只认识 protocol.Runner。
//
// Host 为 nil 时（测试），用到它的命令回 success:false。
type Host interface {
	// NewSession 新建一个空会话（pi 的 runtimeHost.newSession）。
	NewSession() (protocol.Runner, error)
	// SwitchSession 打开一个保存在磁盘上的会话文件（pi 的 runtimeHost.switchSession）。
	SwitchSession(path string) (protocol.Runner, error)
	// ListSessions 列出这个工作目录保存过的会话，最近的在前（goPi）。
	ListSessions(ctx context.Context) ([]SessionSummary, error)
	// DeleteSession 删除这个工作目录里指定 ID 的磁盘会话。
	DeleteSession(ctx context.Context, sessionID string) error
	// AvailableModels 是设置里的全部模型（pi 的 modelRuntime.getAvailableSnapshot）。
	AvailableModels() []ModelInfo
	// ThinkingLevels 是某个模型可选的思考强度（pi 的 getAvailableThinkingLevels）。
	ThinkingLevels(provider, model string) []string
	// SetAutoCompaction / SetAutoRetry 打开或关掉自动压缩、自动重试（pi 的 setAutoCompactionEnabled /
	// setAutoRetryEnabled，pi 也会写进设置文件）。r 是当前会话的 Runner。
	SetAutoCompaction(r protocol.Runner, on bool) error
	SetAutoRetry(r protocol.Runner, on bool) error
	// ApprovalMode / SetApprovalMode 读写工具审批模式（goPi 增加，pi 没有审批）："default" 或 "turbo"。
	// 审批判断在每次工具调用时现读，所以改了以后下一个工具调用就生效。
	ApprovalMode() string
	SetApprovalMode(mode string) error
}
