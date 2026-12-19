package ai

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type RetryPolicy struct {
	Enabled    bool
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

const DefaultMaxAgentRetryDelay = 60 * time.Second

var DefaultRetryPolicy = RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: 2 * time.Second, MaxDelay: DefaultMaxAgentRetryDelay}

func RetryDelay(p RetryPolicy, attempt int) time.Duration {
	limit := p.MaxDelay
	if limit <= 0 {
		limit = DefaultMaxAgentRetryDelay
	}
	d := p.BaseDelay
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= limit || d <= 0 {
			return limit
		}
	}
	return min(d, limit)
}

type Header interface {
	Get(key string) string
}

func retryDuration(n int, unit time.Duration) time.Duration {
	if int64(n) > math.MaxInt64/int64(unit) {
		return math.MaxInt64
	}
	return time.Duration(n) * unit
}

func RetryAfterHeader(headers Header) time.Duration {
	if ms, err := strconv.Atoi(headers.Get("Retry-After-Ms")); err == nil && ms > 0 {
		return retryDuration(ms, time.Millisecond)
	}
	value := headers.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return retryDuration(seconds, time.Second)
	}
	if date, ok := parseHTTPDate(value); ok {
		return max(0, time.Until(date))
	}
	return 0
}

var httpDateLayouts = []string{
	"Mon, 02 Jan 2006 15:04:05 GMT",
	time.RFC850,
	time.ANSIC,
}

func parseHTTPDate(value string) (time.Time, bool) {
	for _, layout := range httpDateLayouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func AssistantRetryDelay(p RetryPolicy, attempt int, m *AssistantMessage) (time.Duration, bool) {
	if m.RetryAfter <= 0 {
		return RetryDelay(p, attempt), true
	}
	limit := p.MaxDelay
	if limit <= 0 {
		limit = DefaultMaxAgentRetryDelay
	}
	return m.RetryAfter, m.RetryAfter <= limit
}

var nonRetryableProviderLimitErrorPattern = regexp.MustCompile(`(?i)` + join(
	`^OpenAI Responses HTTP 413:`,
	`GoUsageLimitError`,
	`FreeUsageLimitError`,
	`Monthly usage limit reached`,
	`available balance`,
	`insufficient_quota`,
	`out of budget`,
	`quota exceeded`,
	`billing`,
	`subscription_sharing_usage_limit_exceeded`,
	`subscription_sharing_workplace_individual_usage_limit_exceeded`,
	`"code"\s*:\s*"?1308(?:[^0-9]|$)`,
))

var retryableProviderErrorPattern = regexp.MustCompile(`(?i)` + join(
	`overloaded`,
	`server_busy`,
	`servers are currently busy`,
	`currently experiencing high demand`,
	`model is at capacity`,
	`rate.?limit`,
	`too many requests`,
	`(?:^|\bHTTP\s+|API error \()(?:408|429|500|502|503|504|520|522|524|529)\b`,
	`service.?(?:is.?)?(?:temporarily.?)?unavailable`,
	`server.?error`,
	`internal.?error`,
	`provider.?returned.?(?:an.?)?error`,
	`exceeded request buffer limit while retrying upstream`,
	`unable to forward upstream`,
	`upstream.?request.?failed`,
	`upstream_stream_read_error`,
	`stream was interrupted`,
	`http/?2 stream failed`,
	`network.?error`,
	`connection.?error`,
	`connection.?refused`,
	`connection.?lost`,
	`connection.?closed`,
	`other side closed`,
	`fetch failed`,
	`request to \S+ failed, reason:`,
	`getaddrinfo`,
	`ENOTFOUND`,
	`EAI_AGAIN`,
	`upstream.?connect`,
	`reset before headers`,
	`socket hang up`,
	`socket connection was closed`,
	`timed? out`,
	`timeout`,
	`context deadline exceeded`,
	`terminated`,
	`websocket.?closed`,
	`websocket.?error`,
	`ended without`,
	`stream ended before message_stop`,
	`stream ended before a terminal response event`,
	`http2 request did not get a response`,
	`stream disconnected before completion`,
	`cut short after the reply had begun`,
	`pending stream has been canceled`,
	`retry delay`,
	`you can retry your request`,
	`try your request again`,
	`please retry your request`,
	`ResourceExhausted`,
	`subscription_sharing_usage_unavailable`,
	`subscription_sharing_user_unavailable`,
	`no such host`,
	`connection reset`,
	`broken pipe`,
	`unexpected EOF`,
	`TLS handshake`,
))

func join(patterns ...string) string { return strings.Join(patterns, "|") }

func IsRetryableAssistantError(m *AssistantMessage) bool {
	if m == nil || m.StopReason != StopReasonError || m.ErrorMessage == "" {
		return false
	}
	if nonRetryableProviderLimitErrorPattern.MatchString(m.ErrorMessage) {
		return false
	}
	return retryableProviderErrorPattern.MatchString(m.ErrorMessage)
}

type RetryCallbacks struct {
	OnRetryScheduled    func(attempt, maxAttempts int, delay time.Duration, errorMessage string)
	OnRetryAttemptStart func()
	OnRetryFinished     func(success bool, attempt int, finalError string)
}

func RetryAssistantCall(ctx context.Context, produce func() *AssistantMessage, policy RetryPolicy, cb RetryCallbacks) *AssistantMessage {
	maxAttempts := 0
	if policy.Enabled {
		maxAttempts = policy.MaxRetries
	}
	attempt := 0
	lastErr := ""
	finish := func(success bool, final string) {
		if attempt > 0 && cb.OnRetryFinished != nil {
			cb.OnRetryFinished(success, attempt, final)
		}
	}
	for {
		resp := produce()
		switch {
		case resp.StopReason == StopReasonAborted:
			finish(false, "")
			return resp
		case resp.StopReason != StopReasonError:
			finish(true, "")
			return resp
		case attempt >= maxAttempts || !IsRetryableAssistantError(resp):
			finish(false, resp.ErrorMessage)
			return resp
		}
		attempt++
		lastErr = resp.ErrorMessage
		if lastErr == "" {
			lastErr = "Unknown error"
		}
		delay, ok := AssistantRetryDelay(policy, attempt, resp)
		if !ok {
			attempt--
			finish(false, lastErr)
			return resp
		}
		if cb.OnRetryScheduled != nil {
			cb.OnRetryScheduled(attempt, maxAttempts, delay, lastErr)
		}
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			finish(false, lastErr)
			aborted := *resp
			aborted.StopReason, aborted.ErrorMessage = StopReasonAborted, ""
			return &aborted
		}
		if cb.OnRetryAttemptStart != nil {
			cb.OnRetryAttemptStart()
		}
	}
}
