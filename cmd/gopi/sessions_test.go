package main

import (
	"context"
	"testing"

	"gopi/ai"
	"gopi/protocol"
	"gopi/server"
)

// fileStore：新建的会话说过话之后写进文件；换一个 fileStore（相当于重启服务）能列出、打开它，历史还在。
func TestFileStoreRoundTrip(t *testing.T) {
	c := options{demo: true, cwd: t.TempDir(), sessionDir: t.TempDir()}
	f := &fileStore{c: c, dir: c.sessionDir, cwd: c.cwd}

	empty, err := f.Create()
	if err != nil {
		t.Fatal(err)
	}
	st, err := f.Create()
	if err != nil {
		t.Fatal(err)
	}
	prompt := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "看看目录"}}}
	if err := st.Runner.Run(context.Background(), protocol.RunRequest{Prompt: prompt}, protocol.RunIO{}); err != nil {
		t.Fatal(err)
	}

	restarted := &fileStore{c: c, dir: c.sessionDir, cwd: c.cwd}
	list, err := restarted.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != st.ID || list[0].Title != "看看目录" {
		t.Fatalf("list = %+v (the session that never talked must not be listed)", list)
	}
	if _, err := restarted.Open(empty.ID); err != server.ErrSessionNotFound {
		t.Errorf("opening a session without a file: %v", err)
	}
	opened, err := restarted.Open(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 演示剧本：用户消息 → 调两个工具的回复 → 两个结果 → 总结。
	if n := len(opened.History); n != 5 {
		t.Fatalf("restored %d messages, want 5", n)
	}
	if opened.Title != "看看目录" {
		t.Errorf("title = %q", opened.Title)
	}
}
