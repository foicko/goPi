package anthropic

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"gopi/ai"
)

// TestLiveTwoTurnToolUse 真实调用一次两轮对话：模型调用工具 → 把 thinking（带签名）、
// tool_use 和 tool_result 回放给服务端 → 模型根据结果作答。验证 convertMessages 的输出能被服务端接受。
//
// 默认跳过（要花钱、要联网）。运行方法：
//
//	GOPI_LIVE_TEST=1 ANTHROPIC_API_KEY=... [ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic GOPI_MODEL=deepseek-flash] \
//	  go test ./ai/providers/anthropic -run Live -v
func TestLiveTwoTurnToolUse(t *testing.T) {
	if os.Getenv("GOPI_LIVE_TEST") != "1" || os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Skip("set GOPI_LIVE_TEST=1 and ANTHROPIC_API_KEY to run")
	}
	model := ai.Model{
		ID:        envDefault("GOPI_MODEL", "claude-opus-5-5"),
		API:       ai.APIAnthropicMessages,
		Provider:  "live",
		BaseURL:   envDefault("ANTHROPIC_BASE_URL", DefaultBaseURL),
		Reasoning: true,
		MaxTokens: 2048,
	}
	client := &Client{APIKey: os.Getenv("ANTHROPIC_API_KEY")}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	opts := ai.StreamOptions{Reasoning: ai.ThinkingLow}

	conv := ai.Context{
		SystemPrompt: "Use the read_file tool to read files. Answer in Chinese.",
		Tools:        []ai.Tool{readFileTool},
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "go.mod 里的模块名是什么？"}}}},
	}
	first := client.Stream(ctx, model, conv, opts).Result()
	t.Logf("turn 1: stop=%s usage=%+v content=%d blocks", first.StopReason, first.Usage, len(first.Content))
	if first.StopReason != ai.StopReasonToolUse {
		t.Fatalf("turn 1: want toolUse, got %s (%s)", first.StopReason, first.ErrorMessage)
	}

	conv.Messages = append(conv.Messages, first)
	for _, tc := range first.ToolCalls() {
		t.Logf("tool call %s(%s)", tc.Name, tc.Arguments)
		conv.Messages = append(conv.Messages, &ai.ToolResultMessage{
			ToolCallID: tc.ID, ToolName: tc.Name,
			Content: []ai.Content{ai.TextContent{Text: "module gopi\n\ngo 1.27.3\n"}},
		})
	}
	second := client.Stream(ctx, model, conv, opts).Result()
	t.Logf("turn 2: stop=%s usage=%+v text=%q", second.StopReason, second.Usage, second.Text())
	if second.StopReason != ai.StopReasonStop {
		t.Fatalf("turn 2: want stop, got %s (%s)", second.StopReason, second.ErrorMessage)
	}
	if !strings.Contains(second.Text(), "gopi") {
		t.Fatalf("turn 2 should mention the module name: %q", second.Text())
	}
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
