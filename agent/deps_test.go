package agent

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoHTTPDependency 守住 CLAUDE.md 的规则：agent 不依赖任何 HTTP 或界面相关的包，
// go list -deps ./agent 的结果里不能有 net/http（直接 import 和经过 ai、protocol 间接带进来的都算）。
// 2026-11-18 发现 ai 为了读 Retry-After 引入过 net/http，规则在字面上被破坏了却没有测试发现，所以加上这个检查。
func TestNoHTTPDependency(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list 不可用：%v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "net/http" || strings.HasPrefix(pkg, "net/http/") {
			t.Fatalf("agent 的依赖里出现了 %s；HTTP 只能出现在 ai/providers、server、cmd 里", pkg)
		}
	}
}
