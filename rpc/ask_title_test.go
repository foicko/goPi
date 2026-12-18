package rpc

import (
	"encoding/json"
	"strings"
	"testing"

	"gopi/ai/providers/faux"
	"gopi/coding"
)

func TestAskUserRoundTrip(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCallWithID("call_q", "ask_user", map[string]any{
			"question": "Which database?",
			"options":  []map[string]any{{"label": "SQLite", "description": "zero setup"}, {"label": "Postgres"}},
		}))),
		faux.Reply(faux.Message(faux.Text("ok"))),
	)
	c := startRPC(t, newSession(t, p), coding.NeedsApproval)
	c.send(`{"id":"1","type":"prompt","message":"set up storage"}`)
	q := c.until(isType("user_question"))
	opts, _ := q["options"].([]any)
	if q["toolCallId"] != "call_q" || q["question"] != "Which database?" || len(opts) != 2 {
		t.Fatalf("question = %v", q)
	}
	c.send(`{"id":"2","type":"answer","toolCallId":"call_q","answer":""}`)
	if r := c.until(isResponse("2")); r["success"] != false {
		t.Fatalf("empty answer accepted: %v", r)
	}
	c.send(`{"id":"3","type":"answer","toolCallId":"call_q","answer":"SQLite"}`)
	if r := c.until(isResponse("3")); r["success"] != true {
		t.Fatalf("answer = %v", r)
	}
	if res := c.until(isType("user_question_resolved")); res["answer"] != "SQLite" {
		t.Fatalf("resolved = %v", res)
	}
	end := c.until(isType("tool_execution_end"))
	if end["isError"] != false || !strings.Contains(toJSON(end["result"]), "User answered: SQLite") {
		t.Fatalf("tool end = %v", end)
	}
	c.until(isType("agent_settled"))
	c.close()
	c.checkEvents()
}

func TestAbortWhileAskingUser(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.ToolCallWithID("call_q", "ask_user", map[string]any{"question": "Go on?"}))))
	c := startRPC(t, newSession(t, p), coding.NeedsApproval)
	c.send(`{"id":"1","type":"prompt","message":"go"}`)
	c.until(isType("user_question"))
	c.send(`{"id":"2","type":"abort"}`)
	if res := c.until(isType("user_question_resolved")); res["aborted"] != true {
		t.Fatalf("resolved = %v", res)
	}
	if end := c.until(isType("tool_execution_end")); end["isError"] != true {
		t.Fatalf("tool end = %v", end)
	}
	c.until(isType("agent_settled"))
	c.close()
	c.checkEvents()
}

type titleTestHost struct {
	Host
	on bool
}

func (h titleTestHost) SessionTitles() bool { return h.on }
func (titleTestHost) ApprovalMode() string  { return "default" }

func TestGeneratedTitle(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(faux.Text("Here is the plan."))),
		faux.Reply(faux.Message(faux.Text("\"修复登录超时。\"\nextra"))),
	)
	s := newSession(t, p)
	c := startRPCHost(t, s, coding.NeedsApproval, titleTestHost{on: true})
	c.send(`{"id":"1","type":"prompt","message":"登录接口总是超时，帮我查一下"}`)
	renamed := c.until(isType("session_renamed"))
	if renamed["name"] != "修复登录超时" || renamed["sessionId"] != s.Session().ID() {
		t.Fatalf("renamed = %v", renamed)
	}
	if s.SessionName() != "修复登录超时" {
		t.Fatalf("stored name = %q", s.SessionName())
	}
	c.close()
	c.checkEvents()
}

func TestGeneratedTitleKeepsManualName(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(faux.Text("done"))))
	s := newSession(t, p)
	if err := s.SetSessionName("mine"); err != nil {
		t.Fatal(err)
	}
	c := startRPCHost(t, s, coding.NeedsApproval, titleTestHost{on: true})
	c.send(`{"id":"1","type":"prompt","message":"hi"}`)
	c.until(isType("agent_settled"))
	c.close()
	for _, line := range c.all {
		if strings.Contains(string(line), "session_renamed") {
			t.Fatalf("renamed a named session: %s", line)
		}
	}
	if s.SessionName() != "mine" {
		t.Fatalf("name = %q", s.SessionName())
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestTwoQuestionsInOneTurn(t *testing.T) {
	p := faux.New(faux.Reply(faux.Message(
		faux.ToolCallWithID("a", "ask_user", map[string]any{"question": "First?"}),
		faux.ToolCallWithID("b", "ask_user", map[string]any{"question": "Second?"}))),
		faux.Reply(faux.Message(faux.Text("done"))))
	c := startRPC(t, newSession(t, p), coding.NeedsApproval)
	c.send(`{"type":"prompt","message":"ask"}`)
	for _, id := range []string{"a", "b"} {
		if q := c.until(isType("user_question")); q["toolCallId"] != id {
			t.Fatalf("question %v", q)
		}
		c.send(`{"type":"answer","toolCallId":"` + id + `","answer":"yes"}`)
		c.until(isType("user_question_resolved"))
	}
	c.until(isType("agent_settled"))
	c.close()
	c.checkEvents()
}

func TestFailedPromptDoesNotClaimTitle(t *testing.T) {
	p := faux.New(faux.Reply(faux.Error("HTTP 400: invalid request")), faux.Reply(faux.Message(faux.Text("done"))), faux.Reply(faux.Message(faux.Text("next title"))))
	s := newSession(t, p)
	c := startRPCHost(t, s, coding.NeedsApproval, titleTestHost{on: true})
	c.send(`{"type":"prompt","message":"first"}`)
	c.until(isType("agent_settled"))
	c.send(`{"type":"prompt","message":"second"}`)
	if got := c.until(isType("session_renamed")); got["name"] != "next title" {
		t.Fatal(got)
	}
	c.close()
}
