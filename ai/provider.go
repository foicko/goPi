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

// ProviderFunc 让普通函数满足 Provider，和标准库的 http.HandlerFunc 是同一个技巧：
// 给函数类型定义一个方法，函数本身就实现了接口。测试里临时写一个假 provider 时很方便：
//
//	p := ai.ProviderFunc(func(ctx context.Context, m ai.Model, c ai.Context, o ai.StreamOptions) *ai.EventStream { ... })
type ProviderFunc func(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream

func (f ProviderFunc) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	return f(ctx, model, conv, opts)
}

// Registry 按 Model.API 把请求分发给对应协议的 Provider。它本身也是一个 Provider。
// 对应 pi 的 api 注册表（study/01-ai-types/compat.ts 的 registerApiProvider / stream）。
//
// 用法：reg := ai.Registry{ai.APIAnthropicMessages: anthropicClient}，然后 agent 只拿着 reg。
// 切换模型时只换 Model（它的 API 字段决定走哪个 provider），agent 代码不变。
type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		// 即使配置错了也遵守 Provider 的约定：返回一个以 error 消息结束的流，而不是 nil 或 panic。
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
		// 没有 start 事件，直接 error：事件顺序约定里允许"请求还没发出去就失败"（见 event.go）。
		emit(Event{Type: EventError, Reason: StopReasonError, Message: m})
		return m
	})
}
