package rpc

import (
	"context"
	"encoding/json"

	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
)

type Command struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`

	// prompt / steer / follow_up
	Message           string            `json:"message,omitempty"`
	Images            []ai.ImageContent `json:"images,omitempty"`
	StreamingBehavior string            `json:"streamingBehavior,omitempty"`

	// set_model
	Provider string `json:"provider,omitempty"`
	ModelID  string `json:"modelId,omitempty"`
	// set_thinking_level
	Level string `json:"level,omitempty"`

	// compact
	CustomInstructions string `json:"customInstructions,omitempty"`
	// set_auto_compaction / set_auto_retry
	Enabled *bool  `json:"enabled,omitempty"`
	Mode    string `json:"mode,omitempty"`

	Defaults       *config.DefaultsUpdate `json:"defaults,omitempty"`
	ProviderID     string                 `json:"providerId,omitempty"` // put_provider / delete_provider / discover_models
	ProviderUpdate *config.ProviderUpdate `json:"providerUpdate,omitempty"`
	API            string                 `json:"api,omitempty"`
	BaseURL        string                 `json:"baseUrl,omitempty"`
	APIKey         string                 `json:"apiKey,omitempty"`

	CheckOnly     bool   `json:"checkOnly,omitempty"`
	CancelRunning bool   `json:"cancelRunning,omitempty"`
	EditTimestamp int64  `json:"editTimestamp,omitempty"`
	Before        int    `json:"before,omitempty"`
	HistoryID     uint64 `json:"historyId,omitempty"`
	Index         int    `json:"index,omitempty"`
	// switch_session
	Action      string `json:"action,omitempty"`
	SessionPath string `json:"sessionPath,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	EntryID     string `json:"entryId,omitempty"`
	// set_session_archived
	Archived *bool `json:"archived,omitempty"`
	// set_session_name
	Name string `json:"name,omitempty"`

	// approve（goPi）
	ToolCallID string `json:"toolCallId,omitempty"`
	Decision   string `json:"decision,omitempty"` // once / always / deny
	// answer（goPi）
	Answer string `json:"answer,omitempty"`
	Skip   bool   `json:"skip,omitempty"`
}

type Response struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Command string `json:"command"`
	Success bool   `json:"success"`
	Data    any    `json:"data,omitempty"`
	Error   string `json:"error,omitempty"`
}

var jsonNull = json.RawMessage("null")

type SessionState struct {
	Stats                 *protocol.SessionStats `json:"stats,omitempty"`
	Model                 *protocol.ModelChoice  `json:"model,omitempty"`
	ThinkingLevel         string                 `json:"thinkingLevel"`
	IsStreaming           bool                   `json:"isStreaming"`
	IsCompacting          bool                   `json:"isCompacting"`
	SteeringMode          string                 `json:"steeringMode"`
	FollowUpMode          string                 `json:"followUpMode"`
	SessionFile           string                 `json:"sessionFile,omitempty"`
	SessionID             string                 `json:"sessionId"`
	SessionName           string                 `json:"sessionName,omitempty"`
	AutoCompactionEnabled bool                   `json:"autoCompactionEnabled"`
	SessionApproval       string                 `json:"sessionApproval,omitempty"`
	ApprovalMode          string                 `json:"approvalMode,omitempty"`
	MessageCount          int                    `json:"messageCount"`
	PendingMessageCount   int                    `json:"pendingMessageCount"`
}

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

type SessionSummary struct {
	Path         string `json:"path"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Name         string `json:"name,omitempty"`
	Archived     bool   `json:"archived,omitempty"`
	Created      int64  `json:"created"`
	Modified     int64  `json:"modified"`
	MessageCount int    `json:"messageCount"`
}

type Host interface {
	NewSession() (coding.Runtime, error)
	SwitchSession(path string) (coding.Runtime, error)
	ListSessions(ctx context.Context) ([]SessionSummary, error)
	DeleteSession(ctx context.Context, sessionID string) error
	AvailableModels() []ModelInfo
	ThinkingLevels(provider, model string) []string
	SetAutoCompaction(r coding.Runtime, on bool) error
	SetAutoRetry(r coding.Runtime, on bool) error
	ApprovalMode() string
	SetApprovalMode(mode string) error
}
