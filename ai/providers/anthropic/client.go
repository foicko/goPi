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
	DefaultBaseURL = "https://api.anthropic.com"
	DefaultVersion = "2026-10-21"
)

type Client struct {
	APIKey     string
	Version    string
	HTTPClient *http.Client
}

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
		out.RetryAfter = ai.RetryAfterHeader(resp.Header)
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return errors.New(parseErrorBody(resp.StatusCode, data))
	}

	header := *out
	header.Content = nil
	t.push(ai.Event{Type: ai.EventStart, Message: &header})
	if t.cancelled {
		return context.Cause(ctx)
	}
	return t.translate(ctx, resp.Body)
}

var _ ai.Provider = (*Client)(nil)
