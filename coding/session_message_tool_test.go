// 对应 pi 的 read 工具测试；goPi 测试会话原文的读取范围和分页。
package coding

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/session"
)

// TestReadSessionMessageScopeAndPagination 验证能分页取原文，且不能读取其他分支或已排除的消息。
func TestReadSessionMessageScopeAndPagination(t *testing.T) {
	sm := session.InMemory("/proj")
	text := strings.Repeat("甲", sessionMessagePageChars-1) + "🙂\n  末尾"
	id, err := sm.AppendMessage(prompt(text).Prompt)
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := sm.AppendMessage(prompt("other branch").Prompt)
	if err != nil {
		t.Fatal(err)
	}
	if err := sm.Branch(id); err != nil {
		t.Fatal(err)
	}
	failed := &ai.AssistantMessage{StopReason: ai.StopReasonError, ErrorMessage: "omitted attempt"}
	omittedID, err := sm.AppendMessage(failed)
	if err != nil {
		t.Fatal(err)
	}
	if err := sm.OmitAttempt(failed); err != nil {
		t.Fatal(err)
	}
	tool := newSessionMessageTool(sm)
	ctx := context.Background()
	for _, unavailable := range []string{otherID, omittedID, "missing-id"} {
		args, _ := json.Marshal(map[string]any{"id": unavailable})
		if _, err := tool.Execute(ctx, "test", args, nil); err == nil {
			t.Fatalf("read unavailable message %s", unavailable)
		}
	}
	read := func(offset int) (string, string) {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"id": id, "offset": offset})
		result, err := tool.Execute(ctx, "test", args, nil)
		if err != nil {
			t.Fatal(err)
		}
		header, excerpt, ok := strings.Cut(result.Content[0].(ai.TextContent).Text, "\n\n")
		if !ok {
			t.Fatal("missing message header")
		}
		return header, excerpt
	}
	header, first := read(1)
	lastHeader, last := read(sessionMessagePageChars + 1)
	if !strings.Contains(header, "Next offset: 8001") || strings.Contains(lastHeader, "Next offset:") || first+last != text {
		t.Fatal("pagination changed the original Unicode text")
	}
}
