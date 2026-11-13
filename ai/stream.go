package ai

import (
	"context"
	"fmt"
	"iter"
)

// EventStream 把 provider（生产者）和调用方（消费者）连接起来，对应 pi 的
// AssistantMessageEventStream（study/01-ai-types/event-stream.ts）。
//
// 设计（推导过程见 docs/notes/00-overview.md 的 T0.3）：
//   - 内部是一个无缓冲 channel，生产者在自己的 goroutine 里写；
//   - 对外用 All() 返回 iter.Seq[Event]，消费者写 for ev := range s.All()；
//     中途 break 会自动取消 ctx，生产者随之退出，不会泄漏 goroutine；
//   - 最终消息由生产函数直接返回，在 close(channel) 之前写进字段，不经过 channel，
//     所以 ctx 被取消时也不会丢；Result() 总是返回非 nil 的消息。
//
// 一个 EventStream 只能消费一次。All() 和 Result() 不要在不同的 goroutine 里同时调用。
type EventStream struct {
	ch     chan Event
	cancel context.CancelFunc
	final  *AssistantMessage
}

// ProduceFunc 是生产者：通过 emit 发出事件，最后返回完整的 AssistantMessage。
// emit 返回 false 表示消费者已经不读了（ctx 已取消），生产者应尽快返回。
// 出错时不要 panic，也不要返回 nil：返回 StopReason 为 error / aborted 的消息。
type ProduceFunc func(ctx context.Context, emit func(Event) bool) *AssistantMessage

// NewEventStream 立即返回，produce 在新的 goroutine 里运行（同步返回、后台干活，和 pi 的 stream() 一样）。
func NewEventStream(ctx context.Context, produce ProduceFunc) *EventStream {
	ctx, cancel := context.WithCancel(ctx)
	s := &EventStream{ch: make(chan Event), cancel: cancel}
	go func() {
		defer close(s.ch)
		defer func() {
			// 生产者 panic 不应该让整个进程崩溃：变成一条 error 消息。
			if r := recover(); r != nil {
				s.final = &AssistantMessage{StopReason: StopReasonError, ErrorMessage: fmt.Sprintf("provider panic: %v", r)}
			}
		}()
		emit := func(e Event) bool {
			select { // 同时等 ctx：消费者不读了，生产者也不会卡死在发送上
			case s.ch <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		final := produce(ctx, emit)
		if final == nil {
			final = &AssistantMessage{StopReason: StopReasonError, ErrorMessage: "provider returned no message"}
		}
		s.final = final // 先写字段，再由 defer close(s.ch)
	}()
	return s
}

// All 按顺序产出所有事件。循环结束（或 break）时取消生产者。
func (s *EventStream) All() iter.Seq[Event] {
	return func(yield func(Event) bool) {
		defer s.cancel()
		for e := range s.ch {
			if !yield(e) {
				return
			}
		}
	}
}

// Result 等生产者结束，返回最终消息（对应 pi 的 await stream.result()）。
// 可以在 All() 迭代完或 break 之后调用，也可以代替 All() 直接调用（例如生成压缩摘要）。
func (s *EventStream) Result() *AssistantMessage {
	for range s.ch { // 排空剩下的事件，直到生产者 close
	}
	s.cancel()
	return s.final
}
