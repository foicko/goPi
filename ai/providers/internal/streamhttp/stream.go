package streamhttp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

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
	return doStream(client, req, 3*time.Minute)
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

// Limit waits for headers and each individual body read, not total generation time.
func doStream(client *http.Client, req *http.Request, timeout time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(timeout, cancel)
	resp, err := client.Do(req.WithContext(ctx))
	timer.Stop()
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &idleReader{ReadCloser: resp.Body, cancel: cancel, timeout: timeout}
	return resp, nil
}

type idleReader struct {
	io.ReadCloser
	cancel  context.CancelFunc
	timeout time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	timer := time.AfterFunc(r.timeout, r.cancel)
	defer timer.Stop()
	return r.ReadCloser.Read(p)
}
func (r *idleReader) Close() error { r.cancel(); return r.ReadCloser.Close() }
