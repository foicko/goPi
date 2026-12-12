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

type Compactor interface {
	Compact(ctx context.Context, customInstructions string, io RunIO) error
}

type Brancher interface {
	Branch(userMessageTimestamp int64) (BranchResult, error)
}

var ErrBranchMessageNotFound = errors.New("no user message with this timestamp on the current branch")

type Queuer interface {
	Steer(text string, images []ai.ImageContent) error
	FollowUp(text string, images []ai.ImageContent) error
}

type QueueClearer interface {
	ClearQueue() (steering, followUp []string)
}

type RetryAborter interface {
	AbortRetry() bool
}

type SessionNamer interface {
	SessionName() string
	SetSessionName(name string) error
}

type SessionStats struct {
	// The active branch may include summaries and exclude messages on other branches.
	BranchMessages    *int     `json:"-"`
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
	ReserveTokens     int      `json:"reserveTokens"`
	AutoCompaction    bool     `json:"autoCompaction"`
	AutoRetry         bool     `json:"autoRetry"`
}

type StatsReporter interface {
	SessionStats() SessionStats
}

type Command struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Source       string `json:"source"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Path         string `json:"path"`
}

type CommandLister interface {
	Commands() []Command
}

type ForkResult struct {
	Runner    Runner
	SessionID string
	Title     string
	History   []ai.Message
	Text      string
}

type Forker interface {
	Fork(userMessageTimestamp int64, clone bool) (ForkResult, error)
}

var ErrNotRunning = errors.New("not running")

type BranchResult struct {
	Text     string
	Messages []ai.Message
}

type UsageReporter interface {
	SessionUsage() (total ai.Usage, compactions []ai.Usage)
}

type TaskTimer interface {
	TaskDurations() map[int64]int64
}

type TranscriptReader interface {
	Transcript() []ai.Message
}

type ContextReloader interface {
	ReloadContextFiles() ([]string, error)
}

type SessionArchiver interface {
	Archived() bool
	SetArchived(archived bool) error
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
