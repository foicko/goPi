package main

// -demo：用 faux 假模型演示一次完整的流程，不联网、不需要 API key，适合离线体验界面和验证前端。
//
// 每条用户消息的剧本都一样：思考 → 一句话 → 同时调用 shell（ls，需要审批）和 read（go.mod，不需要审批）
// → 工具结果回来后，用一段 Markdown 总结。工具是真的在工作目录里执行的。
// 演示模式的会话默认不存盘；加上 -session-dir 就会存，可以用来试"重启服务后恢复会话"。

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

// demoModel 的上下文窗口故意设得很小（16000），聊十来轮就会触发自动压缩，演示压缩的效果；也可以随时点"压缩"。
// 几轮能触发取决于 system prompt 有多长：工作目录里的 AGENTS.md / CLAUDE.md 也算在里面，而压缩缩小不了它们，
// 只能把对话换成摘要。
var demoModel = ai.Model{ID: "faux-demo", API: faux.API, Provider: "faux", Reasoning: true, ContextWindow: 16000}

// demoCompaction：上下文超过 12000 token 就压缩，最近约 300 token 的对话原样保留
// （pi 的默认是预留 16384、保留 20000，演示的对话太短，用默认值什么都压缩不了）。
var demoCompaction = compaction.Settings{Enabled: true, ReserveTokens: 4000, KeepRecentTokens: 300}

// demoProvider 每次请求都往剧本里追加一步 demoStep 再回放：faux 本来是按固定剧本走完就结束的，
// 这样就能无限地对话下去。
//
// 消息里带"重试"两个字时，第一次请求假装服务端过载（HTTP 529），演示自动重试：
// 界面上先出现失败的回复和"几秒后重试"的提示，然后重试成功，照常走完剧本。
func demoProvider() ai.Provider {
	p := faux.New()
	p.ChunkSize = 3
	p.Delay = 15 * time.Millisecond // 慢一点，界面上能看出是流式输出
	var mu sync.Mutex
	failed := map[int64]bool{} // 已经假装失败过的用户消息（按时间戳），每条只失败一次
	return ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		step := faux.Step(demoStep)
		if conv.SystemPrompt == compaction.SummarizationSystemPrompt {
			step = demoSummary // 压缩时的总结请求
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

// demoSummary 回答压缩时的总结请求：照着 pi 的摘要格式写一段固定的内容。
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

// demoRetryPolicy 是演示模式的重试策略：等待时间比默认的短，演示时不用干等。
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
			"```go\n// 对应 agent/loop.go 的 runLoop：没有工具调用、没有插话和追加时退出\n```"))
	default:
		return faux.Message(faux.Text("…"))
	}
}

// clip 把太长的一行截断，按 rune 截，不会切开中文。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
