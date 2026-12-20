package compaction

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"gopi/ai"
	"gopi/session"
)

type Settings struct {
	Enabled          bool
	ReserveTokens    int
	KeepRecentTokens int
}

var DefaultSettings = Settings{Enabled: true, ReserveTokens: 16384, KeepRecentTokens: 20000}

func CalculateContextTokens(u ai.Usage) int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

func assistantUsage(m ai.Message) (ai.Usage, bool) {
	a, ok := m.(*ai.AssistantMessage)
	if !ok || a.StopReason == ai.StopReasonAborted || a.StopReason == ai.StopReasonError || CalculateContextTokens(a.Usage) == 0 {
		return ai.Usage{}, false
	}
	return a.Usage, true
}

type ContextUsageEstimate struct {
	Tokens         int
	UsageTokens    int
	TrailingTokens int
	LastUsageIndex int
}

func EstimateContextTokens(messages []ai.Message) ContextUsageEstimate {
	for i := len(messages) - 1; i >= 0; i-- {
		u, ok := assistantUsage(messages[i])
		if !ok {
			continue
		}
		usage := CalculateContextTokens(u)
		trailing := 0
		for _, m := range messages[i+1:] {
			trailing += EstimateTokens(m)
		}
		return ContextUsageEstimate{Tokens: usage + trailing, UsageTokens: usage, TrailingTokens: trailing, LastUsageIndex: i}
	}
	est := 0
	for _, m := range messages {
		est += EstimateTokens(m)
	}
	return ContextUsageEstimate{Tokens: est, TrailingTokens: est, LastUsageIndex: -1}
}

func estimateEntryTokens(e *session.Entry, m ai.Message) int {
	if chars, ok := e.ArchivedChars(); ok {
		return int(math.Ceil(float64(chars) / 4))
	}
	return EstimateTokens(m)
}

func EstimateSessionContextTokens(path []*session.Entry) ContextUsageEstimate {
	entries := session.ContextEntries(path)
	messages := make([]ai.Message, 0, len(entries))
	owners := make([]*session.Entry, 0, len(entries))
	for _, e := range entries {
		if m := session.EntryMessage(e); m != nil {
			messages = append(messages, m)
			owners = append(owners, e)
		}
	}
	est := estimateContextTokens(messages, owners)
	if est.LastUsageIndex < 0 {
		return est
	}
	compactionAt := -1
	usageAt := -1
	for i, e := range path {
		if e.Type == session.TypeCompaction {
			compactionAt = i
		}
		if e == owners[est.LastUsageIndex] {
			usageAt = i
		}
	}
	if usageAt > compactionAt {
		return est
	}
	tokens := 0
	for i, m := range messages {
		tokens += estimateEntryTokens(owners[i], m)
	}
	return ContextUsageEstimate{Tokens: tokens, TrailingTokens: tokens, LastUsageIndex: -1}
}

func estimateContextTokens(messages []ai.Message, owners []*session.Entry) ContextUsageEstimate {
	for i := len(messages) - 1; i >= 0; i-- {
		u, ok := assistantUsage(messages[i])
		if !ok {
			continue
		}
		usage := CalculateContextTokens(u)
		trailing := 0
		for j := i + 1; j < len(messages); j++ {
			trailing += estimateEntryTokens(owners[j], messages[j])
		}
		return ContextUsageEstimate{Tokens: usage + trailing, UsageTokens: usage, TrailingTokens: trailing, LastUsageIndex: i}
	}
	est := 0
	for i, m := range messages {
		est += estimateEntryTokens(owners[i], m)
	}
	return ContextUsageEstimate{Tokens: est, TrailingTokens: est, LastUsageIndex: -1}
}

func ShouldCompact(contextTokens, contextWindow int, s Settings) bool {
	return s.Enabled && contextTokens > contextWindow-s.ReserveTokens
}

const estimatedImageChars = 4800

func contentChars(content []ai.Content) int {
	n := 0
	for _, c := range content {
		switch c := c.(type) {
		case ai.TextContent:
			n += len(c.Text)
		case ai.ImageContent:
			n += estimatedImageChars
		}
	}
	return n
}

func EstimateTokens(m ai.Message) int {
	chars := 0
	switch m := m.(type) {
	case *ai.UserMessage:
		chars = contentChars(m.Content)
	case *ai.ToolResultMessage:
		chars = contentChars(m.Content)
	case *ai.AssistantMessage:
		for _, c := range m.Content {
			switch c := c.(type) {
			case ai.TextContent:
				chars += len(c.Text)
			case ai.ThinkingContent:
				chars += len(c.Thinking)
			case ai.ToolCall:
				chars += len(c.Name) + len(c.Arguments)
			}
		}
	}
	return int(math.Ceil(float64(chars) / 4))
}

func isCutPointMessage(m ai.Message) bool {
	return m.Role() == ai.RoleUser || m.Role() == ai.RoleAssistant
}

func isTurnStartEntry(e *session.Entry) bool {
	return e.Type == session.TypeMessage && e.Message != nil && e.Message.Role() == ai.RoleUser
}

func entryTokens(e *session.Entry) int {
	if m := session.EntryMessage(e); m != nil {
		return EstimateTokens(m)
	}
	return 0
}

func findValidCutPoints(entries []*session.Entry, start, end int) []int {
	var out []int
	for i := start; i < end; i++ {
		e := entries[i]
		if e.Type == session.TypeMessage && e.Message != nil && isCutPointMessage(e.Message) {
			out = append(out, i)
		}
	}
	return out
}

func FindTurnStartIndex(entries []*session.Entry, entryIndex, start int) int {
	for i := entryIndex; i >= start; i-- {
		if isTurnStartEntry(entries[i]) {
			return i
		}
	}
	return -1
}

type CutPoint struct {
	FirstKeptEntryIndex int
	TurnStartIndex      int
	IsSplitTurn         bool
}

func FindCutPoint(entries []*session.Entry, start, end, keepRecentTokens int) CutPoint {
	cuts := findValidCutPoints(entries, start, end)
	if len(cuts) == 0 {
		return CutPoint{FirstKeptEntryIndex: start, TurnStartIndex: -1}
	}
	cut := cuts[0]
	acc := 0
	for i := end - 1; i >= start; i-- {
		t := entryTokens(entries[i])
		if t == 0 {
			continue
		}
		acc += t
		if acc >= keepRecentTokens {
			cut = cuts[len(cuts)-1]
			for _, c := range cuts {
				if c >= i {
					cut = c
					break
				}
			}
			break
		}
	}
	for cut > start {
		prev := entries[cut-1]
		if prev.HasMessage() {
			break
		}
		cut--
	}
	startsTurn := isTurnStartEntry(entries[cut])
	turnStart := -1
	if !startsTurn {
		turnStart = FindTurnStartIndex(entries, cut, start)
	}
	return CutPoint{FirstKeptEntryIndex: cut, TurnStartIndex: turnStart, IsSplitTurn: !startsTurn && turnStart != -1}
}

type Preparation struct {
	FirstKeptEntryID    string
	MessagesToSummarize []ai.Message
	TurnPrefixMessages  []ai.Message
	IsSplitTurn         bool
	TokensBefore        int
	PreviousSummary     string
	FileOps             *FileOperations
	Settings            Settings
	prefix              []ai.Message // exact context projection through the last summarized entry
	retainedUserIDs     []string
	sources             summarySources
}

func retainedUserIDs(path []*session.Entry, cut, olderBudget int) []string {
	start := -1
	for i := len(path) - 1; i >= 0; i-- {
		if _, ok := path[i].Message.(*ai.UserMessage); !ok {
			continue
		}
		if start < 0 {
			start = i
		}
		if path[i].StartsRun {
			start = i
			break
		}
	}
	var ids []string
	for i := len(path) - 1; i >= 0; i-- {
		m, ok := path[i].Message.(*ai.UserMessage)
		if !ok {
			continue
		}
		if i < start {
			olderBudget -= max(1, EstimateTokens(m))
			if olderBudget < 0 {
				break
			}
		}
		if i < cut {
			ids = append(ids, path[i].ID)
		}
	}
	slices.Reverse(ids)
	return ids
}

func PrepareCompaction(path []*session.Entry, s Settings) *Preparation {
	if len(path) > 0 && path[len(path)-1].Type == session.TypeCompaction {
		return nil
	}
	entries := session.ContextEntries(path)
	start := 0
	prev := ""
	if len(entries) > 0 && entries[0].Type == session.TypeCompaction {
		prev, start = entries[0].Summary, 1
		if details := entries[0].Details; details != nil {
			for start < len(entries) && slices.Contains(details.RetainedUserIDs, entries[start].ID) {
				start++
			}
		}
	}
	cut := FindCutPoint(entries, start, len(entries), s.KeepRecentTokens)
	if cut.FirstKeptEntryIndex >= len(entries) || entries[cut.FirstKeptEntryIndex].ID == "" {
		return nil
	}
	pathCut := slices.Index(path, entries[cut.FirstKeptEntryIndex])
	historyEnd := cut.FirstKeptEntryIndex
	if cut.IsSplitTurn {
		historyEnd = cut.TurnStartIndex
	}
	collect := func(from, to int) []ai.Message {
		var out []ai.Message
		for _, e := range entries[from:to] {
			if e.Type == session.TypeMessage && e.Message != nil {
				out = append(out, e.Message)
			}
		}
		return out
	}
	pinned := retainedUserIDs(path, pathCut, min(8_000, s.KeepRecentTokens))
	if !slices.ContainsFunc(entries[start:cut.FirstKeptEntryIndex], func(e *session.Entry) bool {
		return e.Message != nil && !slices.Contains(pinned, e.ID)
	}) {
		return nil
	}
	p := &Preparation{
		FirstKeptEntryID:    entries[cut.FirstKeptEntryIndex].ID,
		MessagesToSummarize: collect(start, historyEnd),
		IsSplitTurn:         cut.IsSplitTurn,
		TokensBefore:        EstimateSessionContextTokens(path).Tokens,
		PreviousSummary:     prev,
		Settings:            s,
		retainedUserIDs:     pinned,
	}
	if cut.IsSplitTurn {
		p.TurnPrefixMessages = collect(cut.TurnStartIndex, cut.FirstKeptEntryIndex)
	}
	if len(p.MessagesToSummarize) == 0 && len(p.TurnPrefixMessages) == 0 {
		return nil
	}
	for _, e := range entries[:cut.FirstKeptEntryIndex] {
		if msg := session.EntryMessage(e); msg != nil {
			p.prefix = append(p.prefix, msg)
		}
	}
	p.sources = newSummarySources(path, entries[:cut.FirstKeptEntryIndex], prev)
	p.PreviousSummary = p.sources.validate(prev)
	p.FileOps = collectFileOps(path[:pathCut])
	return p
}

const preserveEvidence = `Treat later user corrections as superseding earlier conflicting directions. Distinguish attempted, failed, and successful tool actions. Use matching tool results as evidence for completion. Do not reproduce generated file-operation tags from earlier checkpoints.`

const summarizationPrompt = `The messages above are a conversation to summarize. Create a structured context checkpoint summary that another LLM will use to continue the work.

Use this EXACT format:

## Goal
[What is the user trying to accomplish? Can be multiple items if the session covers different tasks.]

## Constraints & Preferences
- [Any constraints, preferences, or requirements mentioned by user]
- [Or "(none)" if none were mentioned]

## Progress
### Done
- [x] [Completed tasks/changes]

### In Progress
- [ ] [Current work]

### Blocked
- [Issues preventing progress, if any]

## Key Decisions
- **[Decision]**: [Brief rationale]

## Next Steps
1. [Ordered list of what should happen next]

## Critical Context
- [Any data, examples, or references needed to continue]
- [Or "(none)" if not applicable]

` + preserveEvidence + "\n" + sourceInstructions + `
Keep each section concise. Preserve exact file paths, function names, and error messages.`

const updateSummarizationInstructions = `Update the existing structured summary with new information. RULES:
- PRESERVE all existing information from the previous summary
- ADD new progress, decisions, and context from the new messages
- UPDATE the Progress section: move items from "In Progress" to "Done" when completed
- UPDATE "Next Steps" based on what was accomplished
- PRESERVE exact file paths, function names, and error messages
- If something is no longer relevant, you may remove it

Use this EXACT format:

## Goal
[Preserve existing goals, add new ones if the task expanded]

## Constraints & Preferences
- [Preserve existing, add new ones discovered]

## Progress
### Done
- [x] [Include previously done items AND newly completed items]

### In Progress
- [ ] [Current work - update based on progress]

### Blocked
- [Current blockers - remove if resolved]

## Key Decisions
- **[Decision]**: [Brief rationale] (preserve all previous, add new)

## Next Steps
1. [Update based on current state]

## Critical Context
- [Preserve important context, add new if needed]

` + preserveEvidence + "\n" + sourceInstructions + `
Keep each section concise. Preserve exact file paths, function names, and error messages.`

const updateSummarizationPrompt = "The messages above are NEW conversation messages to incorporate into the existing summary provided in <previous-summary> tags.\n\n" + updateSummarizationInstructions

const turnPrefixSummarizationPrompt = `The messages above are earlier context from an ongoing conversation. Later messages are stored separately and do not need to be reconstructed.

Create a concise checkpoint of the user's request and the progress shown above. This checkpoint will be placed before the later messages so the conversation can continue with the necessary context.

## Original Request
[What did the user ask for?]

## Progress So Far
- [Key decisions and work completed in these messages]

## Context Needed to Continue
- [Information from these messages needed to understand the later work]

Only summarize information explicitly present above. Do not infer or recreate later messages.
` + preserveEvidence + "\n" + sourceInstructions

type Summarizer struct {
	Model         ai.Model
	Provider      ai.Provider
	ThinkingLevel ai.ThinkingLevel
	Retry         ai.RetryPolicy
	LastRequest   *RequestSnapshot
	sources       summarySources
}

func (s Summarizer) complete(ctx context.Context, prompt string) *ai.AssistantMessage {
	conv := ai.Context{
		SystemPrompt: SummarizationSystemPrompt,
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: prompt}}}},
	}
	opts := ai.StreamOptions{}
	if s.Model.Reasoning && s.ThinkingLevel != "" && s.ThinkingLevel != ai.ThinkingOff {
		opts.Reasoning = s.ThinkingLevel
	}
	return s.completeContext(ctx, conv, opts)
}

func (s Summarizer) completeContext(ctx context.Context, conv ai.Context, opts ai.StreamOptions) *ai.AssistantMessage {
	if s.Provider == nil {
		return &ai.AssistantMessage{StopReason: ai.StopReasonError, ErrorMessage: "no provider configured for compaction"}
	}
	return ai.RetryAssistantCall(ctx, func() *ai.AssistantMessage {
		return s.Provider.Stream(ctx, s.Model, conv, opts).Result()
	}, s.Retry, ai.RetryCallbacks{})
}

func summarizationFailure(r *ai.AssistantMessage, label string) error {
	switch r.StopReason {
	case ai.StopReasonError:
		msg := r.ErrorMessage
		if msg == "" {
			msg = "Unknown error"
		}
		return fmt.Errorf("%s failed: %s", label, msg)
	case ai.StopReasonLength:
		return fmt.Errorf("%s failed: generation hit the token cap and the summary is incomplete", label)
	case ai.StopReasonAborted:
		return context.Canceled
	}
	if len(r.ToolCalls()) > 0 {
		return fmt.Errorf("%s attempted to call a tool", label)
	}
	return nil
}

func (s Summarizer) GenerateSummary(ctx context.Context, messages []ai.Message, customInstructions, previousSummary string) (string, ai.Usage, error) {
	base := summarizationPrompt
	if previousSummary != "" {
		base = updateSummarizationPrompt
	}
	if customInstructions != "" {
		base += "\n\nAdditional focus: " + customInstructions
	}
	prompt := "<conversation>\n" + serializeConversation(messages, s.sources.byMessage) + "\n</conversation>\n\n"
	if previousSummary != "" {
		prompt += "<previous-summary>\n" + previousSummary + "\n</previous-summary>\n\n"
	}
	prompt += base
	r := s.complete(ctx, prompt)
	if err := summarizationFailure(r, "Summarization"); err != nil {
		return "", ai.Usage{}, err
	}
	return textOf(r.Content, "\n"), r.Usage, nil
}

func (s Summarizer) generateTurnPrefixSummary(ctx context.Context, messages []ai.Message, customInstructions string) (string, ai.Usage, error) {
	prompt := "# Conversation\n" + serializeConversation(messages, s.sources.byMessage) + "\n\n# Instructions\n" + turnPrefixSummarizationPrompt
	if customInstructions != "" {
		prompt += "\n\nAdditional focus: " + customInstructions
	}
	r := s.complete(ctx, prompt)
	if err := summarizationFailure(r, "Turn prefix summarization"); err != nil {
		return "", ai.Usage{}, err
	}
	return textOf(r.Content, "\n"), r.Usage, nil
}

type Result struct {
	Summary          string                     `json:"summary"`
	FirstKeptEntryID string                     `json:"firstKeptEntryId"`
	TokensBefore     int                        `json:"tokensBefore"`
	Usage            ai.Usage                   `json:"usage"`
	Details          *session.CompactionDetails `json:"details"`
}

func (s Summarizer) Compact(ctx context.Context, p *Preparation, customInstructions string) (Result, error) {
	if p.FirstKeptEntryID == "" {
		return Result{}, errors.New("First kept entry has no UUID - session may need migration")
	}
	var summary string
	var usage ai.Usage
	s.sources = p.sources
	if conv, opts, ok := s.prefixRequest(p, customInstructions); ok {
		reply := s.completeContext(ctx, conv, opts)
		if err := summarizationFailure(reply, "Summarization"); err == nil {
			summary, usage = textOf(reply.Content, "\n"), reply.Usage
		} else if ctx.Err() != nil || (len(reply.ToolCalls()) == 0 && !ai.IsContextOverflow(reply, s.Model.ContextWindow) && !ai.IsRequestTooLarge(reply)) {
			return Result{}, err
		}
	}
	if summary == "" {
		if p.IsSplitTurn && len(p.TurnPrefixMessages) > 0 {
			history := p.PreviousSummary
			if history == "" {
				history = "No prior history."
			}
			if len(p.MessagesToSummarize) > 0 {
				text, u, err := s.GenerateSummary(ctx, p.MessagesToSummarize, customInstructions, p.PreviousSummary)
				if err != nil {
					return Result{}, err
				}
				history, usage = text, u
			}
			prefix, u, err := s.generateTurnPrefixSummary(ctx, p.TurnPrefixMessages, customInstructions)
			if err != nil {
				return Result{}, err
			}
			summary = history + "\n\n---\n\n**Turn Context (split turn):**\n\n" + prefix
			usage = addUsage(usage, u)
		} else {
			text, u, err := s.GenerateSummary(ctx, p.MessagesToSummarize, customInstructions, p.PreviousSummary)
			if err != nil {
				return Result{}, err
			}
			summary, usage = text, u
		}
	}
	read, modified := ComputeFileLists(p.FileOps)
	summary = p.sources.validate(summary) + FormatFileOperations(read, modified)
	return Result{
		Summary: summary, FirstKeptEntryID: p.FirstKeptEntryID, TokensBefore: p.TokensBefore, Usage: usage,
		Details: &session.CompactionDetails{ReadFiles: nonNil(read), ModifiedFiles: nonNil(modified), RetainedUserIDs: p.retainedUserIDs},
	}, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func addUsage(a, b ai.Usage) ai.Usage {
	return ai.Usage{
		Input: a.Input + b.Input, Output: a.Output + b.Output, CacheRead: a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite, Reasoning: a.Reasoning + b.Reasoning, TotalTokens: a.TotalTokens + b.TotalTokens,
	}
}
