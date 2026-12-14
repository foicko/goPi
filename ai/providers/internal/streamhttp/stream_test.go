package streamhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIdleReadCancelled(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer s.Close()
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.URL, nil)
	resp, err := doStream(s.Client(), req, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err = resp.Body.Read(make([]byte, 10)); err == nil {
		t.Fatal("idle read succeeded")
	}
}
