package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

type blockingOpenStore struct {
	*stubStore
	entered chan struct{}
	resume  chan struct{}
	started sync.Once
	deleted chan struct{}
}

func (s *blockingOpenStore) Open(id string) (StoredSession, error) {
	if id == "slow" {
		s.started.Do(func() { close(s.entered) })
		<-s.resume
	}
	return s.stubStore.Open(id)
}

func (s *blockingOpenStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.saved, id)
	close(s.deleted)
	return nil
}

func newBlockingOpenServer(t *testing.T) (*Server, *blockingOpenStore, func()) {
	t.Helper()
	store := &blockingOpenStore{
		stubStore: &stubStore{
			opened: map[string]int{},
			saved: map[string]StoredInfo{
				"slow": {ID: "slow"}, "fast": {ID: "fast"}, "other": {ID: "other"},
			},
		},
		entered: make(chan struct{}), resume: make(chan struct{}), deleted: make(chan struct{}),
	}
	resume := sync.OnceFunc(func() { close(store.resume) })
	t.Cleanup(resume)
	return New(Options{Store: store, Token: "secret", Addr: "127.0.0.1:8080"}), store, resume
}

func sessionRequest(s *Server, method, id string) <-chan int {
	return sessionRequestBody(s, method, id, "")
}

func sessionRequestBody(s *Server, method, route, body string) <-chan int {
	result := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080/api/sessions/"+route, strings.NewReader(body))
		req.Header.Set("X-Gopi-Token", "secret")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		result <- w.Code
	}()
	return result
}

type waitingCompactRunner struct {
	noopRunner
	waiting chan struct{}
}

func (r *waitingCompactRunner) Compact(ctx context.Context, _ string, _ protocol.RunIO) error {
	<-ctx.Done()
	return ctx.Err()
}

func (r *waitingCompactRunner) Steer(string, []ai.ImageContent) error {
	close(r.waiting)
	return protocol.ErrNotRunning
}

func (r *waitingCompactRunner) FollowUp(text string, images []ai.ImageContent) error {
	return r.Steer(text, images)
}

func TestQueueWaitingForCompactionAllowsDeleteCheckAndAbort(t *testing.T) {
	runner := &waitingCompactRunner{waiting: make(chan struct{})}
	srv := New(Options{Token: "secret", Addr: "127.0.0.1:8080"})
	sess := newSession(StoredSession{ID: "s", Runner: runner}, nil, false)
	srv.sessions[sess.ID] = sess
	t.Cleanup(sess.Abort)
	expectSessionStatus(t, sessionRequest(srv, http.MethodPost, "s/compact"), http.StatusAccepted)
	queued := sessionRequestBody(srv, http.MethodPost, "s/steer", `{"text":"queued"}`)
	select {
	case <-runner.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("queue did not reach the running compaction")
	}
	expectSessionStatus(t, sessionRequest(srv, http.MethodDelete, "s"), http.StatusConflict)
	expectSessionStatus(t, sessionRequest(srv, http.MethodPost, "s/abort"), http.StatusAccepted)
	expectSessionStatus(t, queued, http.StatusAccepted)
}

func expectSessionStatus(t *testing.T, result <-chan int, want int) {
	t.Helper()
	select {
	case got := <-result:
		if got != want {
			t.Fatalf("status = %d, want %d", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("request blocked, wanted status %d", want)
	}
}

func waitForOpen(t *testing.T, store *blockingOpenStore) {
	t.Helper()
	select {
	case <-store.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cold open did not enter the store")
	}
}

func TestColdOpenIsCoalescedAndDoesNotBlockOtherSessions(t *testing.T) {
	srv, store, resume := newBlockingOpenServer(t)
	expectSessionStatus(t, sessionRequest(srv, http.MethodGet, "fast"), http.StatusOK)
	var requests [8]<-chan int
	for i := range requests {
		requests[i] = sessionRequest(srv, http.MethodGet, "slow")
	}
	waitForOpen(t, store)
	expectSessionStatus(t, sessionRequest(srv, http.MethodGet, "fast"), http.StatusOK)
	expectSessionStatus(t, sessionRequest(srv, http.MethodGet, "other"), http.StatusOK)
	resume()
	for _, result := range requests {
		expectSessionStatus(t, result, http.StatusOK)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if got := store.opened["slow"]; got != 1 {
		t.Fatalf("cold session opened %d times, want 1", got)
	}
}

func TestDeleteWaitsForSameSessionColdOpen(t *testing.T) {
	srv, store, resume := newBlockingOpenServer(t)
	opened := sessionRequest(srv, http.MethodGet, "slow")
	waitForOpen(t, store)
	deleted := sessionRequest(srv, http.MethodDelete, "slow")
	deadline := time.Now().Add(3 * time.Second)
	for {
		srv.mu.Lock()
		waiting := srv.sessionGates["slow"].refs == 2
		srv.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("delete did not acquire a reference to the cold session gate")
		}
		runtime.Gosched()
	}
	select {
	case <-store.deleted:
		t.Fatal("store deleted the session while Open was blocked")
	default:
	}
	resume()
	expectSessionStatus(t, opened, http.StatusOK)
	expectSessionStatus(t, deleted, http.StatusNoContent)
	expectSessionStatus(t, sessionRequest(srv, http.MethodGet, "slow"), http.StatusNotFound)
}
