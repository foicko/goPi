package streamhttp

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"gopi/ai"
)

func Post(ctx context.Context, client *http.Client, url string, body []byte, headers http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

func ErrorBody(resp *http.Response, out *ai.AssistantMessage) []byte {
	out.RetryAfter = ai.RetryAfterHeader(resp.Header)
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return body
}

func Finish(ctx context.Context, out *ai.AssistantMessage, err error, emit func(ai.Event) bool) *ai.AssistantMessage {
	kind := ai.EventDone
	switch {
	case ctx.Err() != nil:
		kind = ai.EventError
		out.StopReason = ai.StopReasonAborted
		out.ErrorMessage = "Request was aborted"
	case err != nil:
		kind = ai.EventError
		out.StopReason = ai.StopReasonError
		out.ErrorMessage = err.Error()
	}
	emit(ai.Event{Type: kind, Reason: out.StopReason, Message: out})
	return out
}
