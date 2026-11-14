package ai

import (
	"encoding/json"
	"strings"
)

// ParseToolArguments 严格解析一次工具调用的完整参数（流结束、块结束时调用）。必须是 JSON 对象；空字符串当作 {}。
// 失败时返回 {} 和错误说明（带上收到的原文），放进 ToolCall.ArgumentsError，由工具校验阶段报告给模型
// （对应 pi 的 argumentsError）。
//
// 为什么不修补半截 JSON：参数被输出上限截断时，猜出来的参数可能执行错误的操作（例如写了半个文件），
// 交给模型重新发更安全。
//
// 阶段 8 加入第二个协议（OpenAI Responses）后，从 Anthropic provider 里提出来，两个 provider 共用。
func ParseToolArguments(raw string) (json.RawMessage, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}"), ""
	}
	if !json.Valid([]byte(trimmed)) {
		return json.RawMessage("{}"), "invalid JSON in tool arguments\n\nReceived arguments:\n" + raw
	}
	if trimmed[0] != '{' {
		return json.RawMessage("{}"), "tool arguments must be a JSON object\n\nReceived arguments:\n" + raw
	}
	return json.RawMessage(trimmed), ""
}
