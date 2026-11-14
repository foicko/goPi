package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestApprovalGate(t *testing.T) {
	asked := 0
	g := &ApprovalGate{
		Needs: func(name string) bool { return name != "read" },
		Ask: func(ctx context.Context, req ApprovalRequest) (Decision, error) {
			asked++
			if req.ToolName == "bash" {
				return DecisionAlways, nil
			}
			return DecisionDeny, nil
		},
	}
	var rec Recorder
	approve := g.Approve(rec.Emit)
	ctx := context.Background()

	for _, c := range []struct {
		tool string
		want Decision
	}{
		{"read", DecisionOnce},   // 不需要问
		{"bash", DecisionAlways}, // 问了，选了总是允许
		{"bash", DecisionOnce},   // 记住了，不再问
		{"write", DecisionDeny},
	} {
		got, err := approve(ctx, ApprovalRequest{ToolCallID: "c", ToolName: c.tool, Args: json.RawMessage(`{}`)})
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.tool, got, err, c.want)
		}
	}
	if asked != 2 {
		t.Errorf("asked %d times, want 2", asked)
	}
	want := []string{ToolApprovalRequest, ToolApprovalResolved, ToolApprovalRequest, ToolApprovalResolved}
	if !slices.Equal(rec.Types(), want) {
		t.Errorf("events = %v, want %v", rec.Types(), want)
	}
	if !slices.Equal(g.AlwaysAllowed(), []string{"bash"}) {
		t.Errorf("always = %v", g.AlwaysAllowed())
	}
}

func TestApprovalGateAborted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g := &ApprovalGate{Ask: func(ctx context.Context, req ApprovalRequest) (Decision, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	}}
	var rec Recorder
	_, err := g.Approve(rec.Emit)(ctx, ApprovalRequest{ToolCallID: "c", ToolName: "bash"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	evs := rec.Events()
	var last struct{ Decision Decision }
	json.Unmarshal(evs[len(evs)-1], &last)
	if last.Decision != DecisionAborted {
		t.Errorf("last event = %s", evs[len(evs)-1])
	}
}
