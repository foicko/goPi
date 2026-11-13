package stream

import (
	"context"
	"iter"
	"runtime"
	"testing"
	"time"
)

type Message struct{ Text, StopReason string }

type Event struct {
	Type  string // "text_delta" | "done" | "error"
	Delta string
	Final *Message // done / error 也带最终消息，方便 UI；但 Result() 不依赖它送达
}

// Stream：内部是 channel，对外给一个 iter.Seq。break 出 range 时自动 cancel，生产者随之退出。
type Stream struct {
	ch     chan Event
	cancel context.CancelFunc
	final  *Message
}

// Start 同步返回，后台 goroutine 干活 —— 和 pi 的 stream() 一样。
// produce 返回最终消息：它不经过 channel，所以 ctx 取消后也不会丢。
func Start(parent context.Context, produce func(ctx context.Context, emit func(Event) bool) *Message) *Stream {
	ctx, cancel := context.WithCancel(parent)
	s := &Stream{ch: make(chan Event), cancel: cancel}
	go func() {
		defer close(s.ch)
		// 先写字段再 close；close 先于消费者的 range 结束，所以消费者之后读 s.final 没有竞态。
		s.final = produce(ctx, func(e Event) bool {
			select { // 每次发送都同时等 ctx：消费者不读了，生产者也不会永远卡在这里
			case s.ch <- e:
				return true
			case <-ctx.Done():
				return false
			}
		})
	}()
	return s
}

// All 逐个产出事件。消费者 break → defer cancel → 生产者的 select 走 ctx.Done 分支退出。
func (s *Stream) All() iter.Seq[Event] {
	return func(yield func(Event) bool) {
		defer s.cancel()
		for e := range s.ch {
			if !yield(e) {
				return
			}
		}
	}
}

// Result 相当于 pi 的 await stream.result()：等生产者结束，返回最终消息。
// 必须在 All() 迭代完（或 break）之后、或者代替 All() 调用。
func (s *Stream) Result() *Message {
	for range s.ch { // 排空剩余事件，直到生产者 close
	}
	s.cancel()
	return s.final
}

// 假 provider：每 10ms 吐一个词；ctx 取消时以 aborted 结束（错误进消息，不走 error 返回值）。
func fakeProvider(words []string) func(context.Context, func(Event) bool) *Message {
	return func(ctx context.Context, emit func(Event) bool) *Message {
		msg := &Message{}
		for _, w := range words {
			select {
			case <-ctx.Done():
				msg.StopReason = "aborted"
				emit(Event{Type: "error", Final: msg}) // 可能送不到（消费者已走或 select 选了 Done），没关系
				return msg
			case <-time.After(10 * time.Millisecond):
			}
			msg.Text += w
			if !emit(Event{Type: "text_delta", Delta: w}) {
				msg.StopReason = "aborted"
				return msg
			}
		}
		msg.StopReason = "stop"
		emit(Event{Type: "done", Final: msg})
		return msg
	}
}

func TestConsumeAll(t *testing.T) {
	s := Start(context.Background(), fakeProvider([]string{"Go ", "is ", "fun"}))
	var types []string
	for e := range s.All() {
		types = append(types, e.Type)
	}
	t.Logf("events=%v final=%+v", types, *s.Result())
}

func TestResultOnly(t *testing.T) {
	m := Start(context.Background(), fakeProvider([]string{"a", "b"})).Result()
	t.Logf("final=%+v", *m)
}

func TestAbortKeepsPartial(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	m := Start(ctx, fakeProvider([]string{"1", "2", "3", "4", "5"})).Result()
	if m == nil || m.StopReason != "aborted" {
		t.Fatalf("want aborted, got %+v", m)
	}
	t.Logf("final=%+v", *m) // aborted，Text 是已经收到的部分
}

func TestBreakDoesNotLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 100; i++ {
		s := Start(context.Background(), fakeProvider([]string{"x", "y", "z"}))
		for range s.All() {
			break // 只读一个事件就不要了
		}
	}
	time.Sleep(50 * time.Millisecond)
	after := runtime.NumGoroutine()
	t.Logf("goroutines before=%d after=%d", before, after)
	if after > before+2 {
		t.Fatalf("leak: %d -> %d", before, after)
	}
}

// 反例：生产者发送时不看 ctx，消费者中途不读 → goroutine 永远卡在 ch <- e。
func TestNaiveSendLeaks(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 100; i++ {
		ch := make(chan Event)
		go func() {
			defer close(ch)
			for _, w := range []string{"x", "y", "z"} {
				ch <- Event{Type: "text_delta", Delta: w}
			}
		}()
		<-ch // 读一个就走
	}
	time.Sleep(50 * time.Millisecond)
	t.Logf("naive: goroutines before=%d after=%d", before, runtime.NumGoroutine())
}
