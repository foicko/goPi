package session

import (
	"encoding/json"
	"fmt"

	"gopi/ai"
)

const CurrentVersion = 3

const (
	TypeSession             = "session"
	TypeMessage             = "message"
	TypeModelChange         = "model_change"
	TypeThinkingLevelChange = "thinking_level_change"
	TypeSessionInfo         = "session_info"
	TypeCompaction          = "compaction"
	TypeContextEdit         = "context_edit"
)

type CompactionDetails struct {
	ReadFiles       []string `json:"readFiles"`
	ModifiedFiles   []string `json:"modifiedFiles"`
	RetainedUserIDs []string `json:"retainedUserIds,omitempty"`
}

type Header struct {
	Type          string `json:"type"`
	Version       int    `json:"version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"` // ISO 8601
	Cwd           string `json:"cwd"`
	ParentSession string `json:"parentSession,omitempty"`
}

type Entry struct {
	Type      string
	ID        string
	ParentID  string
	Timestamp string

	Message       ai.Message // message
	StartsRun     bool
	Provider      string // model_change
	ModelID       string // model_change
	ThinkingLevel string // thinking_level_change
	Name          string
	HasName       bool
	Archived      *bool
	OmitTargetID  string

	Summary          string
	FirstKeptEntryID string
	TokensBefore     int
	Details          *CompactionDetails
	Usage            *ai.Usage
	FromHook         bool

	raw     json.RawMessage
	archive *archivedResult
}

type entryJSON struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	ParentID      *string         `json:"parentId"`
	Timestamp     string          `json:"timestamp"`
	Message       json.RawMessage `json:"message,omitempty"`
	StartsRun     bool            `json:"startsRun,omitempty"`
	Provider      string          `json:"provider,omitempty"`
	ModelID       string          `json:"modelId,omitempty"`
	ThinkingLevel string          `json:"thinkingLevel,omitempty"`
	Name          *string         `json:"name,omitempty"`
	Archived      *bool           `json:"archived,omitempty"`
	TargetID      string          `json:"targetId,omitempty"`
	Replacement   json.RawMessage `json:"replacement,omitempty"`

	Summary          string             `json:"summary,omitempty"`
	FirstKeptEntryID string             `json:"firstKeptEntryId,omitempty"`
	TokensBefore     *int               `json:"tokensBefore,omitempty"`
	Details          *CompactionDetails `json:"details,omitempty"`
	Usage            *ai.Usage          `json:"usage,omitempty"`
	FromHook         bool               `json:"fromHook,omitempty"`
}

func (e Entry) MarshalJSON() ([]byte, error) {
	if e.archive != nil {
		full, err := e.fullEntry()
		if err != nil {
			return nil, err
		}
		return full.MarshalJSON()
	}
	known := e.Type == TypeModelChange || e.Type == TypeThinkingLevelChange || e.Type == TypeSessionInfo ||
		e.Type == TypeCompaction || e.OmitTargetID != "" || (e.Type == TypeMessage && e.Message != nil)
	if !known && len(e.raw) > 0 {
		return e.raw, nil
	}
	j := entryJSON{Type: e.Type, ID: e.ID, Timestamp: e.Timestamp}
	if e.ParentID != "" {
		p := e.ParentID
		j.ParentID = &p
	}
	switch e.Type {
	case TypeMessage:
		if e.Message == nil {
			return nil, fmt.Errorf("session: message entry %s has no message", e.ID)
		}
		data, err := json.Marshal(e.Message)
		if err != nil {
			return nil, err
		}
		j.Message = data
		j.StartsRun = e.StartsRun
	case TypeModelChange:
		j.Provider, j.ModelID = e.Provider, e.ModelID
	case TypeThinkingLevelChange:
		j.ThinkingLevel = e.ThinkingLevel
	case TypeSessionInfo:
		if e.HasName || e.Archived == nil {
			name := e.Name
			j.Name = &name
		}
		j.Archived = e.Archived
	case TypeCompaction:
		tokens := e.TokensBefore
		j.Summary, j.FirstKeptEntryID, j.TokensBefore = e.Summary, e.FirstKeptEntryID, &tokens
		j.Details, j.Usage, j.FromHook = e.Details, e.Usage, e.FromHook
	case TypeContextEdit:
		j.TargetID, j.Replacement = e.OmitTargetID, json.RawMessage("null")
	}
	return json.Marshal(j)
}

func (e *Entry) UnmarshalJSON(b []byte) error {
	var j entryJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*e = Entry{Type: j.Type, ID: j.ID, Timestamp: j.Timestamp}
	if j.ParentID != nil {
		e.ParentID = *j.ParentID
	}
	switch j.Type {
	case TypeMessage:
		if m, err := ai.DecodeMessage(j.Message); err == nil {
			e.Message = m
			e.StartsRun = j.StartsRun
		} else {
			var msg struct {
				Role string `json:"role"`
			}
			if json.Unmarshal(j.Message, &msg) != nil || msg.Role == "" || msg.Role == ai.RoleUser || msg.Role == ai.RoleAssistant || msg.Role == ai.RoleToolResult {
				return fmt.Errorf("invalid session message: %w", err)
			}
		}
	case TypeModelChange:
		e.Provider, e.ModelID = j.Provider, j.ModelID
	case TypeThinkingLevelChange:
		e.ThinkingLevel = j.ThinkingLevel
	case TypeSessionInfo:
		if j.Name != nil {
			e.Name = *j.Name
			e.HasName = true
		}
		e.Archived = j.Archived
	case TypeCompaction:
		e.Summary, e.FirstKeptEntryID, e.Details, e.Usage, e.FromHook = j.Summary, j.FirstKeptEntryID, j.Details, j.Usage, j.FromHook
		if j.TokensBefore != nil {
			e.TokensBefore = *j.TokensBefore
		}
	case TypeContextEdit:
		if string(j.Replacement) == "null" {
			e.OmitTargetID = j.TargetID
		}
	}
	if e.Message == nil {
		e.raw = append(json.RawMessage(nil), b...)
	}
	return nil
}
