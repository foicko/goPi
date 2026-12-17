package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"gopi/ai"
	"gopi/ai/providers/internal/streamhttp"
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
		return streamhttp.Finish(ctx, out, err, emit)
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
	version := c.Version
	if version == "" {
		version = DefaultVersion
	}
	url := strings.TrimRight(baseURL, "/") + "/v1/messages"
	resp, err := streamhttp.Post(ctx, c.HTTPClient, url, body, http.Header{"X-Api-Key": {c.APIKey}, "Anthropic-Version": {version}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		data := streamhttp.ErrorBody(resp, out)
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
