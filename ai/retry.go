package ai

// 对应 pi 的 packages/ai/src/utils/retry.ts：判断一次失败的回复值不值得重试，以及每次重试前等多久。
//
//	RetryPolicy               ← RetryPolicy
//	DefaultMaxAgentRetryDelay ← DEFAULT_MAX_AGENT_RETRY_DELAY_MS
//	RetryDelay                ← retryDelayMs
//	IsRetryableAssistantError ← isRetryableAssistantError
//	RetryAfterHeader          ← utils/provider-retry.ts 的 getRetryDelayMs（只取服务端给的等待时间）
//	Header / parseHTTPDate    ← goPi 自己的：代替 http.Header 和 http.ParseTime，让 ai 不依赖 net/http
//	AssistantRetryDelay       ← （goPi 的组合）服务端给了等待时间就用它，否则 retryDelayMs
//
// 这里只有"判断"和"算延迟"，不负责真正去重试：重试的循环在 coding.AgentSession 里（pi 的 agent-session.ts），
// 因为重试要重新跑整个回合，还要发事件让界面显示"正在重试"，这些都不是 ai 层的事。
//	RetryCallbacks            ← RetryCallbacks
//	RetryAssistantCall        ← retryAssistantCall（给压缩时的总结请求这类单次调用用的重试循环）

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RetryPolicy 是自动重试的策略（pi 的 RetryPolicy，对应设置里的 retry 段）。
type RetryPolicy struct {
	Enabled bool
	// MaxRetries 是最多重试几次（0 = 不重试）。第一次请求不算重试。
	MaxRetries int
	// BaseDelay 是第一次重试前等待的时间；之后每次翻倍：BaseDelay * 2^(attempt-1)。
	BaseDelay time.Duration
	// MaxDelay 是每次等待的上限；0 表示用 DefaultMaxAgentRetryDelay。
	MaxDelay time.Duration
}

// DefaultMaxAgentRetryDelay 是每次等待的默认上限（pi 的 DEFAULT_MAX_AGENT_RETRY_DELAY_MS，60 秒）。
const DefaultMaxAgentRetryDelay = 60 * time.Second

// DefaultRetryPolicy 是 pi 的默认设置（settings-defaults.ts 的 retry）：开启，最多 3 次，从 2 秒开始翻倍。
var DefaultRetryPolicy = RetryPolicy{Enabled: true, MaxRetries: 3, BaseDelay: 2 * time.Second, MaxDelay: DefaultMaxAgentRetryDelay}

// RetryDelay 返回第 attempt 次重试（从 1 开始）前要等多久（pi 的 retryDelayMs）：指数退避，封顶 MaxDelay。
//
// 为什么要指数退避：429（限流）和 529（过载）说明服务端正忙，立刻重试只会让它更忙；
// 等待时间翻倍，几次之后就给了服务端足够的喘息时间。上限防止等得太久，用户以为程序卡死了。
func RetryDelay(p RetryPolicy, attempt int) time.Duration {
	limit := p.MaxDelay
	if limit <= 0 {
		limit = DefaultMaxAgentRetryDelay
	}
	d := p.BaseDelay
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= limit || d <= 0 { // d <= 0：翻倍溢出了（pi 用 Number.isSafeInteger 防同样的事）
			return limit
		}
	}
	return min(d, limit)
}

// Header 是读响应头要用的那一个方法，*http.Header 满足它。
// 这里不直接用 http.Header：ai 包不依赖 net/http，这样 agent（只 import ai 和 protocol）的依赖里也没有 net/http。
// 发 HTTP 请求的是 ai/providers/* 里的客户端，它们把 resp.Header 原样传进来。
type Header interface {
	Get(key string) string
}

// RetryAfterHeader 对应 pi 的 getRetryDelayMs，读取服务端给出的等待时间：
// 先看 Retry-After-Ms（毫秒），再看 Retry-After（秒数，或者 HTTP 日期）。都没有或解析不了时返回 0。
func RetryAfterHeader(headers Header) time.Duration {
	if ms, err := strconv.Atoi(headers.Get("Retry-After-Ms")); err == nil && ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	value := headers.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if date, ok := parseHTTPDate(value); ok {
		return max(0, time.Until(date))
	}
	return 0
}

// httpDateLayouts 是 HTTP 日期允许的三种写法（RFC 9110 第 5.6.7 节），和 net/http 的 ParseTime 认的一样：
// IMF-fixdate（现在的标准写法），以及两种过时但仍要接受的 RFC 850 和 asctime 写法。
var httpDateLayouts = []string{
	"Mon, 02 Jan 2006 15:04:05 GMT", // net/http 的 TimeFormat
	time.RFC850,
	time.ANSIC,
}

// parseHTTPDate 是 net/http 的 ParseTime 的手写版（为了不 import net/http，见 Header 的注释）。
func parseHTTPDate(value string) (time.Time, bool) {
	for _, layout := range httpDateLayouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// AssistantRetryDelay 算第 attempt 次重试前等多久：响应带了 Retry-After 就照它等，否则指数退避（RetryDelay）。
// pi 在 provider 层（retryProviderRequest）遵守 Retry-After，服务端要求的等待超过上限时直接报错；
// goPi 的 provider 不自己重试，所以放到会话层的重试里，同样在超过 MaxDelay 时返回 ok=false、不再重试。
func AssistantRetryDelay(p RetryPolicy, attempt int, m *AssistantMessage) (time.Duration, bool) {
	if m.RetryAfter == 0 {
		return RetryDelay(p, attempt), true
	}
	limit := p.MaxDelay
	if limit <= 0 {
		limit = DefaultMaxAgentRetryDelay
	}
	return m.RetryAfter, m.RetryAfter <= limit
}

// nonRetryableProviderLimitErrorPattern 是"额度、账单用完了"这类错误（pi 的 NON_RETRYABLE_PROVIDER_LIMIT_ERROR_PATTERN）。
// 它们常常也是 HTTP 429，但几小时内都不会恢复，重试只是白等，所以先排除。
// 每一项和 pi 的列表一一对应，注释保留了 pi 写下的出处。
var nonRetryableProviderLimitErrorPattern = regexp.MustCompile(`(?i)` + join(
	`^OpenAI Responses HTTP 413:`,
	// OpenCode Go / 免费档的额度用完（429 的 JSON 错误类型）
	`GoUsageLimitError`,
	`FreeUsageLimitError`,
	`Monthly usage limit reached`,
	`available balance`,
	// 通用的额度、预算、账单用完；insufficient_quota 是 OpenAI 的错误码
	`insufficient_quota`,
	`out of budget`,
	`quota exceeded`,
	`billing`,
	// ChatGPT 订阅的共享额度用完（几小时后才恢复）
	`subscription_sharing_usage_limit_exceeded`,
	`subscription_sharing_workplace_individual_usage_limit_exceeded`,
	// 智谱 Z.ai 的错误码 1308：套餐额度用完，以 HTTP 429 返回
	`"code"\s*:\s*"?1308(?:[^0-9]|$)`,
))

// retryableProviderErrorPattern 是临时性的错误（pi 的 RETRYABLE_PROVIDER_ERROR_PATTERN）：过载、限流、5xx、网络断开、流提前结束……
//
// Go 的 regexp（RE2）不支持后行断言 (?<!...)。pi 用 (?<![a-z0-9])429(?![a-z0-9]) 保证状态码不是更长的数字
// （例如请求 id 或字节数）的一部分；这里改写成 (?:^|[^a-z0-9])…(?:[^a-z0-9]|$)，效果相同。
// goPi 加了两处：状态码里多一个 529（Anthropic 的"过载"，pi 靠 overloaded 这个词也能匹配到，写上更直接）；
// 最后几项（no such host 等）是 Go 的 net/http 报网络错误的说法，pi（Node）的说法不一样。
var retryableProviderErrorPattern = regexp.MustCompile(`(?i)` + join(
	// 通用的负载、HTTP 状态码、服务端临时故障
	`overloaded`,
	`server_busy`,
	`servers are currently busy`,
	`currently experiencing high demand`,
	`model is at capacity`,
	`rate.?limit`,
	`too many requests`,
	`(?:^|[^a-z0-9])(?:429|500|502|503|504|520|524|529)(?:[^a-z0-9]|$)`,
	`service.?(?:is.?)?(?:temporarily.?)?unavailable`,
	`server.?error`,
	`internal.?error`,
	// 网关、中转返回的上游故障
	`provider.?returned.?(?:an.?)?error`,
	`exceeded request buffer limit while retrying upstream`,
	`unable to forward upstream`,
	`upstream.?request.?failed`,
	`upstream_stream_read_error`,
	`stream was interrupted`,
	`http/?2 stream failed`,
	// 网络、代理、连接失败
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
	`terminated`,
	`websocket.?closed`,
	`websocket.?error`,
	// 流提前结束
	`ended without`,
	`stream ended before message_stop`,
	`stream ended before a terminal response event`,
	`http2 request did not get a response`,
	`stream disconnected before completion`,
	`cut short after the reply had begun`,
	`pending stream has been canceled`,
	// provider 要求的重试等待超过上限，交给外层的重试策略
	`retry delay`,
	// 流里明确说"可以重试"
	`you can retry your request`,
	`try your request again`,
	`please retry your request`,
	`ResourceExhausted`,
	`subscription_sharing_usage_unavailable`,
	`subscription_sharing_user_unavailable`,
	// goPi 加的：Go 标准库的网络错误
	`no such host`,
	`connection reset`,
	`broken pipe`,
	`unexpected EOF`,
	`TLS handshake`,
))

// join 把模式列表拼成一个"或"的正则（pi 的 buildProviderErrorPattern）。
func join(patterns ...string) string { return strings.Join(patterns, "|") }

// IsRetryableAssistantError 判断一条失败的 assistant 消息是不是"临时性"的错误，值得重新跑这个回合
// （pi 的 isRetryableAssistantError）。
//
// 只看 errorMessage 的文字：provider 把 HTTP 状态码和错误类型都写进了这句话里（例如
// "HTTP 529 overloaded_error: Overloaded"），不同厂商、网关的说法五花八门，所以用一长串模式去匹配。
// 被中断的（aborted）不算：那是用户自己要停。上下文超长也不该重试（要压缩），调用方要先排除它（阶段 5）。
func IsRetryableAssistantError(m *AssistantMessage) bool {
	if m == nil || m.StopReason != StopReasonError || m.ErrorMessage == "" {
		return false
	}
	if nonRetryableProviderLimitErrorPattern.MatchString(m.ErrorMessage) {
		return false
	}
	return retryableProviderErrorPattern.MatchString(m.ErrorMessage)
}

// RetryCallbacks 是 RetryAssistantCall 在每次重试前后调用的回调（pi 的 RetryCallbacks），可以为 nil。
type RetryCallbacks struct {
	// OnRetryScheduled 在每次重试的等待开始前调用，attempt 从 1 开始。
	OnRetryScheduled func(attempt, maxAttempts int, delay time.Duration, errorMessage string)
	// OnRetryAttemptStart 在等待结束、重试的请求发出之前调用。
	OnRetryAttemptStart func()
	// OnRetryFinished 在整轮重试结束时调用一次（成功、次数用完、被中断）。
	OnRetryFinished func(success bool, attempt int, finalError string)
}

// RetryAssistantCall 跑一次"产生一条 assistant 消息"的调用，临时性错误时按策略重试（pi 的 retryAssistantCall）。
// 用于压缩时的总结请求这类单次调用；agent 回合的重试在 coding.AgentSession 里，因为那要重跑整个回合。
//
//   - 成功（不是 error / aborted）：直接返回；
//   - 被中断：直接返回，不重试；
//   - 不是临时性错误，或者次数用完：返回最后一次的错误消息；
//   - 等待重试时 ctx 被取消：返回一条 stopReason 为 aborted 的消息（和 provider 被中断时的形状一样，调用方不用区分）。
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
