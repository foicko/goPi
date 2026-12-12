package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"gopi/ai"
)

const DefaultBaseURL = "https://api.openai.com/v1"

type Client struct {
	APIKey     string
	HTTPClient *http.Client
}

var _ ai.Provider = (*Client)(nil)

func (c *Client) Stream(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
	return ai.NewEventStream(ctx, func(ctx context.Context, emit func(ai.Event) bool) *ai.AssistantMessage {
		out := &ai.AssistantMessage{
			Content:   []ai.Content{},
			API:       ai.APIOpenAIResponses,
			Provider:  model.Provider,
			Model:     model.ID,
			Timestamp: time.Now().UnixMilli(),
		}
		t := newTranslator(out, emit)
		start := time.Now()
		log := requestStats{stage: "prepare"}
		err := c.run(ctx, model, conv, opts, out, t, &log)
		t.flushOpen()
		if err == nil {
			err = t.finish()
		}
		if err == nil && ctx.Err() != nil {
			err = errors.New("Request was aborted")
		}
		if err == nil {
			log.stage = "complete"
		}
		slog.Info("openai responses request", "provider", model.Provider, "model", model.ID,
			"request_bytes", log.bytes, "http_status", log.status, "stage", log.stage,
			"duration_ms", time.Since(start).Milliseconds())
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

type requestStats struct {
	stage  string
	status int
	bytes  int
}

func (c *Client) run(ctx context.Context, model ai.Model, conv ai.Context, opts ai.StreamOptions, out *ai.AssistantMessage, t *translator, log *requestStats) error {
	if c.APIKey == "" {
		return errors.New("No API key for provider: " + or(model.Provider, "openai"))
	}
	body, err := json.Marshal(buildRequest(model, conv, opts))
	if err != nil {
		return err
	}
	log.bytes = len(body)
	if opts.OnRequest != nil {
		opts.OnRequest(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(model.BaseURL), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+c.APIKey)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	log.stage = "response_headers"
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	log.status = resp.StatusCode

	if resp.StatusCode != http.StatusOK {
		log.stage = "http_error"
		out.RetryAfter = ai.RetryAfterHeader(resp.Header)
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusRequestEntityTooLarge {
			return fmt.Errorf("OpenAI Responses HTTP 413: request too large (%d bytes); reduce attachments or compact the conversation", log.bytes)
		}
		return errors.New(parseErrorBody(resp.StatusCode, data))
	}

	log.stage = "response_stream"
	header := *out
	header.Content = nil
	t.push(ai.Event{Type: ai.EventStart, Message: &header})
	if t.cancelled {
		return context.Cause(ctx)
	}
	return t.translate(ctx, resp.Body)
}

func Endpoint(baseURL string) string {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return strings.TrimRight(baseURL, "/") + "/responses"
}
