package openai_test

import (
	"os"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
)

// TestLiveSwitchProtocols 是 TestSwitchProtocolsMidConversation 的真实版本：同一个对话先走 Anthropic Messages，
// 再走 OpenAI Responses，再换回来，每一步都由真实的服务端检查我们发过去的历史。
//
// 默认跳过（要花钱、要联网）。DeepSeek 两种协议用同一个 key：
//
//	GOPI_LIVE_TEST=1 ANTHROPIC_API_KEY=... ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic \
//	  OPENAI_BASE_URL=https://api.deepseek.com GOPI_MODEL=deepseek-flash \
//	  go test ./ai/providers/openai -run Live -v
func TestLiveSwitchProtocols(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if os.Getenv("GOPI_LIVE_TEST") != "1" || key == "" {
		t.Skip("set GOPI_LIVE_TEST=1 and ANTHROPIC_API_KEY to run")
	}
	env := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	id := env("GOPI_MODEL", "deepseek-flash")
	anthModel := ai.Model{ID: id, API: ai.APIAnthropicMessages, Provider: "live", BaseURL: env("ANTHROPIC_BASE_URL", "https://api.deepseek.com/anthropic"), Reasoning: true, MaxTokens: 2048}
	respModel := ai.Model{ID: id, API: ai.APIOpenAIResponses, Provider: "live", BaseURL: env("OPENAI_BASE_URL", "https://api.deepseek.com"), Reasoning: true, MaxTokens: 2048}
	providers := ai.Registry{
		ai.APIAnthropicMessages: &anthropic.Client{APIKey: key},
		ai.APIOpenAIResponses:   &openai.Client{APIKey: env("OPENAI_API_KEY", key)},
	}
	conv := &ai.Context{
		SystemPrompt: "Use the read_file tool to read files. Answer in one short Chinese sentence.",
		Tools:        []ai.Tool{readFile},
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "用 read_file 读 go.mod，告诉我模块名。"}}}},
	}
	for i, m := range []ai.Model{anthModel, respModel, anthModel, respModel} {
		if i > 0 {
			conv.Messages = append(conv.Messages, &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "再用 read_file 读一次 go.mod，确认一下模块名。"}}})
		}
		// 每一步跑到模型不再调工具为止（工具结果是固定的假内容）。
		for range 4 {
			msg := run(t, providers, m, conv)
			t.Logf("%s: stop=%s text=%q calls=%d usage=%+v", m.API, msg.StopReason, msg.Text(), len(msg.ToolCalls()), msg.Usage)
			if len(msg.ToolCalls()) == 0 {
				if !strings.Contains(msg.Text(), "gopi") {
					t.Errorf("%s: answer does not mention the module: %q", m.API, msg.Text())
				}
				break
			}
		}
	}
}
