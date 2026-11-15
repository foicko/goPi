package ai

import (
	"encoding/json"
	"slices"
)

// 线上协议（pi 里叫 Api）。goPi 只支持这两种，见 docs/roadmap.md 阶段 8。
const (
	APIAnthropicMessages = "anthropic-messages"
	APIOpenAIResponses   = "openai-responses"
)

// Tool 是发给模型的工具定义：模型只看到名字、描述和参数的 JSON Schema。
// 工具的执行逻辑在 agent 层，不在 ai 层。
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema（type: object）
}

// Context 是一次请求的输入：system prompt + 消息历史 + 可用工具。
type Context struct {
	SystemPrompt string
	Messages     []Message
	Tools        []Tool
}

// Model 描述要调用的模型和它所在的端点。goPi 没有模型目录，这些值来自配置。
type Model struct {
	ID            string // 发给服务端的模型名，例如 "claude-opus-5-5"、"deepseek-flash"
	API           string // APIAnthropicMessages 或 APIOpenAIResponses
	Provider      string // 端点的名字，例如 "anthropic"、"deepseek"；用来判断历史里的消息是不是同一个模型产生的
	BaseURL       string // 例如 "https://api.anthropic.com"、"https://api.deepseek.com/anthropic"
	Reasoning     bool   // 是否支持思考
	MaxTokens     int    // 默认的最大输出 token 数；0 表示由 provider 决定
	ContextWindow int    // 上下文窗口，阶段 5 压缩时用；0 表示未知
	// Input 是模型接受的输入类型（pi 的 Model.input）："text"，以及能看图时的 "image"。
	// 和 pi 的一处不同：nil 表示"没声明"，goPi 不降级图片（测试和演示里手写的 Model 常常不填）；
	// 来自设置的模型总是填好的（config.Model.InputTypes，默认和 pi 一样是 ["text"]）。
	Input []string
}

// SupportsImages 报告能不能把图片发给这个模型（pi 的 model.input.includes("image")）。没声明时当作能。
func (m Model) SupportsImages() bool {
	return m.Input == nil || slices.Contains(m.Input, "image")
}

// ThinkingLevel 是与 provider 无关的思考强度，由各 provider 换算成自己的参数
// （Anthropic：thinking.adaptive + output_config.effort）。
// goPi 的界面只开放 low / medium / high / xhigh，见 awesome-learning/llm-provider-pitfalls.md。
type ThinkingLevel string

const (
	ThinkingOff    ThinkingLevel = "off"
	ThinkingLow    ThinkingLevel = "low"
	ThinkingMedium ThinkingLevel = "medium"
	ThinkingHigh   ThinkingLevel = "high"
	ThinkingXHigh  ThinkingLevel = "xhigh"
)

// StreamOptions 是一次流式请求的可选参数。
type StreamOptions struct {
	// MaxTokens 为 0 时用 Model.MaxTokens，再为 0 时用 provider 的默认值。
	MaxTokens int
	// Reasoning 为空或 ThinkingOff 时不开启思考；模型不支持思考（Model.Reasoning 为 false）时忽略。
	Reasoning ThinkingLevel

	// 下面两个钩子给 Inspector（阶段 7）和调试用：拿到实际发出的请求体和收到的原始 SSE。
	// 它们在 provider 的后台 goroutine 里被调用，实现时要注意并发安全，并且不要阻塞太久。
	OnRequest  func(body []byte)
	OnRawEvent func(event, data string)
}
