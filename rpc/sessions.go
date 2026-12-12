package rpc

import (
	"context"
	"errors"
	"strings"

	"gopi/ai"
	"gopi/coding"
)

func (m *mode) replaceSession(cmd Command) Response {
	id, t := cmd.ID, cmd.Type
	if t == "switch_session" && strings.TrimSpace(cmd.SessionPath) == "" {
		return fail(id, t, errors.New("sessionPath is required"))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning)
	}
	if m.host == nil {
		return fail(id, t, errNoHost)
	}
	if err := m.runner.Core().FlushPending(); err != nil {
		return fail(id, t, err)
	}
	var r coding.Runtime
	var err error
	if t == "new_session" {
		r, err = m.host.NewSession()
	} else {
		r, err = m.host.SwitchSession(cmd.SessionPath)
	}
	if err != nil {
		return fail(id, t, err)
	}
	m.loadSessionLocked(r)
	return success(id, t, map[string]bool{"cancelled": false})
}

func (m *mode) loadSessionLocked(r coding.Runtime) {
	m.setRunnerLocked(r)
	m.emit(m.loadedEvent(r))
}

func (m *mode) fork(cmd Command) Response {
	id, t := cmd.ID, cmd.Type
	clone := t == "clone"
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning)
	}
	entryID := cmd.EntryID
	var images []ai.ImageContent
	if t == "fork_for_edit" {
		var err error
		entryID, images, err = editTarget(m.runner, cmd)
		if err != nil {
			return fail(id, t, err)
		}
	}
	next, text, err := m.runner.Fork(entryID, clone)
	if err != nil {
		return fail(id, t, err)
	}
	m.loadSessionLocked(next)
	if clone {
		return success(id, t, map[string]bool{"cancelled": false})
	}
	data := map[string]any{"text": text, "cancelled": false}
	if t == "fork_for_edit" {
		data["images"] = images
	}
	return success(id, t, data)
}

func (m *mode) branch(id, t, entryID string) Response {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return fail(id, t, errRunning)
	}
	text, err := m.runner.Core().Branch(entryID)
	if err != nil {
		return fail(id, t, err)
	}
	m.emit(m.loadedEvent(m.runner))
	return success(id, t, map[string]string{"text": text})
}

func (m *mode) deleteSession(ctx context.Context, id, t, sessionID string) Response {
	if sessionID == "" {
		return fail(id, t, errors.New("sessionId is required"))
	}
	if m.host == nil {
		return fail(id, t, errNoHost)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var replacement coding.Runtime
	if m.runner.Core().Session().ID() == sessionID {
		if m.running {
			return fail(id, t, errRunning)
		}
		if err := m.runner.Core().FlushPending(); err != nil {
			return fail(id, t, err)
		}
		var err error
		replacement, err = m.host.NewSession()
		if err != nil {
			return fail(id, t, err)
		}
	}
	if err := m.host.DeleteSession(ctx, sessionID); err != nil {
		return fail(id, t, err)
	}
	if replacement != nil {
		m.loadSessionLocked(replacement)
	}
	return success(id, t, nil)
}
