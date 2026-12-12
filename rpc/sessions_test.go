package rpc

import (
	"context"
	"io"
	"os"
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

func TestSessionReplacementRequiresSuccessfulFlush(t *testing.T) {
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
	host := &replacementHost{next: newSession(t, faux.New())}
	m := mode{runner: r, host: host, out: &writer{w: io.Discard}}
	for _, cmd := range []Command{
		{Type: "new_session"}, {Type: "switch_session", SessionPath: path}, {Type: "delete_session", SessionID: sm.ID()}, {Type: "clone"},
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
