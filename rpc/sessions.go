package rpc

import (
	"context"
	"errors"
	"strings"

	"gopi/ai"
	"gopi/protocol"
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
	var r protocol.Runner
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

func (m *mode) loadSessionLocked(r protocol.Runner) {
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
	f, ok := m.runner.(protocol.Forker)
	if !ok {
		return fail(id, t, errNoSupport(t))
	}
	var ts int64
	var images []ai.ImageContent
	var err error
	switch t {
	case "fork_for_edit":
		ts = cmd.EditTimestamp
		images, err = editImages(m.runner, ts)
	case "fork":
		ts, err = userMessageTimestamp(m.runner, cmd.EntryID)
	}
	if err != nil {
		return fail(id, t, err)
	}
	res, err := f.Fork(ts, clone)
	if err != nil {
		return fail(id, t, err)
	}
	m.loadSessionLocked(res.Runner)
	if clone {
		return success(id, t, map[string]bool{"cancelled": false})
	}
	data := map[string]any{"text": res.Text, "cancelled": false}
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
	b, ok := m.runner.(protocol.Brancher)
	if !ok {
		return fail(id, t, errNoSupport(t))
	}
	ts, err := userMessageTimestamp(m.runner, entryID)
	if err != nil {
		return fail(id, t, err)
	}
	res, err := b.Branch(ts)
	if err != nil {
		return fail(id, t, err)
	}
	m.emit(m.loadedEvent(m.runner))
	return success(id, t, map[string]string{"text": res.Text})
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
	var replacement protocol.Runner
	if stats, ok := m.runner.(protocol.StatsReporter); ok && stats.SessionStats().SessionID == sessionID {
		if m.running {
			return fail(id, t, errRunning)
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
