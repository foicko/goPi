package rpc

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding"
	"gopi/protocol"
	"gopi/session"
)

type replacementHost struct {
	Host
	next  coding.Runtime
	calls int
}

func (h *replacementHost) NewSession() (coding.Runtime, error) {
	h.calls++
	return h.next, nil
}

func (h *replacementHost) SwitchSession(string) (coding.Runtime, error) {
	return h.NewSession()
}

func (h *replacementHost) DeleteSession(context.Context, string) error {
	h.calls++
	return nil
}

func pendingSession(t *testing.T) *coding.AgentSession {
	t.Helper()
	dir := t.TempDir()
	sm, err := session.Create(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sm.AppendMessage(&ai.UserMessage{Timestamp: 1, Content: []ai.Content{faux.Text("existing")}}); err != nil {
		t.Fatal(err)
	}
	r := testSession(t, faux.New(faux.Reply(faux.Message(faux.Text("answer")))), sm)
	path := sm.File()
	req := protocol.RunRequest{Prompt: &ai.UserMessage{Timestamp: 2, Content: []ai.Content{faux.Text("new request")}}}
	err = r.Run(context.Background(), req, protocol.RunIO{Emit: func(ev any) {
		if _, ok := ev.(agent.AgentStart); ok {
			if err := os.Rename(path, path+".offline"); err != nil {
				t.Fatal(err)
			}
		}
	}})
	if err == nil {
		t.Fatal("expected write failure")
	}
	return r
}

func TestSessionReplacementRequiresSuccessfulFlush(t *testing.T) {
	r := pendingSession(t)
	sm := r.Session()
	path := sm.File()
	host := &replacementHost{next: newSession(t, faux.New())}
	m := mode{runner: r, host: host, out: &writer{w: io.Discard}}
	for _, cmd := range []Command{
		{Type: "new_session"}, {Type: "switch_session", SessionPath: path}, {Type: "delete_session", SessionID: sm.ID()}, {Type: "clone"}, {Type: "prepare_close"}, {Type: "prepare_close", CancelRunning: true},
	} {
		resp, _ := m.handle(context.Background(), cmd)
		if resp.Success || !strings.Contains(resp.Error, "未保存") || m.runner != r || host.calls != 0 {
			t.Fatalf("%s lost pending records: %+v, calls=%d", cmd.Type, resp, host.calls)
		}
	}
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	if resp := m.replaceSession(Command{Type: "new_session"}); !resp.Success || m.runner != host.next || host.calls != 1 {
		t.Fatal(resp)
	}
	onDisk, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	history := onDisk.HistoryEntries()
	if len(history) != 3 || !onDisk.Entry(history[1].ID).StartsRun || history[2].Message.Role() != ai.RoleAssistant {
		t.Fatalf("incorrect replay: %+v", history)
	}
}

func TestBranchByIDWithDuplicateTimestamps(t *testing.T) {
	for _, command := range []string{"branch", "fork", "fork_for_edit"} {
		t.Run(command, func(t *testing.T) {
			r := newSession(t, faux.New())
			sm := r.Session()
			for _, text := range []string{"first", "second"} {
				if _, err := sm.AppendMessage(&ai.UserMessage{Timestamp: 12, Content: []ai.Content{faux.Text(text)}}); err != nil {
					t.Fatal(err)
				}
			}
			entries := sm.HistoryEntries()
			c := startRPC(t, r, nil)
			c.next()
			if command == "fork_for_edit" {
				c.send(`{"id":"ambiguous","type":"fork_for_edit","editTimestamp":12}`)
				if resp := c.until(isResponse("ambiguous")); resp["success"] != false {
					t.Fatal(resp)
				}
			}
			c.send(`{"id":"by-id","type":"` + command + `","entryId":"` + entries[0].ID + `"}`)
			loaded := c.until(isType("session_loaded"))
			resp := c.until(isResponse("by-id"))
			if resp["success"] != true || resp["data"].(map[string]any)["text"] != "first" || len(loaded["messages"].([]any)) != 0 {
				t.Fatalf("wrong target: %+v", resp)
			}
			c.send(`{"id":"stale","type":"branch","entryId":"` + entries[1].ID + `"}`)
			if resp := c.until(isResponse("stale")); resp["success"] != false {
				t.Fatal("accepted an ID outside the current branch")
			}
			c.close()
		})
	}
}

func TestCloseFlushesAfterStorageRecovery(t *testing.T) {
	for _, viaRPC := range []bool{true, false} {
		r := pendingSession(t)
		path := r.Session().File()
		if err := os.Rename(path+".offline", path); err != nil {
			t.Fatal(err)
		}
		if viaRPC {
			m := mode{runner: r}
			resp, _ := m.handle(context.Background(), Command{Type: "prepare_close"})
			if !resp.Success {
				t.Fatal(resp)
			}
		} else if err := Run(context.Background(), Options{Runner: r, In: strings.NewReader(""), Out: io.Discard}); err != nil {
			t.Fatal(err)
		}
		onDisk, err := session.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(onDisk.HistoryEntries()) != 3 {
			t.Fatal("lost messages on close")
		}
	}
}

func TestFailedShutdownReturnsError(t *testing.T) {
	r := pendingSession(t)
	if err := Run(context.Background(), Options{Runner: r, In: strings.NewReader(""), Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "未保存") {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestIdleCloseDoesNotAbortActiveRun(t *testing.T) {
	r := newSession(t, faux.New())
	m := mode{runner: r, out: &writer{w: io.Discard}}
	started := make(chan struct{})
	_, err := m.start(false, func(ctx context.Context, _ protocol.RunIO, _ coding.Runtime) error {
		close(started)
		<-ctx.Done()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if resp, _ := m.handle(context.Background(), Command{Type: "prepare_close", CheckOnly: true, CancelRunning: true}); !resp.Success {
		t.Fatal(resp)
	}
	if resp, _ := m.handle(context.Background(), Command{Type: "prepare_close"}); resp.Success {
		t.Fatal("idle close accepted")
	}
	select {
	case <-m.done:
		t.Fatal("idle close cancelled the run")
	default:
	}
	if resp, _ := m.handle(context.Background(), Command{Type: "prepare_close", CancelRunning: true}); !resp.Success || m.running || m.closing {
		t.Fatal("explicit close did not settle")
	}
}

func TestConflictingSessionCanBeRecovered(t *testing.T) {
	r := pendingSession(t)
	sm := r.Session()
	path := sm.File()
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	other, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.AppendSessionInfo("other process"); err != nil {
		t.Fatal(err)
	}
	if err = r.FlushPending(); err == nil || !strings.Contains(err.Error(), "另存") {
		t.Fatal(err)
	}
	if err = r.FlushPending(); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.jsonl"))
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		b, err := session.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		if file == path {
			if b.SessionName() != "other process" || len(b.HistoryEntries()) != 1 {
				t.Fatal("original overwritten")
			}
		} else if len(b.HistoryEntries()) != 3 || b.Header().ParentSession != path {
			t.Fatal("incomplete recovery")
		}
	}
}
