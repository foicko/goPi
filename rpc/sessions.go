package rpc

import (
	"context"
	"errors"
	"strings"

	"gopi/ai"
	"gopi/coding"
	"gopi/protocol"
	"gopi/session"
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

// Resolve IDs through the workspace inventory. Never accept a client-supplied
// file path for a background edit, or replace the active runner and its drafts.
func (m *mode) manageSession(ctx context.Context, cmd Command) Response {
	id, t := cmd.ID, cmd.Type
	if cmd.SessionID == "" {
		return fail(id, t, errors.New("sessionId is required"))
	}
	current := m.session().Session()
	if cmd.SessionID != current.ID() {
		if m.host == nil {
			return fail(id, t, errNoHost)
		}
		list, err := m.listSessions(ctx)
		if err != nil {
			return fail(id, t, err)
		}
		var path string
		for _, s := range list {
			if s.ID == cmd.SessionID {
				if path != "" {
					return fail(id, t, errors.New("会话 ID 重复"))
				}
				path = s.Path
			}
		}
		if path == "" {
			return fail(id, t, errors.New("找不到该工作区中的会话"))
		}
		switch cmd.Action {
		case "rename":
			if strings.TrimSpace(cmd.Name) == "" {
				return fail(id, t, errors.New("会话名称不能为空"))
			}
			if err := session.AppendSessionInfoToFile(path, current.Cwd(), cmd.SessionID, cmd.Name); err != nil {
				return fail(id, t, err)
			}
			return success(id, t, nil)
		case "archive":
			if cmd.Archived == nil {
				return fail(id, t, errors.New("archived is required"))
			}
			if err := session.AppendArchivedToFile(path, current.Cwd(), cmd.SessionID, *cmd.Archived); err != nil {
				return fail(id, t, err)
			}
			return success(id, t, nil)
		case "export":
			target, err := session.OpenPaged(path, current.Cwd())
			if err != nil {
				return fail(id, t, err)
			}
			if target.ID() != cmd.SessionID {
				return fail(id, t, errors.New("会话文件已变化，请刷新后重试"))
			}
			// Markdown includes user and assistant text only. Keep tool results paged.
			return success(id, t, map[string]string{"markdown": conversationMarkdown(target.Transcript())})
		default:
			return fail(id, t, errors.New("unknown session action"))
		}
	}
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return fail(id, t, errRunning)
	}
	if m.runner.Core().Session() != current {
		m.mu.Unlock()
		return fail(id, t, errors.New("会话已经切换，请重试"))
	}
	var err error
	switch cmd.Action {
	case "rename":
		if strings.TrimSpace(cmd.Name) == "" {
			m.mu.Unlock()
			return fail(id, t, errors.New("会话名称不能为空"))
		}
		_, err = current.AppendSessionInfo(cmd.Name)
		m.mu.Unlock()
	case "archive":
		if cmd.Archived == nil {
			m.mu.Unlock()
			return fail(id, t, errors.New("archived is required"))
		}
		_, err = current.AppendArchived(*cmd.Archived)
		m.mu.Unlock()
	case "export":
		// Markdown includes user and assistant text only. Keep tool results paged.
		md := conversationMarkdown(current.Transcript())
		m.mu.Unlock()
		return success(id, t, map[string]string{"markdown": md})
	default:
		m.mu.Unlock()
		return fail(id, t, errors.New("unknown session action"))
	}
	if err != nil {
		return fail(id, t, err)
	}
	return success(id, t, nil)
}

// A fresh gate also clears all per-tool grants. Overrides never touch settings.
func (m *mode) resetApprovalLocked(mode string) {
	needs := m.needs
	if mode != "" || needs == nil {
		needs = coding.ApprovalPolicy(mode, m.runner.Core().Cwd())
	}
	m.sessionApproval = mode
	m.gate = &protocol.ApprovalGate{Needs: needs, Ask: m.waitApproval}
}

func validApprovalMode(mode string) bool {
	switch mode {
	case coding.ApprovalDefault, coding.ApprovalAutoEdit, coding.ApprovalTurbo:
		return true
	}
	return false
}

func (m *mode) setSessionApproval(id, mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.allowSessionApproval {
		return errNoHost
	}
	if m.running {
		return errRunning
	}
	if id == "" || m.runner.Core().Session().ID() != id {
		return errors.New("会话已切换，请重试")
	}
	switch mode {
	case "inherit":
		mode = ""
	default:
		if !validApprovalMode(mode) {
			return errors.New("unknown approval mode")
		}
	}
	m.resetApprovalLocked(mode)
	return nil
}
