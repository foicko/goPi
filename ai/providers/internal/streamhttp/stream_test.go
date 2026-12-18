package streamhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gopi/ai"
)

func TestIdleTimeout(t *testing.T) {
	for _, body := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if body {
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}))
		defer s.Close()
		req, _ := http.NewRequestWithContext(t.Context(), "GET", s.URL, nil)
		resp, err := doStream(s.Client(), req, 500*time.Millisecond)
		if body {
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			_, err = resp.Body.Read(make([]byte, 10))
		}
		if !errors.Is(err, context.DeadlineExceeded) || !ai.IsRetryableAssistantError(&ai.AssistantMessage{StopReason: ai.StopReasonError, ErrorMessage: err.Error()}) {
			t.Fatalf("body=%v: %v", body, err)
		}
	}
}

func TestUserCancellationIsNotTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1", nil)
	_, err := doStream(http.DefaultClient, req, time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
