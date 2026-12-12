package session

import (
	"testing"
	"time"

	"gopi/ai"
)

func TestTaskDurations(t *testing.T) {
	m := InMemory(t.TempDir())
	base := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC).UnixMilli()
	add := func(msg ai.Message, writtenAt int64) {
		t.Helper()
		id, err := m.AppendMessage(msg)
		if err != nil {
			t.Fatal(err)
		}
		m.byID[id].Timestamp = isoTime(time.UnixMilli(base + writtenAt))
	}
	user := func(at int64) *ai.UserMessage {
		return &ai.UserMessage{Timestamp: base + at, Content: []ai.Content{ai.TextContent{Text: "hi"}}}
	}
	reply := &ai.AssistantMessage{Content: []ai.Content{ai.TextContent{Text: "ok"}}, StopReason: ai.StopReasonStop}

	add(user(0), 0)
	add(reply, 3000)
	add(user(2000), 3000)
	add(reply, 7500)
	add(user(10000), 10000)
	add(reply, 12000)
	add(user(20000), 20000)

	got := m.TaskDurations()
	want := map[int64]int64{base: 7500, base + 10000: 2000, base + 20000: 0}
	if len(got) != len(want) {
		t.Fatalf("TaskDurations = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("TaskDurations = %v, want %v", got, want)
		}
	}
}
