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
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(timeout, func() { cancel(context.DeadlineExceeded) })
	resp, err := client.Do(req.WithContext(ctx))
	timer.Stop()
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		cancel(nil)
		return nil, err
	}
	resp.Body = &idleReader{ctx: ctx, ReadCloser: resp.Body, cancel: cancel, timeout: timeout}
	return resp, nil
}

type idleReader struct {
	io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	timeout time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	timer := time.AfterFunc(r.timeout, func() { r.cancel(context.DeadlineExceeded) })
	n, err := r.ReadCloser.Read(p)
	timer.Stop()
	if cause := context.Cause(r.ctx); cause != nil {
		err = cause
	}
	return n, err
}
func (r *idleReader) Close() error { r.cancel(nil); return r.ReadCloser.Close() }

// Discovery credentials belong only to the requested endpoint.
var ModelListClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
