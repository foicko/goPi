package coding

import (
	"context"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

// summaryStep 回答总结请求（system prompt 是 compaction.SummarizationSystemPrompt），其余请求按 replies 顺序回答。
func scripted(replies ...*ai.AssistantMessage) *faux.Provider {
	p := faux.New()
	i := 0
	for range 10 {
		p.Push(func(conv ai.Context) *ai.AssistantMessage {
			if conv.SystemPrompt == compaction.SummarizationSystemPrompt {
				return faux.Message(faux.Text("## Goal\nsummary"))
			}
			i++
			return replies[i-1]
		})
	}
	return p
}

func compactingSession(t *testing.T, p *faux.Provider) (*AgentSession, *session.Manager) {
	t.Helper()
	sm := session.InMemory("/proj")
	s := newTestSession(t, p, sm, ai.RetryPolicy{})
	// 上下文窗口 600、预留 200：超过 400 token 就压缩；最近 5 token 原样保留。
	m := s.Agent().State().Model
	m.ContextWindow = 600
	s.Agent().SetModel(m)
	s.SetCompactionSettings(compaction.Settings{Enabled: true, ReserveTokens: 200, KeepRecentTokens: 5})
	return s, sm
}

func types(rec *protocol.Recorder) string { return strings.Join(rec.Types(), ",") }

// 运行结束后上下文超过阈值：压缩，不重跑；之后 agent 的历史是"摘要 + 保留的消息"。
func TestAgentSessionCompactsOverThreshold(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")))
	s, sm := compactingSession(t, p)
	if err := s.Run(context.Background(), prompt(strings.Repeat("a", 2000)), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("second question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	if !strings.HasSuffix(types(&rec), "agent_end,compaction_start,compaction_end") {
		t.Fatalf("events = %s", types(&rec))
	}
	msgs := s.Agent().State().Messages
	if len(msgs) != 3 {
		t.Fatalf("history after compaction has %d messages, want summary + 2 kept", len(msgs))
	}
	if sum, ok := session.SummaryOf(msgs[0]); !ok || !strings.HasPrefix(sum, "## Goal\nsummary") {
		t.Fatalf("first message = %+v", msgs[0])
	}
	if sm.LatestCompaction() == nil {
		t.Fatal("no compaction entry in the session")
	}
}

// 模型报上下文超长：压缩，然后重跑那一回合（不加新的用户消息），失败的回复不在重跑的请求里。
func TestAgentSessionOverflowCompactsAndRetries(t *testing.T) {
	overflow := faux.Error("HTTP 400 invalid_request_error: prompt is too long: 213462 tokens > 200000 maximum")
	p := scripted(faux.Message(faux.Text("one")), overflow, faux.Message(faux.Text("after compaction")))
	s, _ := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{Enabled: true, ReserveTokens: 0, KeepRecentTokens: 5}) // 只看超长，不看阈值
	// 窗口放大：这里只测"错误信息说超长"这条路。窗口太小的话，重跑得到的正常回复的 usage（faux 估算约 1100）
	// 本身就超过窗口，会被当成"静默超长"再压缩一次（pi 的 isContextOverflow 也这样判断）；它和压缩条目落在
	// 同一毫秒时又会被当成"压缩之前的消息"跳过，测试就时过时不过。
	m := s.Agent().State().Model
	m.ContextWindow = 100_000
	s.Agent().SetModel(m)
	if err := s.Run(context.Background(), prompt(strings.Repeat("a", 2000)), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	var rec protocol.Recorder
	if err := s.Run(context.Background(), prompt("second question"), protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	checkRun(t, &rec, false)
	if !strings.Contains(types(&rec), "agent_end,compaction_start,compaction_end,agent_start") {
		t.Fatalf("events = %s", types(&rec))
	}
	if ev := rec.Events(); !strings.Contains(string(ev[len(ev)-1]), "after compaction") {
		last := s.Agent().State().Messages
		t.Fatalf("the retried run did not answer: %s\nevents: %s\nlast message: %+v", ev[len(ev)-1], types(&rec), last[len(last)-1])
	}
	calls := p.Calls()
	last := calls[len(calls)-1]
	// 重跑的请求：摘要开头、"second question" 结尾，中间没有那条超长失败的回复。
	if _, ok := session.SummaryOf(last.Messages[0]); !ok {
		t.Fatalf("retry request does not start with the summary")
	}
	if u, ok := last.Messages[len(last.Messages)-1].(*ai.UserMessage); !ok || u.Content[0].(ai.TextContent).Text != "second question" {
		t.Fatalf("retry request does not end with the user's question: %+v", last.Messages)
	}
	for _, m := range last.Messages {
		if a, ok := m.(*ai.AssistantMessage); ok && a.StopReason == ai.StopReasonError {
			t.Fatalf("the failed reply was sent again")
		}
	}
}

// 手动压缩：单独一次操作；太短的会话报 "Nothing to compact"。
func TestAgentSessionManualCompact(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")))
	s, _ := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{Enabled: false, KeepRecentTokens: 5}) // 关掉自动压缩
	var rec protocol.Recorder
	if err := s.Compact(context.Background(), "", protocol.RunIO{Emit: rec.Emit}); err != nil {
		t.Fatal(err)
	}
	if ev := rec.Events(); !strings.Contains(string(ev[1]), "Nothing to compact") {
		t.Fatalf("events = %s", ev)
	}
	s.Run(context.Background(), prompt("first question"), protocol.RunIO{})
	s.Run(context.Background(), prompt("second question"), protocol.RunIO{})
	var rec2 protocol.Recorder
	if err := s.Compact(context.Background(), "keep the file names", protocol.RunIO{Emit: rec2.Emit}); err != nil {
		t.Fatal(err)
	}
	if ev := rec2.Events(); len(ev) != 2 || !strings.Contains(string(ev[1]), `"summary":"## Goal`) {
		t.Fatalf("events = %s", ev)
	}
	calls := p.Calls()
	req := calls[len(calls)-1]
	if text := req.Messages[0].(*ai.UserMessage).Content[0].(ai.TextContent).Text; !strings.Contains(text, "Additional focus: keep the file names") {
		t.Fatalf("summarization prompt = %s", text)
	}
}

// 分支：回到第二条用户消息之前，那条消息的文字交回来；再发一条消息时，模型看不到原来的第二轮。
func TestAgentSessionBranch(t *testing.T) {
	p := scripted(faux.Message(faux.Text("one")), faux.Message(faux.Text("two")), faux.Message(faux.Text("two again")))
	s, sm := compactingSession(t, p)
	s.SetCompactionSettings(compaction.Settings{})
	s.Run(context.Background(), prompt("first"), protocol.RunIO{})
	s.Run(context.Background(), prompt("second"), protocol.RunIO{})
	second := s.Agent().State().Messages[2].(*ai.UserMessage)

	res, err := s.Branch(second.Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "second" || len(res.Messages) != 2 {
		t.Fatalf("branch result = %+v", res)
	}
	if err := s.Run(context.Background(), prompt("second, rephrased"), protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}
	calls := p.Calls()
	if n := len(calls[len(calls)-1].Messages); n != 3 {
		t.Fatalf("after branching the model saw %d messages, want 3", n)
	}
	// 原来的第二轮还在文件里：条目一个没少。
	n := 0
	for _, e := range sm.Entries() {
		if e.Type == session.TypeMessage {
			n++
		}
	}
	if n != 6 {
		t.Errorf("session has %d message entries, want 6", n)
	}
	if _, err := s.Branch(12345); err != ErrMessageNotFound {
		t.Errorf("unknown timestamp: %v", err)
	}
}
