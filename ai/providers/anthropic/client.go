package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"gopi/ai"
)

const (
	// DefaultBaseURL 是官方 API 的地址。兼容端点（例如 https://api.deepseek.com/anthropic）放在 Model.BaseURL 里。
	DefaultBaseURL = "https://api.anthropic.com"
	// DefaultVersion 是 anthropic-version 请求头的默认值。
	DefaultVersion = "2026-10-21"
)

// Client 是 Anthropic Messages API 的客户端：net/http 发 POST，自己解析 SSE，不用官方 SDK。
type Client struct {
	APIKey     string
	Version    string       // 为空时用 DefaultVersion
	HTTPClient *http.Client // 为空时用 http.DefaultClient
}

// Stream 发起一次流式请求，立即返回事件流；请求和读取在后台 goroutine 里进行。
//
// 约定（对应 pi 的 StreamFunction Contract）：所有错误——缺 key、网络、HTTP 4xx/5xx、
// 流中途的 error 事件、ctx 取消——都变成一条 StopReason 为 error / aborted 的最终消息，
// 通过 error 事件和 Result() 交给调用方，不会返回 error。已经收到的部分内容和 usage 会保留。
func (c *Client) Stream(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
	return ai.NewEventStream(ctx, func(ctx context.Context, emit func(ai.Event) bool) *ai.AssistantMessage {
		out := &ai.AssistantMessage{
			Content:   []ai.Content{},
			API:       ai.APIAnthropicMessages,
			Provider:  model.Provider,
			Model:     model.ID,
			Timestamp: time.Now().UnixMilli(),
		}
		// out 从一开始就存在，translator 边收边往里写；无论之后在哪一步失败，都能把"已经收到的部分"交出去。
		t := newTranslator(out, emit)

		// 下面是统一的收尾逻辑，把各种结局归成三类：正常结束（done）、被取消（aborted）、出错（error）。
		// 不管 run 在哪一步返回，都要先 flushOpen，把还没结束的块写回 out。
		err := c.run(ctx, model, conv, opts, out, t)
		t.flushOpen()
		if err == nil {
			err = t.finish()
		}
		// 流恰好读完的同时 ctx 被取消了：以取消为准，保证"用户按了中断"总能得到 aborted。
		if err == nil && ctx.Err() != nil {
			err = errors.New("Request was aborted")
		}
		if err != nil {
			// 判断取消要看 ctx.Err()，而不是看 err 的内容：取消时 HTTP 库返回的错误五花八门
			// （"context canceled"、"use of closed network connection"……），ctx.Err() 才是可靠的信号。
			if ctx.Err() != nil {
				out.StopReason = ai.StopReasonAborted
				out.ErrorMessage = "Request was aborted"
			} else {
				out.StopReason = ai.StopReasonError
				out.ErrorMessage = err.Error()
			}
			emit(ai.Event{Type: ai.EventError, Reason: out.StopReason, Message: out})
			return out
		}
		emit(ai.Event{Type: ai.EventDone, Reason: out.StopReason, Message: out})
		return out
	})
}

// run 发请求并把整个响应流交给 translator。返回 nil 表示流正常读完。
func (c *Client) run(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions, out *ai.AssistantMessage, t *translator) error {
	if c.APIKey == "" {
		return errors.New("missing Anthropic API key")
	}
	body, err := json.Marshal(buildRequest(model, conv, opts))
	if err != nil {
		return err
	}
	if opts.OnRequest != nil {
		opts.OnRequest(body)
	}

	baseURL := model.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	// NewRequestWithContext 把 ctx 绑定到请求上：ctx 取消时，连接会被关闭，阻塞中的读取立即返回错误。
	// 这就是"取消沿着 ctx 一路传下去"在 HTTP 这一层的落点。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/messages", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	version := c.Version
	if version == "" {
		version = DefaultVersion
	}
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("anthropic-version", version)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	// 一定要关闭 Body：否则底层的 TCP 连接无法复用，还会泄漏 goroutine。
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		out.RetryAfter = ai.RetryAfterHeader(resp.Header)
		// 错误响应体只读前 64KB：正常的错误 JSON 很小，限制一下防止异常的服务端返回超大内容。
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if opts.OnRawEvent != nil {
			opts.OnRawEvent("http_error", string(data))
		}
		return errors.New(parseErrorBody(resp.StatusCode, data))
	}

	// 响应头到了，发 start。从这里开始的任何错误都会变成 error 事件。
	header := *out
	header.Content = nil
	t.push(ai.Event{Type: ai.EventStart, Message: &header})
	if t.cancelled {
		return context.Cause(ctx)
	}
	return t.translate(ctx, resp.Body, opts.OnRawEvent)
}

// Client 满足 ai.Provider。
// 编译期断言：如果 *Client 的方法签名和 ai.Provider 对不上，这一行会编译失败。
// 不占运行时开销，是 Go 里检查"某类型实现了某接口"的惯用写法。
var _ ai.Provider = (*Client)(nil)
