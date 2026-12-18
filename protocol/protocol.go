package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"gopi/ai"
)

const (
	AgentStart          = "agent_start"
	AgentEnd            = "agent_end"
	TurnStart           = "turn_start"
	TurnEnd             = "turn_end"
	MessageStart        = "message_start"
	MessageUpdate       = "message_update"
	MessageEnd          = "message_end"
	ToolExecutionStart  = "tool_execution_start"
	ToolExecutionUpdate = "tool_execution_update"
	ToolExecutionEnd    = "tool_execution_end"

	ToolApprovalRequest  = "tool_approval_request"
	ToolApprovalResolved = "tool_approval_resolved"

	AgentSettled = "agent_settled"

	AutoRetryStart = "auto_retry_start"
	AutoRetryEnd   = "auto_retry_end"

	SessionLoaded = "session_loaded"

	CompactionStart = "compaction_start"
	CompactionEnd   = "compaction_end"

	QueueUpdate = "queue_update"
)

const (
	CompactionManual    = "manual"
	CompactionThreshold = "threshold"
	CompactionOverflow  = "overflow"
)

type Decision string

const (
	DecisionOnce    Decision = "once"
	DecisionAlways  Decision = "always"
	DecisionDeny    Decision = "deny"
	DecisionAborted Decision = "aborted"
)

type ApprovalRequest struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
}

type ApproveFunc func(ctx context.Context, req ApprovalRequest) (Decision, error)

type RunRequest struct {
	Prompt *ai.UserMessage
}

type RunIO struct {
	Emit    func(event any)
	Approve ApproveFunc
	// PrepareNextTurn optionally replaces the context after turn_end and before the next turn_start.
	// A nil result keeps the existing messages.
	PrepareNextTurn func(context.Context, ai.Model, ai.ThinkingLevel) []ai.Message
	// OnModelRequest observes the ordinary request after agent-side context conversion.
	OnModelRequest func(ai.Model, ai.Context, ai.StreamOptions)
}

var ErrNotRunning = errors.New("not running")

type SessionStats struct {
	Model *ModelChoice `json:"-"`
	// The active branch may include summaries and exclude messages on other branches.
	BranchMessages    int      `json:"-"`
	SessionFile       string   `json:"sessionFile,omitempty"`
	SessionID         string   `json:"sessionId"`
	UserMessages      int      `json:"userMessages"`
	AssistantMessages int      `json:"assistantMessages"`
	ToolCalls         int      `json:"toolCalls"`
	ToolResults       int      `json:"toolResults"`
	TotalMessages     int      `json:"totalMessages"`
	Tokens            ai.Usage `json:"tokens"`
	ContextTokens     int      `json:"contextTokens"`
	ContextWindow     int      `json:"contextWindow"`
	// SystemTokens estimates the system prompt and tool definitions, which
	// every request carries; ContextTokens includes them.
	SystemTokens  int `json:"systemTokens"`
	ReserveTokens int `json:"reserveTokens"`
	// Compactions counts compaction checkpoints on the active branch.
	Compactions    int  `json:"compactions"`
	AutoCompaction bool `json:"autoCompaction"`
	AutoRetry      bool `json:"autoRetry"`
}

type Command struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Source       string `json:"source"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Path         string `json:"path"`
}

type ModelChoice struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
	Label         string `json:"label,omitempty"`
}

type ModelSelector interface {
	CurrentModel() ModelChoice
	SelectModel(c ModelChoice, persist bool) error
}

type Runner interface {
	Run(ctx context.Context, req RunRequest, io RunIO) error
}

type Envelope struct {
	ID    int64           `json:"id"`
	At    int64           `json:"at"`
	Event json.RawMessage `json:"event"`
}

type Recorder struct {
	mu     sync.Mutex
	events []json.RawMessage
	errs   []error
}

func (r *Recorder) Emit(event any) {
	data, err := json.Marshal(event)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.events = append(r.events, data)
}

func (r *Recorder) Events() []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]json.RawMessage(nil), r.events...)
}

func (r *Recorder) Types() []string {
	var out []string
	for _, e := range r.Events() {
		out = append(out, TypeOf(e))
	}
	return out
}

func (r *Recorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) > 0 {
		return r.errs[0]
	}
	return nil
}

func TypeOf(event json.RawMessage) string {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(event, &head) != nil {
		return ""
	}
	return head.Type
}
