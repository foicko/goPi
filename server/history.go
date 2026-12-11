package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gopi/ai"
	"gopi/protocol"
	"gopi/session"
)

const historyPageSize = 50

type historyReader interface {
	HistoryEntries() []session.HistoryEntry
	HistoryImage(id string, part int) (ai.ImageContent, bool)
}

type historyPage struct {
	Messages      []any            `json:"messages"`
	MessageIDs    []string         `json:"messageIds"`
	Before        string           `json:"before,omitempty"`
	DurationAfter map[string]int64 `json:"durationAfter,omitempty"`
}

func (s *Session) historyPage(reader historyReader, before string, durations map[int64]int64) (historyPage, bool) {
	entries := reader.HistoryEntries()
	end := len(entries)
	if before != "" {
		for end > 0 && entries[end-1].ID != before {
			end--
		}
		if end == 0 {
			return historyPage{}, false
		}
		end--
	}
	start := max(0, end-historyPageSize)
	for start > 0 && start < end && entries[start].Message.Role() == ai.RoleToolResult {
		start--
	}
	page := historyPage{
		Messages:      make([]any, 0, end-start),
		MessageIDs:    make([]string, 0, end-start),
		DurationAfter: historyDurations(entries, durations, start, end),
	}
	if start > 0 {
		page.Before = entries[start].ID
	}
	for _, entry := range entries[start:end] {
		page.Messages = append(page.Messages, projectHistoryMessage(s.ID, entry))
		page.MessageIDs = append(page.MessageIDs, entry.ID)
	}
	return page, true
}

// Key each duration to the end of its task, even if the task starts on an older page.
func historyDurations(entries []session.HistoryEntry, durations map[int64]int64, start, end int) map[string]int64 {
	out := make(map[string]int64)
	var duration int64
	for i := 0; i <= end; i++ {
		var next int64
		if i < len(entries) {
			user, ok := entries[i].Message.(*ai.UserMessage)
			if !ok {
				continue
			}
			var startsTask bool
			next, startsTask = durations[user.Timestamp]
			if !startsTask {
				continue
			}
		}
		if duration > 0 && i > start {
			out[entries[i-1].ID] = duration
		}
		duration = next
	}
	return out
}

func projectHistoryMessage(sessionID string, entry session.HistoryEntry) any {
	type userFields ai.UserMessage
	type toolFields ai.ToolResultMessage
	switch message := entry.Message.(type) {
	case *ai.UserMessage:
		return struct {
			userFields
			Role    string `json:"role"`
			Content []any  `json:"content"`
		}{userFields(*message), ai.RoleUser, historyContent(sessionID, entry.ID, message.Content)}
	case *ai.ToolResultMessage:
		return struct {
			toolFields
			Role    string `json:"role"`
			Content []any  `json:"content"`
		}{toolFields(*message), ai.RoleToolResult, historyContent(sessionID, entry.ID, message.Content)}
	default:
		return message
	}
}

func historyContent(sessionID, entryID string, content []ai.Content) []any {
	result := make([]any, 0, len(content))
	for i, part := range content {
		if image, ok := part.(ai.ImageContent); ok {
			imageURL := "/api/sessions/" + url.PathEscape(sessionID) + "/history/images/" + url.PathEscape(entryID) + "/" + strconv.Itoa(i)
			result = append(result, struct {
				Type     string `json:"type"`
				MimeType string `json:"mimeType"`
				URL      string `json:"url"`
			}{"image", image.MimeType, imageURL})
		} else {
			result = append(result, part)
		}
	}
	return result
}

func (s *Session) historySnapshot(loaded protocol.SessionLoadedEvent) (json.RawMessage, bool) {
	reader, ok := s.runner.(historyReader)
	if !ok {
		return nil, false
	}
	page, _ := s.historyPage(reader, "", loaded.TaskDurations)
	data, err := json.Marshal(struct {
		historyPage
		Type            string     `json:"type"`
		SessionID       string     `json:"sessionId"`
		Usage           *ai.Usage  `json:"usage,omitempty"`
		CompactionUsage []ai.Usage `json:"compactionUsage,omitempty"`
	}{page, protocol.SessionLoaded, s.ID, loaded.Usage, loaded.CompactionUsage})
	return data, err == nil
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request, sess *Session) {
	reader, ok := sess.runner.(historyReader)
	if !ok {
		writeError(w, http.StatusNotImplemented, errNotSupported.Error())
		return
	}
	sess.mu.Lock()
	var durations map[int64]int64
	if timer, ok := sess.runner.(protocol.TaskTimer); ok {
		durations = timer.TaskDurations()
	}
	page, found := sess.historyPage(reader, r.URL.Query().Get("before"), durations)
	sess.mu.Unlock()
	if !found {
		writeError(w, http.StatusNotFound, "history cursor is no longer on the current branch")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleHistoryImage(w http.ResponseWriter, r *http.Request, sess *Session) {
	reader, ok := sess.runner.(historyReader)
	part, err := strconv.Atoi(r.PathValue("part"))
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	image, found := reader.HistoryImage(r.PathValue("entry"), part)
	if !found {
		http.NotFound(w, r)
		return
	}
	etag := `"` + r.PathValue("entry") + "-" + strconv.Itoa(part) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", image.MimeType)
	w.Header().Set("Content-Security-Policy", "sandbox")
	_, _ = io.Copy(w, base64.NewDecoder(base64.StdEncoding, strings.NewReader(image.Data)))
}
