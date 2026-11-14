package ai

// 对应 pi 的 packages/ai/src/utils/overflow.ts：识别"上下文超长"的错误。
//
//	IsContextOverflow   ← isContextOverflow
//	IsRecoverableLength ← isRecoverableLength
//
// 为什么要单独识别：上下文超长不能靠重试解决（同样的请求再发一次还是超长），要先压缩再重试。
// coding.AgentSession 遇到它时走"压缩 → 重试一次"的路，而不是 ai.IsRetryableAssistantError 的退避重试。

import "regexp"

// overflowPatterns 是各家"输入超过上下文窗口"的错误说法（pi 的 OVERFLOW_PATTERNS，逐条对应，注释是 pi 记下的出处）。
var overflowPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)prompt (?:is )?too long`),                                                                   // Anthropic、z.ai
	regexp.MustCompile(`(?i)prompt exceeds max length`),                                                                 // z.ai 国内端点
	regexp.MustCompile(`(?i)request_too_large`),                                                                         // Anthropic 请求体太大（HTTP 413）
	regexp.MustCompile(`(?i)input is too long for requested model`),                                                     // Amazon Bedrock
	regexp.MustCompile(`(?i)exceeds the context window`),                                                                // OpenAI
	regexp.MustCompile(`(?i)exceeds (?:the )?(?:model'?s )?maximum context length(?: of [\d,]+ tokens?|\s*\([\d,]+\))`), // OpenAI 兼容的代理（LiteLLM）
	regexp.MustCompile(`(?i)context window exceeded`),                                                                   // LiteLLM
	regexp.MustCompile(`(?i)input token count.*exceeds the maximum`),                                                    // Google Gemini
	regexp.MustCompile(`(?i)maximum prompt length is \d+`),                                                              // xAI
	regexp.MustCompile(`(?i)reduce the length of the messages`),                                                         // Groq
	regexp.MustCompile(`(?i)maximum context length is \d+ tokens`),                                                      // OpenRouter
	regexp.MustCompile(`(?i)exceeds (?:the )?maximum allowed input length of [\d,]+ tokens?`),                           // OpenRouter/Poolside
	regexp.MustCompile(`(?i)input \(\d+ tokens\) is longer than the model'?s context length \(\d+ tokens\)`),            // Together AI
	regexp.MustCompile(`(?i)exceeds the limit of \d+`),                                                                  // GitHub Copilot
	regexp.MustCompile(`(?i)exceeds the available context size`),                                                        // llama.cpp
	regexp.MustCompile(`(?i)greater than the context length`),                                                           // LM Studio
	regexp.MustCompile(`(?i)context window exceeds limit`),                                                              // MiniMax
	regexp.MustCompile(`(?i)exceeded model token limit`),                                                                // Kimi
	regexp.MustCompile(`(?i)too large for model with \d+ maximum context length`),                                       // Mistral
	regexp.MustCompile(`(?i)prompt has [\d,]+ tokens?, but the configured context size is [\d,]+ tokens?`),              // DS4
	regexp.MustCompile(`(?i)model_context_window_exceeded`),                                                             // z.ai
	regexp.MustCompile(`(?i)prompt too long; exceeded (?:max )?context length`),                                         // Ollama
	regexp.MustCompile(`(?i)range of input length should be`),                                                           // DashScope / Qwen
	regexp.MustCompile(`(?i)context[_ ]length[_ ]exceeded`),                                                             // 通用
	regexp.MustCompile(`(?i)too many tokens`),                                                                           // 通用
	regexp.MustCompile(`(?i)token limit exceeded`),                                                                      // 通用
	regexp.MustCompile(`(?i)^(?:[\w -]+ API error \(413\):|413(?:\s|:|$))`),
	// goPi 加的：goPi 的 Anthropic provider 把 HTTP 状态码写成 "HTTP 413 ..."。
	regexp.MustCompile(`(?i)^HTTP 413(?:\s|:|$)`),
}

// nonOverflowPatterns 是看起来像、但其实不是超长的错误（pi 的 NON_OVERFLOW_PATTERNS）。
// 例如 Bedrock 的限流说 "Too many tokens, please wait"，会被上面的 too many tokens 误判。
var nonOverflowPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(Throttling error|Service unavailable):`),
	regexp.MustCompile(`(?i)rate limit`),
	regexp.MustCompile(`(?i)too many requests`),
}

// IsContextOverflow 判断一条 assistant 消息是不是"上下文超长"（pi 的 isContextOverflow）。三种情况：
//  1. 出错，错误信息匹配某家的超长说法（大多数 provider）；
//  2. 成功了，但用量显示输入已经超过上下文窗口（有的服务会悄悄接受超长的请求）；
//  3. 因为 length 停下、一个字都没输出、输入塞满了窗口（服务端把输入截断到正好塞满）。
//
// contextWindow 为 0 时只检查第 1 种。
func IsContextOverflow(m *AssistantMessage, contextWindow int) bool {
	if m == nil {
		return false
	}
	if m.StopReason == StopReasonError && m.ErrorMessage != "" && !matchAny(nonOverflowPatterns, m.ErrorMessage) &&
		matchAny(overflowPatterns, m.ErrorMessage) {
		return true
	}
	input := m.Usage.Input + m.Usage.CacheRead
	if contextWindow > 0 && m.StopReason == StopReasonStop && input > contextWindow {
		return true
	}
	if contextWindow > 0 && m.StopReason == StopReasonLength && m.Usage.Output == 0 && float64(input) >= float64(contextWindow)*0.99 {
		return true
	}
	return false
}

// IsRecoverableLength 报告一次 length 停止是不是"还没到想要的输出上限就被截了"（pi 的 isRecoverableLength）：
// 说明是上下文快满、留给输出的空间不够，压缩之后重试有希望。
func IsRecoverableLength(m *AssistantMessage, desiredMaxOutput int) bool {
	return m != nil && m.StopReason == StopReasonLength && desiredMaxOutput > 0 && m.Usage.Output < desiredMaxOutput
}

func matchAny(patterns []*regexp.Regexp, s string) bool {
	for _, p := range patterns {
		if p.MatchString(s) {
			return true
		}
	}
	return false
}
