// Package compaction 压缩上下文：对话太长时，把较早的部分交给模型总结成一段摘要，
// 之后的请求发送摘要、保留的用户原文和近期消息。
//
// 对应 pi 的 packages/coding-agent/src/core/compaction/compaction.ts（pi 的文档是 packages/coding-agent/docs/compaction.md）：
//
//	Settings / DefaultSettings        ← CompactionSettings / DEFAULT_COMPACTION_SETTINGS
//	CalculateContextTokens            ← calculateContextTokens
//	EstimateContextTokens             ← estimateContextTokens
//	EstimateSessionContextTokens      ← estimateProjectedContextTokens（不含 context_edit）
//	ShouldCompact                     ← shouldCompact
//	EstimateTokens                    ← estimateTokens（字符数 / 4）
//	FindCutPoint / FindTurnStartIndex ← findCutPoint / findTurnStartIndex
//	PrepareCompaction / Preparation   ← prepareCompaction / CompactionPreparation
//	GenerateSummary                   ← generateSummaryWithUsage
//	Compact / Result                  ← compact / CompactionResult
//	generateTurnPrefixSummary         ← generateTurnPrefixSummary
//
// 和 pi 的差别：pi 新版在"投影"（应用了 context_edit 条目之后的上下文）上找切分点，goPi 没有 context_edit，
// 直接在 session.ContextEntries 上找，结果相同；总结请求在 pi 里会关掉提示词缓存写入，goPi 的 provider 没有这个选项。
package compaction

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"gopi/ai"
	"gopi/session"
)

// Settings 是压缩的设置（pi 的 CompactionSettings）。
type Settings struct {
	Enabled bool
	// ReserveTokens：空闲的上下文少于这么多 token 时开始自动压缩。
	ReserveTokens int
	// KeepRecentTokens：最近这么多 token 的消息原样保留，不总结。
	KeepRecentTokens int
}

// DefaultSettings 是 pi 的默认值。
var DefaultSettings = Settings{Enabled: true, ReserveTokens: 16384, KeepRecentTokens: 20000}

// CalculateContextTokens 从用量算出上下文的 token 数（pi 的 calculateContextTokens）：
// 有 totalTokens 就用它，否则把各部分加起来。一次回复的输入 + 输出，正好是下一次请求时上下文的大小。
func CalculateContextTokens(u ai.Usage) int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// assistantUsage 返回一条消息里可信的用量（pi 的 getAssistantUsage）：出错、被中断、用量全是 0 的不算。
func assistantUsage(m ai.Message) (ai.Usage, bool) {
	a, ok := m.(*ai.AssistantMessage)
	if !ok || a.StopReason == ai.StopReasonAborted || a.StopReason == ai.StopReasonError || CalculateContextTokens(a.Usage) == 0 {
		return ai.Usage{}, false
	}
	return a.Usage, true
}

// ContextUsageEstimate 是 EstimateContextTokens 的结果（pi 的 ContextUsageEstimate）。
type ContextUsageEstimate struct {
	Tokens         int // 估算的上下文 token 数
	UsageTokens    int // 其中来自最后一次真实用量的部分
	TrailingTokens int // 最后一次用量之后的消息按字符估出来的部分
	LastUsageIndex int // 最后一条有可信用量的 assistant 消息的下标；-1 表示没有
}

// EstimateContextTokens 估算一组消息的 token 数（pi 的 estimateContextTokens）：
// 最后一条有可信用量的 assistant 消息之前，用它的真实用量；它之后的消息（工具结果、新的用户消息）按字符估算。
// 真实用量比字符估算准得多，所以能用就用。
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

// EstimateSessionContextTokens 估算一条会话路径当前的上下文大小（pi 的 estimateProjectedContextTokens）。
//
// 压缩之后，保留下来的那几条 assistant 消息上的用量是压缩前记的（那时上下文还很大），不能再信；
// 所以最后一条可信用量必须出现在最新的压缩条目之后，否则全部按字符估算。
func EstimateSessionContextTokens(path []*session.Entry) ContextUsageEstimate {
	entries := session.ContextEntries(path)
	var messages []ai.Message
	var owners []*session.Entry // messages[i] 来自哪个条目
	for _, e := range entries {
		for _, m := range session.EntryMessages(e) {
			messages = append(messages, m)
			owners = append(owners, e)
		}
	}
	est := EstimateContextTokens(messages)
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
	for _, m := range messages {
		tokens += EstimateTokens(m)
	}
	return ContextUsageEstimate{Tokens: tokens, TrailingTokens: tokens, LastUsageIndex: -1}
}

// ShouldCompact 判断要不要压缩（pi 的 shouldCompact）：上下文超过了"窗口减去预留"。
// 预留的空间留给下一次回复的输出和新的工具结果。
func ShouldCompact(contextTokens, contextWindow int, s Settings) bool {
	return s.Enabled && contextTokens > contextWindow-s.ReserveTokens
}

// estimatedImageChars：一张图片按这么多字符估算（pi 的 ESTIMATED_IMAGE_CHARS，约 1200 token）。
const estimatedImageChars = 4800

func contentChars(content []ai.Content) int {
	n := 0
	for _, c := range content {
		switch c := c.(type) {
		case ai.TextContent:
			n += utf8.RuneCountInString(c.Text)
		case ai.ImageContent:
			n += estimatedImageChars
		}
	}
	return n
}

// EstimateTokens 按"字符数 / 4"估算一条消息的 token 数（pi 的 estimateTokens）。
// 这个估算偏保守（英文约 4 个字符一个 token；中文一个字常常就是一个 token，所以中文会低估）。
// 只在没有真实用量时用它，所以粗一点没关系。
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
				chars += utf8.RuneCountInString(c.Text)
			case ai.ThinkingContent:
				chars += utf8.RuneCountInString(c.Thinking)
			case ai.ToolCall:
				chars += utf8.RuneCountInString(c.Name) + len(c.Arguments)
			}
		}
	}
	return int(math.Ceil(float64(chars) / 4))
}

// isCutPointMessage：可以从这条消息开始保留（pi 的 isCutPointMessage）。工具结果不行：它必须跟着它的工具调用。
func isCutPointMessage(m ai.Message) bool {
	return m.Role() == ai.RoleUser || m.Role() == ai.RoleAssistant
}

// isTurnStartEntry：这个条目开始一段"用户消息段"（pi 的 isTurnStartEntry）。压缩条目自己不算。
func isTurnStartEntry(e *session.Entry) bool {
	if e.Type == session.TypeCompaction {
		return false
	}
	for _, m := range session.EntryMessages(e) {
		if m.Role() == ai.RoleUser {
			return true
		}
	}
	return false
}

func entryTokens(e *session.Entry) int {
	n := 0
	for _, m := range session.EntryMessages(e) {
		n += EstimateTokens(m)
	}
	return n
}

// findValidCutPoints 返回 [start, end) 里可以作为切分点的条目下标（pi 的 findValidCutPoints）。
func findValidCutPoints(entries []*session.Entry, start, end int) []int {
	var out []int
	for i := start; i < end; i++ {
		if entries[i].Type == session.TypeCompaction {
			continue
		}
		for _, m := range session.EntryMessages(entries[i]) {
			if isCutPointMessage(m) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// FindTurnStartIndex 从 entryIndex 往回找，返回包含它的那段用户消息段的开头；找不到返回 -1（pi 的 findTurnStartIndex）。
func FindTurnStartIndex(entries []*session.Entry, entryIndex, start int) int {
	for i := entryIndex; i >= start; i-- {
		if isTurnStartEntry(entries[i]) {
			return i
		}
	}
	return -1
}

// CutPoint 是 FindCutPoint 的结果（pi 的 CutPointResult）。
type CutPoint struct {
	FirstKeptEntryIndex int  // 从这个条目开始保留
	TurnStartIndex      int  // 切在一段用户消息段中间时，这一段开头的下标；否则 -1
	IsSplitTurn         bool // 是否切在一段用户消息段中间
}

// FindCutPoint 找切分点：从最新的消息往回累加 token，到 keepRecentTokens 为止，在那里切（pi 的 findCutPoint）。
//
// 能切在用户消息上，也能切在 assistant 消息上（它后面的工具结果会一起保留），但永远不切在工具结果上。
// 切在 assistant 消息上，就是把一段用户消息段切成两半（IsSplitTurn）：前一半单独总结成"这一轮的上下文"。
// 只看 [start, end) 范围里的条目。
func FindCutPoint(entries []*session.Entry, start, end, keepRecentTokens int) CutPoint {
	cuts := findValidCutPoints(entries, start, end)
	if len(cuts) == 0 {
		return CutPoint{FirstKeptEntryIndex: start, TurnStartIndex: -1}
	}
	cut := cuts[0] // 默认：从第一条消息开始保留（什么都不总结）
	acc := 0
	for i := end - 1; i >= start; i-- {
		t := entryTokens(entries[i])
		if t == 0 {
			continue
		}
		acc += t
		if acc >= keepRecentTokens {
			// 取这个条目或它之后最近的切分点。如果末尾的工具结果自己就超了预算，保留它们前面那个工具调用。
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
	// 往回把紧挨着的、不进上下文的条目（设置变化之类）也包进保留范围。
	for cut > start {
		prev := entries[cut-1]
		if prev.Type == session.TypeCompaction || len(session.EntryMessages(prev)) > 0 {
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

// Preparation 是 PrepareCompaction 算好的、生成摘要需要的一切（pi 的 CompactionPreparation）。
type Preparation struct {
	FirstKeptEntryID    string       // 保留的消息从这个条目开始
	MessagesToSummarize []ai.Message // 要总结掉的消息
	TurnPrefixMessages  []ai.Message // 被切开的那段用户消息段的前一半（IsSplitTurn 时）
	IsSplitTurn         bool
	TokensBefore        int    // 压缩前的上下文 token 数
	PreviousSummary     string // 上一次压缩的摘要；这次在它的基础上更新
	FileOps             *FileOperations
	Settings            Settings
	prefix              []ai.Message // exact context projection through the last summarized entry
	retainedUserIDs     []string     // 切分点之前仍需原样保留的用户消息
	sources             summarySources
}

// retainedUserIDs 是 goPi 扩展。当前运行的请求和插话全部保留，较早的用户消息用独立预算保留。
// 后一句纠正也可能从普通输入框发出，所以预算内的上一轮用户原文仍参与上下文。
func retainedUserIDs(path []*session.Entry, cut, olderBudget int) []string {
	start := -1
	for i := len(path) - 1; i >= 0; i-- {
		if _, ok := path[i].Message.(*ai.UserMessage); !ok {
			continue
		}
		if start < 0 {
			start = i // 旧会话没有运行标记时，以最近的用户消息为起点。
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

// PrepareCompaction 决定这次压缩总结哪些、保留哪些（pi 的 prepareCompaction）。没什么可压缩的时候返回 nil
// （最后一个条目已经是压缩条目、或者切分点之前没有消息）。
//
// 反复压缩时，上一次的摘要不重新总结，而是作为 <previous-summary> 交给模型更新；
// 要总结的范围从上一次保留的边界开始，跳过上次已总结但仍然保留原文的用户消息。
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
			if e.Type != session.TypeCompaction {
				out = append(out, session.EntryMessages(e)...)
			}
		}
		return out
	}
	pinned := retainedUserIDs(path, pathCut, min(8_000, s.KeepRecentTokens))
	// 如果切掉的只有仍需原样保留的用户消息，生成摘要不会释放空间。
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
		p.prefix = append(p.prefix, session.EntryMessages(e)...)
	}
	p.sources = newSummarySources(path, entries[:cut.FirstKeptEntryIndex], prev)
	p.PreviousSummary = p.sources.validate(prev)
	// 从原始结果重建，避免沿用旧压缩把失败调用算作成功的记录。
	p.FileOps = collectFileOps(path[:pathCut])
	return p
}

// 下面三段提示词来自 pi。goPi 补充工具结果校验和用户纠正的要求。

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

// Summarizer 是生成摘要要用的模型和选项。
type Summarizer struct {
	Model         ai.Model
	Provider      ai.Provider
	ThinkingLevel ai.ThinkingLevel
	// Retry 是总结请求遇到临时性错误时的重试策略（pi 让总结请求和 agent 回合共用同一份 retry 设置）。
	Retry       ai.RetryPolicy
	LastRequest *RequestSnapshot
	sources     summarySources
}

// complete 发一次总结请求（pi 的 completeSummarization + buildSummarizationContext）：
// system prompt 是 SummarizationSystemPrompt，只有一条用户消息，不带工具。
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
	return ai.RetryAssistantCall(ctx, func() *ai.AssistantMessage {
		return s.Provider.Stream(ctx, s.Model, conv, opts).Result()
	}, s.Retry, ai.RetryCallbacks{})
}

// summarizationFailure 返回"这次回复不能当摘要用"的原因（pi 的 getSummarizationFailure）：
// 出错的不行；length 停下的也不行（摘要只写了一半，存进会话就成了一个残缺的检查点）。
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

// GenerateSummary 生成（或更新）一段对话的摘要（pi 的 generateSummaryWithUsage）。
// previousSummary 不为空时用"更新"提示词，在旧摘要的基础上加入新内容。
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

// generateTurnPrefixSummary 总结被切开的那段用户消息段的前一半（pi 的 generateTurnPrefixSummary）。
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

// Result 是一次压缩的结果（pi 的 CompactionResult），由调用方写成会话里的压缩条目。
type Result struct {
	Summary          string                     `json:"summary"`
	FirstKeptEntryID string                     `json:"firstKeptEntryId"`
	TokensBefore     int                        `json:"tokensBefore"`
	Usage            ai.Usage                   `json:"usage"`
	Details          *session.CompactionDetails `json:"details"`
}

// Compact 按准备好的内容生成摘要（pi 的 compact）。
//
// 没切开用户消息段：总结 MessagesToSummarize 一份就行。切开了：分别总结"之前的历史"和"这一段的前一半"，
// 再拼在一起，中间用 "Turn Context (split turn)" 隔开。最后附上读过、改过的文件列表。
func (s Summarizer) Compact(ctx context.Context, p *Preparation, customInstructions string) (Result, error) {
	if p.FirstKeptEntryID == "" {
		return Result{}, errors.New("First kept entry has no UUID - session may need migration")
	}
	var summary string
	var usage ai.Usage
	s.sources = p.sources
	if conv, opts, ok := s.prefixRequest(p, customInstructions); ok {
		reply := s.completeContext(ctx, conv, opts)
		if err := summarizationFailure(reply, "Summarization"); err != nil {
			return Result{}, err
		}
		summary, usage = textOf(reply.Content, "\n"), reply.Usage
	} else if p.IsSplitTurn && len(p.TurnPrefixMessages) > 0 {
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

// addUsage 把两次请求的用量加起来（pi 的 combineUsage）。
func addUsage(a, b ai.Usage) ai.Usage {
	return ai.Usage{
		Input: a.Input + b.Input, Output: a.Output + b.Output, CacheRead: a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite, Reasoning: a.Reasoning + b.Reasoning, TotalTokens: a.TotalTokens + b.TotalTokens,
	}
}
