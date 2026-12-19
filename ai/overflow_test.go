package ai

import (
	"context"
	"testing"
	"time"
)

func TestIsContextOverflow(t *testing.T) {
	errMsg := func(s string) *AssistantMessage {
		return &AssistantMessage{StopReason: StopReasonError, ErrorMessage: s}
	}
	cases := []struct {
		m      *AssistantMessage
		window int
		want   bool
	}{
		{errMsg("HTTP 400 invalid_request_error: prompt is too long: 213462 tokens > 200000 maximum"), 0, true},
		{errMsg("HTTP 400 invalid_request_error: Input exceeds the model context window. Compact the history and try again."), 0, true},
		{errMsg("Input exceeds the model's context window"), 0, true},
		{errMsg("Your input exceeds the context window of this model"), 0, true},
		{errMsg("HTTP 413 request_too_large: Request exceeds the maximum size"), 0, true},
		{errMsg("This model's maximum context length is 131072 tokens"), 0, true},
		{errMsg("ThrottlingException: Too many tokens, please wait. rate limit"), 0, false},
		{errMsg("HTTP 529 overloaded_error: Overloaded"), 0, false},
		{&AssistantMessage{StopReason: StopReasonStop, Usage: Usage{Input: 900, CacheRead: 200}}, 1000, true},
		{&AssistantMessage{StopReason: StopReasonStop, Usage: Usage{Input: 900}}, 1000, false},
		{&AssistantMessage{StopReason: StopReasonLength, Usage: Usage{Input: 995}}, 1000, true},
	}
	for i, c := range cases {
		if got := IsContextOverflow(c.m, c.window); got != c.want {
			t.Errorf("case %d (%q): got %v, want %v", i, c.m.ErrorMessage, got, c.want)
		}
	}
}

func TestRetryAssistantCall(t *testing.T) {
	replies := []*AssistantMessage{
		{StopReason: StopReasonError, ErrorMessage: "HTTP 529 overloaded_error: Overloaded"},
		{StopReason: StopReasonStop},
	}
	n := 0
	var finished []any
	got := RetryAssistantCall(context.Background(), func() *AssistantMessage { n++; return replies[n-1] },
		RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: time.Millisecond},
		RetryCallbacks{OnRetryFinished: func(ok bool, attempt int, _ string) { finished = append(finished, ok, attempt) }})
	if got.StopReason != StopReasonStop || n != 2 || len(finished) != 2 || finished[0] != true || finished[1] != 1 {
		t.Fatalf("got %v after %d calls, finished %v", got.StopReason, n, finished)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got = RetryAssistantCall(ctx, func() *AssistantMessage { return replies[0] }, RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: time.Hour}, RetryCallbacks{})
	if got.StopReason != StopReasonAborted {
		t.Fatalf("cancelled wait: got %v", got.StopReason)
	}
}

func TestResponses413AndCacheWrite(t *testing.T) {
	for _, m := range []*AssistantMessage{{StopReason: StopReasonError, ErrorMessage: "OpenAI Responses HTTP 413: request too large"}, {StopReason: StopReasonStop, Usage: Usage{Input: 90, CacheWrite: 11}}} {
		if !IsContextOverflow(m, 100) && !IsRequestTooLarge(m) {
			t.Errorf("missed overflow: %+v", m)
		}
	}
}
