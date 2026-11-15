package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// 消息角色，对应 JSON 里的 "role" 字段。
const (
	RoleUser       = "user"
	RoleAssistant  = "assistant"
	RoleToolResult = "toolResult"
)

// Message 是发给模型的三种消息之一：*UserMessage、*AssistantMessage、*ToolResultMessage。
// 和 Content 一样是封闭接口；消息一律用指针，内容块一律用值。
// pi 还有 SystemMessage，goPi 第一版把 system prompt 放在 Context.SystemPrompt 里，暂不做。
type Message interface {
	Role() string
	isMessage()
}

// StopReason 说明一条 assistant 消息为什么结束。
type StopReason string

const (
	StopReasonStop    StopReason = "stop"    // 正常结束
	StopReasonLength  StopReason = "length"  // 达到 max_tokens，输出被截断
	StopReasonToolUse StopReason = "toolUse" // 模型要调用工具
	StopReasonError   StopReason = "error"   // 出错（网络、HTTP 错误、拒绝回答……），见 ErrorMessage
	StopReasonAborted StopReason = "aborted" // 调用方取消了 ctx
)

// Usage 是一次请求的 token 用量。Reasoning 已经包含在 Output 里，不要再加一次。
// TotalTokens = Input + Output + CacheRead + CacheWrite。
// Input 不含缓存命中的部分（OpenAI 系的 input_tokens 要先减去 cached_tokens 再填进来）。
type Usage struct {
	Input       int  `json:"input"`
	Output      int  `json:"output"`
	CacheRead   int  `json:"cacheRead"`
	CacheWrite  int  `json:"cacheWrite"`
	Reasoning   int  `json:"reasoning,omitempty"`
	TotalTokens int  `json:"totalTokens"`
	Cost        Cost `json:"cost"`
}

// Cost 是按单价算出的费用（美元）。goPi 没有模型目录，暂时总是 0，见 awesome-learning/open-questions.md。
type Cost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Total      float64 `json:"total"`
}

// UserMessage 是用户的输入。Content 只能是 TextContent 或 ImageContent。
// JSON 里 content 也可以是一个字符串（pi 允许），解码后统一变成一个 TextContent。
type UserMessage struct {
	Content   []Content `json:"content"`
	Timestamp int64     `json:"timestamp"` // Unix 毫秒
}

// AssistantMessage 是模型的一次回复。Content 可以是 TextContent、ThinkingContent、ToolCall。
// 出错和中断也会产生一条完整的 AssistantMessage（StopReason 为 error / aborted），而不是返回 error。
type AssistantMessage struct {
	Content      []Content     `json:"content"`
	API          string        `json:"api"`
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	ResponseID   string        `json:"responseId,omitempty"`
	Usage        Usage         `json:"usage"`
	StopReason   StopReason    `json:"stopReason"`
	ErrorMessage string        `json:"errorMessage,omitempty"`
	RetryAfter   time.Duration `json:"-"`
	Timestamp    int64         `json:"timestamp"`
}

// ToolResultMessage 是一次工具调用的结果。Content 是给模型看的（text / image），
// Details 是给 UI 看的（例如 edit 工具的 diff），不发给模型。
type ToolResultMessage struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Content    []Content       `json:"content"`
	Details    json.RawMessage `json:"details,omitempty"`
	IsError    bool            `json:"isError"`
	Timestamp  int64           `json:"timestamp"`
}

func (*UserMessage) Role() string       { return RoleUser }
func (*AssistantMessage) Role() string  { return RoleAssistant }
func (*ToolResultMessage) Role() string { return RoleToolResult }

func (*UserMessage) isMessage()       {}
func (*AssistantMessage) isMessage()  {}
func (*ToolResultMessage) isMessage() {}

// ToolCalls 返回消息里的所有工具调用，按出现顺序。
// agent 循环每轮都要问"这条回复里有没有工具调用"，这就是那个问题的答案。
func (m *AssistantMessage) ToolCalls() []ToolCall {
	var calls []ToolCall
	for _, c := range m.Content {
		// 类型断言的 "comma ok" 写法：c 不是 ToolCall 时 ok 为 false，不会 panic。
		if tc, ok := c.(ToolCall); ok {
			calls = append(calls, tc)
		}
	}
	return calls
}

// Text 把消息里所有 TextContent 拼起来。
func (m *AssistantMessage) Text() string {
	var b bytes.Buffer
	for _, c := range m.Content {
		if t, ok := c.(TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// ---- JSON ----
// 序列化：加上 role 字段；[]Content 里每个元素会调用自己的 MarshalJSON 带上 type。
// 反序列化：content 先解成 []json.RawMessage，再逐个 decodeContent。
// 外层同名的 Content 字段（深度 0）会盖过嵌入的 plain.Content（深度 1），这是 encoding/json 的规则。
//
// 为什么 MarshalJSON 用值接收者、UnmarshalJSON 用指针接收者：
//   - 序列化只读不写，值接收者让 UserMessage 和 *UserMessage 都能用；
//   - 反序列化要修改接收者本身，必须是指针，否则改的只是一份副本。

func (m UserMessage) MarshalJSON() ([]byte, error) {
	type plain UserMessage
	p := plain(m)
	// nil 切片会序列化成 null，空切片才是 []。前端和 API 都期望 content 是数组，所以补成空切片。
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleUser, p})
}

func (m *UserMessage) UnmarshalJSON(b []byte) error {
	type plain UserMessage
	// w 先把 content 原样留成 RawMessage（其余字段照常解进 plain），稍后再看它是字符串还是数组。
	var w struct {
		plain
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	// plain 和 UserMessage 字段完全相同，可以直接类型转换；这一步拷贝 Timestamp 等普通字段。
	*m = UserMessage(w.plain)
	// 只看第一个非空白字符就能区分：'"' 是字符串，'[' 是数组。
	trimmed := bytes.TrimSpace(w.Content)
	switch {
	case len(trimmed) == 0 || string(trimmed) == "null":
		m.Content = []Content{}
	case trimmed[0] == '"': // content 是字符串的简写形式
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		m.Content = []Content{TextContent{Text: s}}
	default:
		var raws []json.RawMessage
		if err := json.Unmarshal(trimmed, &raws); err != nil {
			return fmt.Errorf("user content: %w", err)
		}
		content, err := decodeContentList(raws, "user", isTextOrImage)
		if err != nil {
			return err
		}
		m.Content = content
	}
	return nil
}

func (m AssistantMessage) MarshalJSON() ([]byte, error) {
	type plain AssistantMessage
	p := plain(m)
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleAssistant, p})
}

func (m *AssistantMessage) UnmarshalJSON(b []byte) error {
	type plain AssistantMessage
	var w struct {
		plain
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := decodeContentList(w.Content, "assistant", isAssistantBlock)
	if err != nil {
		return err
	}
	*m = AssistantMessage(w.plain)
	m.Content = content
	return nil
}

func (m ToolResultMessage) MarshalJSON() ([]byte, error) {
	type plain ToolResultMessage
	p := plain(m)
	if p.Content == nil {
		p.Content = []Content{}
	}
	return json.Marshal(struct {
		Role string `json:"role"`
		plain
	}{RoleToolResult, p})
}

func (m *ToolResultMessage) UnmarshalJSON(b []byte) error {
	type plain ToolResultMessage
	var w struct {
		plain
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	content, err := decodeContentList(w.Content, "toolResult", isTextOrImage)
	if err != nil {
		return err
	}
	*m = ToolResultMessage(w.plain)
	m.Content = content
	return nil
}

// DecodeMessage 按 role 字段把一条 JSON 消息解成对应的具体类型。未知的 role 返回错误
// （ai 层只认识三种消息；agent/会话层如果要容忍自定义角色，应该在调用这里之前自己分流）。
func DecodeMessage(data []byte) (Message, error) {
	// 和 decodeContent 一样的两遍解码：先读 role，再解进具体类型。
	// 会话文件、事件契约检查（protocol.Check）读消息时都走这里。
	var head struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}
	// m 的静态类型是接口 Message，动态类型是指针；json.Unmarshal(data, m) 会找到指针上的
	// UnmarshalJSON 方法，所以下面一行就能解进正确的具体类型。
	var m Message
	switch head.Role {
	case RoleUser:
		m = &UserMessage{}
	case RoleAssistant:
		m = &AssistantMessage{}
	case RoleToolResult:
		m = &ToolResultMessage{}
	default:
		return nil, fmt.Errorf("unknown message role %q", head.Role)
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("decode %s message: %w", head.Role, err)
	}
	return m, nil
}
