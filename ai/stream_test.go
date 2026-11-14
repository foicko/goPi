package ai

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// fakeProducer 每隔 d 发一个 text_delta，ctx 取消时以 aborted 结束并保留已经收到的部分。
// fakeProducer 是一个最小的"provider"：不联网，只按固定节奏吐出几个单词。
// 它演示了生产者要遵守的两条规则：ctx 取消时返回 aborted 并带上已有内容；emit 返回 false 时立刻收手。
func fakeProducer(words []string, d time.Duration) ProduceFunc {
	return func(ctx context.Context, emit func(Event) bool) *AssistantMessage {
		msg := &AssistantMessage{API: "fake", Provider: "fake", Model: "fake"}
		header := *msg
		emit(Event{Type: EventStart, Message: &header})
		msg.Content = []Content{TextContent{}}
		emit(Event{Type: EventTextStart})
		text := ""
		for _, w := range words {
			select {
			case <-ctx.Done():
				msg.Content[0] = TextContent{Text: text}
				msg.StopReason = StopReasonAborted
				msg.ErrorMessage = "Request was aborted"
				emit(Event{Type: EventError, Reason: StopReasonAborted, Message: msg})
				return msg
			case <-time.After(d):
			}
			text += w
			msg.Content[0] = TextContent{Text: text}
			if !emit(Event{Type: EventTextDelta, Delta: w}) {
				msg.StopReason = StopReasonAborted
				msg.ErrorMessage = "Request was aborted"
				return msg
			}
		}
		emit(Event{Type: EventTextEnd, Content: text})
		msg.StopReason = StopReasonStop
		emit(Event{Type: EventDone, Reason: StopReasonStop, Message: msg})
		return msg
	}
}

// 最基本的契约：事件按顺序到达，增量拼起来等于最终消息的文本。
func TestStreamDeliversEventsInOrderAndResult(t *testing.T) {
	s := NewEventStream(context.Background(), fakeProducer([]string{"Go ", "is ", "fun"}, time.Millisecond))
	var types []EventType
	var deltas string
	for ev := range s.All() {
		types = append(types, ev.Type)
		deltas += ev.Delta
	}
	want := []EventType{EventStart, EventTextStart, EventTextDelta, EventTextDelta, EventTextDelta, EventTextEnd, EventDone}
	if len(types) != len(want) {
		t.Fatalf("events = %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("events = %v, want %v", types, want)
		}
	}
	m := s.Result()
	if m.StopReason != StopReasonStop || m.Text() != "Go is fun" || deltas != "Go is fun" {
		t.Fatalf("final = %+v, deltas = %q", m, deltas)
	}
}

// 不遍历事件、直接要结果也可以（例如后台生成压缩摘要时不关心中间过程）。
func TestStreamResultWithoutIterating(t *testing.T) {
	m := NewEventStream(context.Background(), fakeProducer([]string{"a", "b"}, time.Millisecond)).Result()
	if m.Text() != "ab" {
		t.Fatalf("final = %+v", m)
	}
}

// 超时取消：最终消息是 aborted，并且保留了已经收到的一部分文本（既不是空，也不是全部）。
// 跑 20 次再检查 goroutine 数量，确认每次的生产者都退出了，没有泄漏。
func TestStreamCancelKeepsPartialAndProducerExits(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		m := NewEventStream(ctx, fakeProducer([]string{"1", "2", "3", "4", "5", "6"}, 10*time.Millisecond)).Result()
		cancel()
		if m == nil || m.StopReason != StopReasonAborted {
			t.Fatalf("want aborted, got %+v", m)
		}
		if m.Text() == "" || m.Text() == "123456" {
			t.Fatalf("want partial text, got %q", m.Text())
		}
	}
	waitGoroutines(t, before)
}

// 消费者 break 时生产者也要停：这是 iter.Seq 版本的 All() 最重要的保证。
func TestStreamBreakCancelsProducer(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		s := NewEventStream(context.Background(), fakeProducer([]string{"x", "y", "z"}, time.Millisecond))
		for range s.All() {
			break
		}
		if m := s.Result(); m.StopReason != StopReasonAborted {
			t.Fatalf("after break want aborted, got %s", m.StopReason)
		}
	}
	waitGoroutines(t, before)
}

// 生产者 panic 不会让测试进程崩溃，而是变成一条 error 消息。
func TestStreamProducerPanicBecomesError(t *testing.T) {
	m := NewEventStream(context.Background(), func(ctx context.Context, emit func(Event) bool) *AssistantMessage {
		panic("boom")
	}).Result()
	if m.StopReason != StopReasonError || m.ErrorMessage == "" {
		t.Fatalf("got %+v", m)
	}
}

func TestStreamNilResultBecomesError(t *testing.T) {
	m := NewEventStream(context.Background(), func(ctx context.Context, emit func(Event) bool) *AssistantMessage {
		return nil
	}).Result()
	if m.StopReason != StopReasonError {
		t.Fatalf("got %+v", m)
	}
}

// waitGoroutines 等待 goroutine 数量回落。退出需要一点时间，所以轮询最多一秒；
// "+2" 是给测试框架自身的 goroutine 留的余量。
func waitGoroutines(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutine leak: %d -> %d", before, n)
	}
}
