package ai

import (
	"regexp"
	"strings"
)

var overflowPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)prompt (?:is )?too long`), // Anthropic、z.ai
	regexp.MustCompile(`(?i)prompt exceeds max length`),
	regexp.MustCompile(`(?i)request_too_large`),
	regexp.MustCompile(`(?i)input is too long for requested model`),          // Amazon Bedrock
	regexp.MustCompile(`(?i)exceeds (?:the )?(?:model'?s? )?context window`), // OpenAI / compatible proxies
	regexp.MustCompile(`(?i)exceeds (?:the )?(?:model'?s )?maximum context length(?: of [\d,]+ tokens?|\s*\([\d,]+\))`),
	regexp.MustCompile(`(?i)context window exceeded`),                                                        // LiteLLM
	regexp.MustCompile(`(?i)input token count.*exceeds the maximum`),                                         // Google Gemini
	regexp.MustCompile(`(?i)maximum prompt length is \d+`),                                                   // xAI
	regexp.MustCompile(`(?i)reduce the length of the messages`),                                              // Groq
	regexp.MustCompile(`(?i)maximum context length is \d+ tokens`),                                           // OpenRouter
	regexp.MustCompile(`(?i)exceeds (?:the )?maximum allowed input length of [\d,]+ tokens?`),                // OpenRouter/Poolside
	regexp.MustCompile(`(?i)input \(\d+ tokens\) is longer than the model'?s context length \(\d+ tokens\)`), // Together AI
	regexp.MustCompile(`(?i)exceeds the limit of \d+`),                                                       // GitHub Copilot
	regexp.MustCompile(`(?i)exceeds the available context size`),                                             // llama.cpp
	regexp.MustCompile(`(?i)greater than the context length`),                                                // LM Studio
	regexp.MustCompile(`(?i)context window exceeds limit`),                                                   // MiniMax
	regexp.MustCompile(`(?i)exceeded model token limit`),                                                     // Kimi
	regexp.MustCompile(`(?i)too large for model with \d+ maximum context length`),                            // Mistral
	regexp.MustCompile(`(?i)prompt has [\d,]+ tokens?, but the configured context size is [\d,]+ tokens?`),   // DS4
	regexp.MustCompile(`(?i)model_context_window_exceeded`),                                                  // z.ai
	regexp.MustCompile(`(?i)prompt too long; exceeded (?:max )?context length`),                              // Ollama
	regexp.MustCompile(`(?i)range of input length should be`),                                                // DashScope / Qwen
	regexp.MustCompile(`(?i)context[_ ]length[_ ]exceeded`),
	regexp.MustCompile(`(?i)too many tokens`),
	regexp.MustCompile(`(?i)token limit exceeded`),
	regexp.MustCompile(`(?i)^(?:[\w -]+ API error \(413\):|413(?:\s|:|$))`),
	regexp.MustCompile(`(?i)^HTTP 413(?:\s|:|$)`),
}

var nonOverflowPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(Throttling error|Service unavailable):`),
	regexp.MustCompile(`(?i)rate limit`),
	regexp.MustCompile(`(?i)too many requests`),
}

func IsContextOverflow(m *AssistantMessage, contextWindow int) bool {
	if m == nil {
		return false
	}
	if m.StopReason == StopReasonError && m.ErrorMessage != "" && !matchAny(nonOverflowPatterns, m.ErrorMessage) &&
		matchAny(overflowPatterns, m.ErrorMessage) {
		return true
	}
	input := m.Usage.Input + m.Usage.CacheRead + m.Usage.CacheWrite
	if contextWindow > 0 && m.StopReason == StopReasonStop && input > contextWindow {
		return true
	}
	if contextWindow > 0 && m.StopReason == StopReasonLength && m.Usage.Output == 0 && float64(input) >= float64(contextWindow)*0.99 {
		return true
	}
	return false
}

// A gateway can reject the wire size even below the model's token limit.
func IsRequestTooLarge(m *AssistantMessage) bool {
	return m != nil && m.StopReason == StopReasonError && strings.HasPrefix(m.ErrorMessage, "OpenAI Responses HTTP 413:")
}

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
