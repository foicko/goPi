package coding

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"gopi/protocol"
)

func TestApprovalPolicy(t *testing.T) {
	root := t.TempDir()
	req := func(tool, path string) protocol.ApprovalRequest {
		args, _ := json.Marshal(map[string]string{"path": path, "command": "ls"})
		return protocol.ApprovalRequest{ToolName: tool, Args: args}
	}
	outside := filepath.Join(filepath.Dir(root), "elsewhere.txt")
	cases := []struct {
		mode string
		req  protocol.ApprovalRequest
		want bool
	}{
		{ApprovalDefault, req("write", "a.txt"), true},
		{ApprovalDefault, req("read", "a.txt"), false},
		{ApprovalDefault, req("ask_user", ""), false},
		{ApprovalDefault, req("process", ""), false},
		{ApprovalAutoEdit, req("write", "a.txt"), false},
		{ApprovalAutoEdit, req("edit", "sub/b.go"), false},
		{ApprovalAutoEdit, req("edit", outside), true},
		{ApprovalAutoEdit, req("write", ".git/hooks/pre-commit"), true},
		{ApprovalAutoEdit, req("bash", ""), true},
		{ApprovalTurbo, req("bash", ""), false},
		{"bogus", req("write", "a.txt"), true},
	}
	for _, c := range cases {
		if got := ApprovalPolicy(c.mode, root)(c.req); got != c.want {
			t.Errorf("%s %s %s: got %v, want %v", c.mode, c.req.ToolName, c.req.Args, got, c.want)
		}
	}
}

func TestNormalizeTitle(t *testing.T) {
	cases := map[string]string{
		"\"Fix login timeout.\"": "Fix login timeout",
		"标题：「修复登录超时」。\n解释":       "修复登录超时",
		"  **Refactor   RPC**  ": "Refactor RPC",
		"":                       "",
	}
	for in, want := range cases {
		if got := NormalizeTitle(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	long := NormalizeTitle("一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三")
	if []rune(long)[len([]rune(long))-1] != '…' || len([]rune(long)) != titleMaxRunes+1 {
		t.Errorf("long = %q", long)
	}
}
