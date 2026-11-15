package session

import (
	"testing"
	"time"

	"gopi/ai"
)

// TestTaskDurations：任务从用户消息的 timestamp 开始，到最后一个条目写入的时刻结束；
// 运行中发出的插话（timestamp 早于上一个条目的写入时间）算进当前任务，不开新任务。
func TestTaskDurations(t *testing.T) {
	m := InMemory(t.TempDir())
	base := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC).UnixMilli()
	// add 追加一条消息，并把它的写入时间改成 base+writtenAt（测试里不能等真实时间流逝）。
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

	// 第一个任务：0 发出，回复 3000 写入，运行中 2000 发的插话 3000 送达，最后的回复 7500 写入。
	add(user(0), 0)
	add(reply, 3000)
	add(user(2000), 3000)
	add(reply, 7500)
	// 第二个任务：10000 发出，12000 结束。
	add(user(10000), 10000)
	add(reply, 12000)
	// 第三个任务只有用户消息（还没有回复）：记为 0，界面据此知道这是新任务的开始。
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
