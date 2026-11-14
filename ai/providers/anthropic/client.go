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
		t := newTranslator(out, emit)

		err := c.run(ctx, model, conv, opts, out, t)
		t.flushOpen()
		if err == nil {
			err = t.finish()
		}
		if err == nil && ctx.Err() != nil {
			err = errors.New("Request was aborted")
		}
		if err != nil {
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
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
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
var _ ai.Provider = (*Client)(nil)
