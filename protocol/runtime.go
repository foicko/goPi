package protocol

import (
	"context"
	"encoding/json"
	"sync"

	"gopi/ai"
)

type ToolApprovalRequestEvent struct {
	ToolCallID string
	ToolName   string
	Args       json.RawMessage
}

func (e ToolApprovalRequestEvent) MarshalJSON() ([]byte, error) {
	args := e.Args
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return json.Marshal(struct {
		Type       string          `json:"type"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		Args       json.RawMessage `json:"args"`
	}{ToolApprovalRequest, e.ToolCallID, e.ToolName, args})
}

type ToolApprovalResolvedEvent struct {
	ToolCallID string
	ToolName   string
	Decision   Decision
}

func (e ToolApprovalResolvedEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string   `json:"type"`
		ToolCallID string   `json:"toolCallId"`
		ToolName   string   `json:"toolName"`
		Decision   Decision `json:"decision"`
	}{ToolApprovalResolved, e.ToolCallID, e.ToolName, e.Decision})
}

type AgentSettledEvent struct {
	Aborted      bool
	ErrorMessage string
}

func (e AgentSettledEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Aborted      bool   `json:"aborted"`
		ErrorMessage string `json:"errorMessage,omitempty"`
	}{AgentSettled, e.Aborted, e.ErrorMessage})
}

type AutoRetryStartEvent struct {
	Attempt      int
	MaxAttempts  int
	DelayMs      int64
	ErrorMessage string
}

func (e AutoRetryStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Attempt      int    `json:"attempt"`
		MaxAttempts  int    `json:"maxAttempts"`
		DelayMs      int64  `json:"delayMs"`
		ErrorMessage string `json:"errorMessage"`
	}{AutoRetryStart, e.Attempt, e.MaxAttempts, e.DelayMs, e.ErrorMessage})
}

type AutoRetryEndEvent struct {
	Success    bool
	Attempt    int
	FinalError string
}

func (e AutoRetryEndEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string `json:"type"`
		Success    bool   `json:"success"`
		Attempt    int    `json:"attempt"`
		FinalError string `json:"finalError,omitempty"`
	}{AutoRetryEnd, e.Success, e.Attempt, e.FinalError})
}

type SessionLoadedEvent struct {
	SessionID       string
	Messages        []ai.Message
	Usage           *ai.Usage
	CompactionUsage []ai.Usage
	TaskDurations   map[int64]int64
}

func (e SessionLoadedEvent) MarshalJSON() ([]byte, error) {
	msgs := e.Messages
	if msgs == nil {
		msgs = []ai.Message{}
	}
	return json.Marshal(struct {
		Type            string          `json:"type"`
		SessionID       string          `json:"sessionId"`
		Messages        []ai.Message    `json:"messages"`
		Usage           *ai.Usage       `json:"usage,omitempty"`
		CompactionUsage []ai.Usage      `json:"compactionUsage,omitempty"`
		TaskDurations   map[int64]int64 `json:"taskDurations,omitempty"`
	}{SessionLoaded, e.SessionID, msgs, e.Usage, e.CompactionUsage, e.TaskDurations})
}

const RequestPhase = "request_phase"
const PromptReturned = "prompt_returned"

type ReturnedPrompt struct {
	Text   string            `json:"text"`
	Images []ai.ImageContent `json:"images,omitempty"`
}
type QueueUpdateEvent struct {
	Returned  []ReturnedPrompt
	Steering  []string
	FollowUp  []string
	Discarded []string
}

func (e QueueUpdateEvent) MarshalJSON() ([]byte, error) {
	nonNil := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	return json.Marshal(struct {
		Type      string   `json:"type"`
		Steering  []string `json:"steering"`
		FollowUp  []string `json:"followUp"`
		Discarded []string `json:"discarded,omitempty"`
	}{QueueUpdate, nonNil(e.Steering), nonNil(e.FollowUp), e.Discarded})
}

type CompactionStartEvent struct {
	Reason string
}

func (e CompactionStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	}{CompactionStart, e.Reason})
}

type CompactionEndEvent struct {
	Reason       string
	Result       any
	Aborted      bool
	WillRetry    bool
	ErrorMessage string
}

func (e CompactionEndEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type         string `json:"type"`
		Reason       string `json:"reason"`
		Result       any    `json:"result"`
		Aborted      bool   `json:"aborted"`
		WillRetry    bool   `json:"willRetry"`
		ErrorMessage string `json:"errorMessage,omitempty"`
	}{CompactionEnd, e.Reason, e.Result, e.Aborted, e.WillRetry, e.ErrorMessage})
}

type ApprovalGate struct {
	Needs func(req ApprovalRequest) bool
	Ask   func(ctx context.Context, req ApprovalRequest) (Decision, error)

	mu     sync.Mutex
	always map[string]bool
}

func (g *ApprovalGate) Approve(emit func(any)) ApproveFunc {
	return func(ctx context.Context, req ApprovalRequest) (Decision, error) {
		if g.Needs != nil && !g.Needs(req) {
			return DecisionOnce, nil
		}
		g.mu.Lock()
		allowed := g.always[req.ToolName]
		g.mu.Unlock()
		if allowed {
			return DecisionOnce, nil
		}

		emit(ToolApprovalRequestEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Args: req.Args})
		decision, err := g.Ask(ctx, req)
		if err != nil || ctx.Err() != nil {
			emit(ToolApprovalResolvedEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Decision: DecisionAborted})
			if err == nil {
				err = ctx.Err()
			}
			return "", err
		}
		switch decision {
		case DecisionAlways:
			g.mu.Lock()
			if g.always == nil {
				g.always = map[string]bool{}
			}
			g.always[req.ToolName] = true
			g.mu.Unlock()
		case DecisionOnce, DecisionDeny:
		default:
			decision = DecisionDeny
		}
		emit(ToolApprovalResolvedEvent{ToolCallID: req.ToolCallID, ToolName: req.ToolName, Decision: decision})
		return decision, nil
	}
}

func (g *ApprovalGate) AlwaysAllowed() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for name := range g.always {
		out = append(out, name)
	}
	return out
}

const (
	UserQuestion         = "user_question"
	UserQuestionResolved = "user_question_resolved"
	SessionRenamed       = "session_renamed"
)

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type Question struct {
	Question string           `json:"question"`
	Options  []QuestionOption `json:"options"`
}

// Answer is what the user chose or typed. Skipped means they declined.
type Answer struct {
	Text    string
	Skipped bool
}

// AskFunc waits for the user's answer to the question of a running tool call.
type AskFunc func(ctx context.Context, toolCallID, toolName string, q Question) (Answer, error)

type askKey struct{}

// WithAsk lets tools that run under ctx ask the user questions.
func WithAsk(ctx context.Context, ask AskFunc) context.Context {
	return context.WithValue(ctx, askKey{}, ask)
}

// AskFrom returns the AskFunc of ctx, or nil when nobody can answer.
func AskFrom(ctx context.Context) AskFunc {
	ask, _ := ctx.Value(askKey{}).(AskFunc)
	return ask
}

type UserQuestionEvent struct {
	ToolCallID string
	ToolName   string
	Question   Question
}

func (e UserQuestionEvent) MarshalJSON() ([]byte, error) {
	opts := e.Question.Options
	if opts == nil {
		opts = []QuestionOption{}
	}
	return json.Marshal(struct {
		Type       string           `json:"type"`
		ToolCallID string           `json:"toolCallId"`
		ToolName   string           `json:"toolName"`
		Question   string           `json:"question"`
		Options    []QuestionOption `json:"options"`
	}{UserQuestion, e.ToolCallID, e.ToolName, e.Question.Question, opts})
}

type UserQuestionResolvedEvent struct {
	ToolCallID string
	ToolName   string
	Answer     string
	Skipped    bool
	Aborted    bool
}

func (e UserQuestionResolvedEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type       string `json:"type"`
		ToolCallID string `json:"toolCallId"`
		ToolName   string `json:"toolName"`
		Answer     string `json:"answer,omitempty"`
		Skipped    bool   `json:"skipped,omitempty"`
		Aborted    bool   `json:"aborted,omitempty"`
	}{UserQuestionResolved, e.ToolCallID, e.ToolName, e.Answer, e.Skipped, e.Aborted})
}

// SessionRenamedEvent reports a title set outside a command, such as a
// generated one. It may arrive at any time.
type SessionRenamedEvent struct {
	SessionID string
	Name      string
}

func (e SessionRenamedEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionId"`
		Name      string `json:"name"`
	}{SessionRenamed, e.SessionID, e.Name})
}
