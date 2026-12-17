package ai

import (
	"context"
	"fmt"
	"iter"
)

type EventStream struct {
	ch     chan Event
	cancel context.CancelFunc
	final  *AssistantMessage
}

type ProduceFunc func(ctx context.Context, emit func(Event) bool) *AssistantMessage

func NewEventStream(ctx context.Context, produce ProduceFunc) *EventStream {
	ctx, cancel := context.WithCancel(ctx)
	s := &EventStream{ch: make(chan Event), cancel: cancel}
	go func() {
		defer close(s.ch)
		defer func() {
			if r := recover(); r != nil {
				s.final = &AssistantMessage{StopReason: StopReasonError, ErrorMessage: fmt.Sprintf("provider panic: %v", r)}
			}
		}()
		emit := func(e Event) bool {
			select {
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
		s.final = final
	}()
	return s
}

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

func (s *EventStream) Result() *AssistantMessage {
	for range s.ch {
	}
	s.cancel()
	return s.final
}
