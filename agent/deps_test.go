package agent

import (
	"os/exec"
	"strings"
	"testing"
)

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
