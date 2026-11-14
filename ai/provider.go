package ai

import (
	"context"
	"fmt"
	"time"
)

// Provider 是一种线上协议的实现：发一次流式请求，返回事件流。
// agent 只依赖这个接口，不依赖具体的 provider（测试时换成 ai/providers/faux）。
//
// 约定（对应 pi 的 StreamFunction Contract，study/01-ai-types/types.ts）：
//   - 立即返回，请求和读取在后台进行；
//   - 所有失败都编码成一条 StopReason 为 error / aborted 的最终消息，不 panic，也不返回 nil；
//   - ctx 取消时尽快结束，保留已经收到的部分内容。
type Provider interface {
	Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream
}

// ProviderFunc 让普通函数满足 Provider。
type ProviderFunc func(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream

func (f ProviderFunc) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	return f(ctx, model, conv, opts)
}

// Registry 按 Model.API 把请求分发给对应协议的 Provider。它本身也是一个 Provider。
// 对应 pi 的 api 注册表（study/01-ai-types/compat.ts 的 registerApiProvider / stream）。
type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		return ErrorStream(ctx, model, fmt.Errorf("no provider registered for API %q", model.API))
	}
	return p.Stream(ctx, model, conv, opts)
}

// ErrorStream 返回一个只有一个 error 事件的流，用于请求还没发出去就失败的情况。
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
