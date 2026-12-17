package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding/compaction"
	"gopi/tools"
	"gopi/tools/shell"
)

var demoModel = ai.Model{ID: "faux-demo", API: faux.API, Provider: "faux", Reasoning: true, ContextWindow: 16000}

var demoCompaction = compaction.Settings{Enabled: true, ReserveTokens: 4000, KeepRecentTokens: 300}

func demoProvider() ai.Provider {
	p := faux.New()
	p.ChunkSize = 3
	p.Delay = 15 * time.Millisecond
	var mu sync.Mutex
	failed := map[int64]bool{}
	return ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		step := faux.Step(demoStep)
		if conv.SystemPrompt == compaction.SummarizationSystemPrompt {
			step = demoSummary
		} else if n := len(conv.Messages); n > 0 {
			if u, ok := conv.Messages[n-1].(*ai.UserMessage); ok && strings.Contains(textOf(u.Content), "重试") {
				mu.Lock()
				if !failed[u.Timestamp] {
					failed[u.Timestamp] = true
					step = faux.Reply(faux.Error("HTTP 529 overloaded_error: Overloaded（演示模式模拟的服务端过载）"))
				}
				mu.Unlock()
			}
		}
		p.Push(step)
		return p.Stream(ctx, m, conv, opts)
	})
}

func demoSummary(ai.Context) *ai.AssistantMessage {
	return faux.Message(faux.Text(demoSummaryText))
}

const demoSummaryText = `## Goal
演示 goPi：查看工作目录、读 go.mod。

## Constraints & Preferences
- (none)

## Progress
### Done
- [x] 运行了 ls，读了 go.mod

### In Progress
- [ ] 继续演示

### Blocked
- (none)

## Key Decisions
- **用假模型**：演示模式不联网

## Next Steps
1. 等用户的下一条消息

## Critical Context
- 这是演示模式生成的摘要，不是模型写的`

var demoRetryPolicy = ai.RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: 1500 * time.Millisecond}

func textOf(content []ai.Content) string {
	var b strings.Builder
	for _, c := range content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func demoStep(conv ai.Context) *ai.AssistantMessage {
	if len(conv.Messages) == 0 {
		return faux.Message(faux.Text("（没有消息）"))
	}
	switch m := conv.Messages[len(conv.Messages)-1].(type) {
	case *ai.UserMessage:
		var text strings.Builder
		for _, c := range m.Content {
			if t, ok := c.(ai.TextContent); ok {
				text.WriteString(t.Text)
			}
		}
		shellName := "bash"
		if sh, err := shell.Default(); err == nil {
			shellName = tools.ShellToolName(sh)
		}
		return faux.Message(
			faux.Thinking(fmt.Sprintf("用户说的是：%q。这是演示模式，我按固定的剧本走：先看看工作目录里有什么，再读一下 go.mod。", clip(text.String(), 80))),
			faux.Text("好的。我先看一下工作目录，同时读一下 `go.mod`。"),
			faux.ToolCall(shellName, map[string]any{"command": "ls"}),
			faux.ToolCall("read", map[string]any{"path": "go.mod"}),
		)
	case *ai.ToolResultMessage:
		var errs int
		for i := len(conv.Messages) - 1; i >= 0; i-- {
			r, ok := conv.Messages[i].(*ai.ToolResultMessage)
			if !ok {
				break
			}
			if r.IsError {
				errs++
			}
		}
		summary := "两个工具都成功了。"
		if errs > 0 {
			summary = fmt.Sprintf("有 %d 个工具没有成功（被拒绝、被中断或者出错），结果里写着原因。", errs)
		}
		return faux.Message(faux.Text("演示到这里结束。" + summary + "\n\n" +
			"这一轮发生的事：\n\n" +
			"1. 模型一次发出了**两个**工具调用，agent 先逐个准备（shell 需要你审批），再并行执行；\n" +
			"2. 结果按调用的顺序交还给模型；\n" +
			"3. 模型看到结果后给出这段回答，没有再调用工具，循环结束。\n\n" +
			"| 步骤 | 谁来做 | 需要审批 |\n|---|---|:-:|\n" +
			"| 准备工具调用 | agent（逐个） | shell 要，read 不要 |\n" +
			"| 执行工具 | agent（并行） | — |\n" +
			"| 读结果、回答 | 模型 | — |\n\n" +
			"```go\nemit(AgentEnd{Messages: *newMessages})\n```"))
	default:
		return faux.Message(faux.Text("…"))
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
