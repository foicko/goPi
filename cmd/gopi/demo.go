package main

// -demo：用 faux 假模型演示一次完整的流程，不联网、不需要 API key，适合离线体验界面和验证前端。
//
// 每条用户消息的剧本都一样：思考 → 一句话 → 同时调用 shell（ls，需要审批）和 read（go.mod，不需要审批）
// → 工具结果回来后，用一段 Markdown 总结。工具是真的在工作目录里执行的。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/tools"
	"gopi/tools/shell"
)

var demoModel = ai.Model{ID: "faux-demo", API: faux.API, Provider: "faux", Reasoning: true}

// demoProvider 每次请求都往剧本里追加一步 demoStep 再回放：faux 本来是按固定剧本走完就结束的，
// 这样就能无限地对话下去。
func demoProvider() ai.Provider {
	p := faux.New()
	p.ChunkSize = 3
	p.Delay = 15 * time.Millisecond // 慢一点，界面上能看出是流式输出
	return ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		p.Push(demoStep)
		return p.Stream(ctx, m, conv, opts)
	})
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
			"```go\n// 对应 agent/loop.go 的 runLoop：没有工具调用、没有插话和追加时退出\n```"))
	default:
		return faux.Message(faux.Text("…"))
	}
}
