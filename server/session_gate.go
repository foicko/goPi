package server

import (
	"context"
	"net/http"
	"sync"
)

// A gate serializes loading and mutating one session. Its references also pin
// the instance in the cache until the request or SSE registration finishes.
type sessionGate struct {
	mu   sync.Mutex
	refs int // guarded by Server.mu
}

type sessionLease struct {
	server *Server
	id     string
	gate   *sessionGate
	locked bool
}

func (s *Server) acquireSession(id string) *sessionLease {
	s.mu.Lock()
	gate := s.sessionGates[id]
	if gate == nil {
		gate = &sessionGate{}
		s.sessionGates[id] = gate
	}
	gate.refs++
	s.mu.Unlock()
	gate.mu.Lock()
	return &sessionLease{server: s, id: id, gate: gate, locked: true}
}

func (l *sessionLease) unlock() {
	if l.locked {
		l.locked = false
		l.gate.mu.Unlock()
	}
}

func (l *sessionLease) waitForRun(ctx context.Context, sess *Session, done <-chan struct{}) error {
	// Abort and DELETE must be able to reach the running session while a
	// queued request waits for it to settle.
	l.unlock()
	if err := waitForRun(ctx, done); err != nil {
		return err
	}
	l.gate.mu.Lock()
	l.locked = true
	l.server.mu.Lock()
	current := l.server.sessions[l.id]
	l.server.mu.Unlock()
	if current != sess {
		return ErrSessionNotFound
	}
	return nil
}

func (l *sessionLease) release() {
	if l.gate == nil {
		return
	}
	l.unlock()
	s := l.server
	s.mu.Lock()
	l.gate.refs--
	if l.gate.refs == 0 {
		delete(s.sessionGates, l.id)
		s.evictIdleLocked("")
	}
	s.mu.Unlock()
	l.gate = nil
}

func (s *Server) requestSession(w http.ResponseWriter, id string) *Session {
	sess, err := s.session(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
	} else if sess == nil {
		writeError(w, http.StatusNotFound, "no such session")
	}
	return sess
}
