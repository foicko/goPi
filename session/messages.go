package session

// 压缩摘要在上下文里长什么样。对应 pi 的 packages/coding-agent/src/core/messages.ts：
//
//	CompactionSummaryPrefix / Suffix ← COMPACTION_SUMMARY_PREFIX / COMPACTION_SUMMARY_SUFFIX
//	CompactionSummaryMessage         ← createCompactionSummaryMessage + convertToLlm 里 compactionSummary 那个分支
//	SummaryOf                        ← （goPi 加的）从消息里认出压缩摘要
//
// pi 有一种自定义消息角色 compactionSummary，发给模型前由 convertToLlm 变成一条带固定前缀的用户消息。
// goPi 的 ai.Message 是封闭接口，只有 user / assistant / toolResult 三种，加不了新角色；
// 所以在还原上下文时直接造出那条"变换之后"的用户消息，发给模型的内容和 pi 完全相同。
// 界面要把它显示成"压缩摘要"而不是用户说的话，靠 SummaryOf 认前缀。

import (
	"strings"

	"gopi/ai"
)

// CompactionSummaryPrefix 和 CompactionSummarySuffix 包住压缩摘要（pi 原文）。
const (
	CompactionSummaryPrefix = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n"
	CompactionSummarySuffix = "\n</summary>"
)

// CompactionSummaryMessage 把压缩摘要变成发给模型的用户消息。
func CompactionSummaryMessage(summary string, timestamp int64) *ai.UserMessage {
	return &ai.UserMessage{
		Content:   []ai.Content{ai.TextContent{Text: CompactionSummaryPrefix + summary + CompactionSummarySuffix}},
		Timestamp: timestamp,
	}
}

// SummaryOf 报告 m 是不是一条压缩摘要消息，是的话返回摘要本身。
func SummaryOf(m ai.Message) (string, bool) {
	u, ok := m.(*ai.UserMessage)
	if !ok || len(u.Content) != 1 {
		return "", false
	}
	t, ok := u.Content[0].(ai.TextContent)
	if !ok || !strings.HasPrefix(t.Text, CompactionSummaryPrefix) || !strings.HasSuffix(t.Text, CompactionSummarySuffix) {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(t.Text, CompactionSummaryPrefix), CompactionSummarySuffix), true
}
