package ai

import (
	"testing"
	"time"
)

func TestRetryDelay(t *testing.T) {
	p := RetryPolicy{BaseDelay: 2 * time.Second}
	for attempt, want := range map[int]time.Duration{1: 2 * time.Second, 2: 4 * time.Second, 3: 8 * time.Second, 6: 60 * time.Second, 200: 60 * time.Second} {
		if got := RetryDelay(p, attempt); got != want {
			t.Errorf("attempt %d: got %v, want %v", attempt, got, want)
		}
	}
	if got := RetryDelay(RetryPolicy{BaseDelay: time.Second, MaxDelay: 3 * time.Second}, 3); got != 3*time.Second {
		t.Errorf("cap: got %v", got)
	}
}

func TestIsRetryableAssistantError(t *testing.T) {
	cases := map[string]bool{
		"HTTP 529 overloaded_error: Overloaded":                                                                       true,
		"HTTP 429 rate_limit_error: Number of request tokens exceeded":                                                true,
		"HTTP 503 api_error: Service Unavailable":                                                                     true,
		`Post "https://api.deepseek.com/anthropic/v1/messages": dial tcp: lookup api.deepseek.com: no such host`:      true,
		"read tcp 10.0.0.2:5050->1.2.3.4:443: wsarecv: An existing connection was forcibly closed (connection reset)": true,
		"unexpected EOF": true,
		// 状态码必须是独立的数字，不能是 request id 的一部分
		"HTTP 400 invalid_request_error: request req_14290 is malformed": false,
		// 额度用完：不重试
		"HTTP 429 insufficient_quota: You exceeded your current quota": false,
		"HTTP 401 authentication_error: invalid x-api-key":             false,
		"": false,
	}
	for msg, want := range cases {
		m := &AssistantMessage{StopReason: StopReasonError, ErrorMessage: msg}
		if got := IsRetryableAssistantError(m); got != want {
			t.Errorf("%q: got %v, want %v", msg, got, want)
		}
	}
	if IsRetryableAssistantError(&AssistantMessage{StopReason: StopReasonAborted, ErrorMessage: "HTTP 529"}) {
		t.Error("aborted messages must not be retried")
	}
}
