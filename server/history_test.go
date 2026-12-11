package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/protocol"
	"gopi/session"
)

type historyTestRunner struct {
	protocol.Runner
	*session.Manager
}

func TestWindowHistoryAndImageRoutes(t *testing.T) {
	manager := session.InMemory(t.TempDir())
	image := ai.ImageContent{MimeType: "image/png", Data: "AQID"}
	add := func(message ai.Message) string {
		t.Helper()
		id, err := manager.AppendMessage(message)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := add(&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "page one"}}})
	assistant := add(&ai.AssistantMessage{Content: []ai.Content{ai.ToolCall{ID: "read", Name: "read"}}})
	result := add(&ai.ToolResultMessage{ToolCallID: "read", Content: []ai.Content{image}})
	for i := 0; i < historyPageSize-1; i++ {
		add(&ai.UserMessage{Timestamp: int64(i) + 100})
	}
	runner := historyTestRunner{Manager: manager}
	srv := New(Options{Token: "test"})
	sess := newSession(StoredSession{ID: "saved", Runner: runner, History: manager.Transcript()}, nil, true)
	srv.sessions[sess.ID] = sess
	handler := srv.Handler()

	window, _, closeWindow := sess.subscribe(0, true)
	defer closeWindow()
	if len(window) != 1 || window[0].ID != 1 {
		t.Fatalf("window = %v", window)
	}
	var snapshot struct {
		Before   string            `json:"before"`
		IDs      []string          `json:"messageIds"`
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(window[0].Event, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.IDs) != historyPageSize+1 || snapshot.Before != assistant || snapshot.IDs[1] != result ||
		strings.Contains(string(snapshot.Messages[1]), image.Data) || !strings.Contains(string(snapshot.Messages[1]), "/history/images/") {
		t.Fatalf("window split the tool group or inlined its image: %+v", snapshot)
	}
	legacy, _, closeLegacy := sess.subscribe(0, false)
	defer closeLegacy()
	if len(legacy) != 1 || len(legacy[0].legacySnapshot.Messages) != historyPageSize+2 {
		t.Fatal("legacy subscription lost its full snapshot")
	}

	get := func(path, token, etag string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.Header.Set("X-Gopi-Token", token)
		req.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	if older := get("/api/sessions/saved/history?before="+assistant, "test", ""); older.Code != 200 ||
		!strings.Contains(older.Body.String(), fmt.Sprintf(`"messageIds":[%q]`, first)) {
		t.Fatalf("older page: %d %s", older.Code, older.Body)
	}
	path := "/api/sessions/saved/history/images/" + result + "/0"
	if denied := get(path, "", ""); denied.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous image request = %d", denied.Code)
	}
	response := get(path, "test", "")
	if response.Code != 200 || response.Body.String() != "\x01\x02\x03" || response.Header().Get("Content-Type") != image.MimeType {
		t.Fatalf("image: %d %q", response.Code, response.Body.String())
	}
	if cached := get(path, "test", response.Header().Get("ETag")); cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatalf("conditional image request = %d", cached.Code)
	}

	sess.mu.Lock()
	_, cancel := sess.startLocked()
	sess.emitLocked(protocol.AgentSettledEvent{})
	sess.mu.Unlock()
	defer cancel()
	active, _, closeActive := sess.subscribe(0, true)
	defer closeActive()
	if len(active) != 2 || !active[0].isSnapshot || active[0].ID != 1 || active[1].ID != 2 {
		t.Fatalf("active subscription did not replay after the checkpoint: %v", active)
	}
	resume, _, closeResume := sess.subscribe(1, true)
	defer closeResume()
	if len(resume) != 1 || resume[0].ID != 2 {
		t.Fatalf("resume = %v", resume)
	}
}
