package ai

import (
	"context"
	"fmt"
	"time"
)

type Provider interface {
	Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream
}

type ProviderFunc func(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream

func (f ProviderFunc) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	return f(ctx, model, conv, opts)
}

type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		return ErrorStream(ctx, model, fmt.Errorf("no provider registered for API %q", model.API))
	}
	return p.Stream(ctx, model, conv, opts)
}

func ErrorStream(ctx context.Context, model Model, err error) *EventStream {
	return NewEventStream(ctx, func(ctx context.Context, emit func(Event) bool) *AssistantMessage {
		m := &AssistantMessage{
			Content:      []Content{},
			API:          model.API,
			Provider:     model.Provider,
			Model:        model.ID,
			StopReason:   StopReasonError,
			ErrorMessage: err.Error(),
			Timestamp:    time.Now().UnixMilli(),
		}
		emit(Event{Type: EventError, Reason: StopReasonError, Message: m})
		return m
	})
}
