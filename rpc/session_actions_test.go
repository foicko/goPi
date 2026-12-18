package rpc

import (
	"context"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
	"gopi/session"
)

type inventoryHost struct {
	Host
	rows []SessionSummary
}

func (h inventoryHost) ListSessions(context.Context) ([]SessionSummary, error) { return h.rows, nil }

func TestManageInactiveSession(t *testing.T) {
	dir := t.TempDir()
	other, err := session.Create("/proj", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.AppendMessage(&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "background message"}}}); err != nil {
		t.Fatal(err)
	}
	active := newSession(t, faux.New())
	m := &mode{host: inventoryHost{rows: []SessionSummary{{Path: other.File(), ID: other.ID()}}}, running: true}
	m.setRunnerLocked(active)
	gate := m.gate
	run := func(c Command) Response {
		c.Type = "manage_session"
		r, _ := m.handle(context.Background(), c)
		return r
	}
	yes := true
	for _, cmd := range []Command{{Action: "rename", Name: "saved"}, {Action: "archive", Archived: &yes}, {Action: "export"}} {
		cmd.SessionID = other.ID()
		r := run(cmd)
		if !r.Success {
			t.Fatal(r.Error)
		}
		if cmd.Action == "export" && !strings.Contains(r.Data.(map[string]string)["markdown"], "background message") {
			t.Fatal(r.Data)
		}
	}
	got, err := session.Open(other.File())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Archived() || got.SessionName() != "saved" || m.runner != active || gate != m.gate || active.Session().Archived() || active.SessionName() != "" {
		t.Fatal("wrong session changed")
	}
	for _, sid := range []string{"", "unknown", active.Session().ID()} {
		if run(Command{SessionID: sid, SessionPath: other.File(), Action: "rename", Name: "bad"}).Success {
			t.Fatal("accepted invalid target", sid)
		}
	}
}

func TestSessionApprovalScope(t *testing.T) {
	active := newSession(t, faux.New())
	m := &mode{needs: func(protocol.ApprovalRequest) bool { return true }, allowSessionApproval: true}
	m.setRunnerLocked(active)
	id := active.Session().ID()
	if m.setSessionApproval("stale", "turbo") == nil || m.setSessionApproval(id, "invalid") == nil {
		t.Fatal("accepted stale or invalid mode")
	}
	m.running = true
	if m.setSessionApproval(id, "turbo") == nil {
		t.Fatal("changed while running")
	}
	m.running = false
	if err := m.setSessionApproval(id, "turbo"); err != nil || m.gate.Needs(protocol.ApprovalRequest{ToolName: "bash"}) || m.state().SessionApproval != "turbo" {
		t.Fatal("override not applied", err)
	}
	prev := m.gate
	if err := m.setSessionApproval(id, "inherit"); err != nil || !m.gate.Needs(protocol.ApprovalRequest{ToolName: "bash"}) || prev == m.gate {
		t.Fatal("grants not reset", err)
	}
	if err := m.setSessionApproval(id, "turbo"); err != nil {
		t.Fatal(err)
	}
	m.setRunnerLocked(newSession(t, faux.New()))
	if m.sessionApproval != "" || !m.gate.Needs(protocol.ApprovalRequest{ToolName: "bash"}) {
		t.Fatal("approval leaked across sessions")
	}
}
