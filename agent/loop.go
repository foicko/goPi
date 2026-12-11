package agent

// 对应 pi 的 packages/agent/src/agent-loop.ts 的前半部分：
//
//	RunAgentLoop            ← runAgentLoop（带新消息开始一次运行）
//	RunAgentLoopContinue    ← runAgentLoopContinue（不加新消息，从现有上下文继续）
//	runLoop                 ← runLoop（两层循环）
//	streamAssistantResponse ← streamAssistantResponse（请求模型，把 ai 事件转成 message_* 事件）
//
// pi 的 agentLoop / agentLoopContinue（把事件包装成 EventStream 返回）这里没有：Go 的调用方直接传一个
// emit 函数进来，比再包一层流简单。pi 的 declareToolChanges（用 system 消息声明工具变化）也没有，
// 因为 goPi 没有 role 为 system 的消息。
//
// 错误处理和 pi 的区别：pi 的钩子（transformContext 等）抛异常时整个运行失败，由 Agent 的 handleRunFailure 收尾。
// Go 里钩子返回 error，循环就地把它变成一条 stopReason 为 error 的 assistant 消息，走正常的"出错退出"路径，
// 这样事件序列永远完整、满足 docs/event-contract.md。

import (
	"context"
	"errors"
	"sync"
	"time"

	"gopi/ai"
)

// EmitFunc 接收循环发出的事件（pi 的 AgentEventSink）。
//
// 它是同步调用的：返回之后循环才继续，所以订阅者处理得慢，循环也跟着慢（pi 里是 await emit(...)）。
// 并行执行工具时会从多个 goroutine 同时调用，需要顺序的调用方自己加锁（Agent 就是这么做的）。
type EmitFunc func(Event)

// RunAgentLoop 带着新消息 prompts 开始一次运行，返回本次运行新增的全部消息。对应 pi 的 runAgentLoop。
//
// c 不会被修改：循环在一份拷贝上追加消息。ctx 被取消就是中断（pi 的 AbortSignal）。
func RunAgentLoop(ctx context.Context, prompts []ai.Message, c Context, cfg LoopConfig, emit EmitFunc) []ai.Message {
	// 拷贝一份上下文。append 到一个新切片，保证不会改到调用方切片的底层数组。
	cur := c
	cur.Messages = append(append([]ai.Message(nil), c.Messages...), prompts...)
	newMessages := append([]ai.Message(nil), prompts...)

	// 第一个回合的 turn_start 在这里发，然后才是 prompt 消息：契约规则 4 要求用户消息在回合里面。
	emit(AgentStart{})
	emit(TurnStart{})
	for _, m := range prompts {
		emit(MessageStart{Message: m})
		emit(MessageEnd{Message: m})
	}

	runLoop(ctx, &cur, &newMessages, &cfg, emit)
	return newMessages
}

// RunAgentLoopContinue 不加新消息，从现有上下文继续（例如重试，或者上次停在工具结果之后）。
// 对应 pi 的 runAgentLoopContinue。
//
// 最后一条消息必须是 user 或 toolResult：如果是 assistant，模型会收到"自己说完了又让自己接着说"的请求，
// 大多数 provider 会直接拒绝。这种情况在发出任何事件之前就返回 error。
func RunAgentLoopContinue(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) ([]ai.Message, error) {
	if len(c.Messages) == 0 {
		return nil, errors.New("Cannot continue: no messages in context")
	}
	if last := c.Messages[len(c.Messages)-1]; last.Role() == ai.RoleAssistant {
		return nil, errors.New("Cannot continue from message role: assistant")
	}

	cur := c
	cur.Messages = append([]ai.Message(nil), c.Messages...)
	var newMessages []ai.Message

	emit(AgentStart{})
	emit(TurnStart{})
	runLoop(ctx, &cur, &newMessages, &cfg, emit)
	return newMessages, nil
}

// runLoop 是 RunAgentLoop 和 RunAgentLoopContinue 共用的主循环，对应 pi 的 runLoop。
//
// 两层循环：
//
//   - 内层：只要模型还在调工具（hasMoreToolCalls），或者有插话（pending），就再请求一次模型。
//     每次请求 = 一个回合（turn）。
//   - 外层：内层本来要结束时，看看有没有追加消息（follow-up）；有就把它们当作 pending，再进内层。
//
// 退出条件有三个：
//
//  1. 模型出错或被中断（stopReason 为 error / aborted）：立刻发 turn_end、agent_end 返回，
//     不执行这条消息里的工具，也不看插话和追加。
//  2. 工具执行期间 ctx 被取消：这一回合照常收尾（每个工具调用都有结果），然后直接结束，不再请求模型。
//     这是 goPi 和 pi 的区别：pi 会再请求一次，由 provider 立刻返回一条 aborted 的空消息。
//  3. 模型不再调工具，也没有插话和追加：正常结束。
func runLoop(ctx context.Context, cur *Context, newMessages *[]ai.Message, cfg *LoopConfig, emit EmitFunc) {
	firstTurn := true // 第一个回合的 turn_start 已经由调用方发过了
	request := 0      // 本次运行第几次请求模型，写进 RequestSent.Turn

	// 开始之前先看一眼插话队列：用户可能在等待期间已经打了字。
	pending := poll(cfg.GetSteeringMessages)

	for {
		hasMoreToolCalls := true

		for hasMoreToolCalls || len(pending) > 0 {
			if !firstTurn {
				if cfg.PrepareNextTurn != nil && ctx.Err() == nil {
					if messages := cfg.PrepareNextTurn(ctx); messages != nil {
						cur.Messages = messages
					}
				}
				if ctx.Err() != nil {
					emit(AgentEnd{Messages: *newMessages})
					return
				}
				emit(TurnStart{})
			}
			firstTurn = false

			// 插话 / 追加的消息在请求模型之前注入，和用户消息一样发 message_start / message_end。
			for _, m := range pending {
				emit(MessageStart{Message: m})
				emit(MessageEnd{Message: m})
				cur.Messages = append(cur.Messages, m)
				*newMessages = append(*newMessages, m)
			}
			pending = nil

			request++
			message := streamAssistantResponse(ctx, cur, cfg, emit, request)
			*newMessages = append(*newMessages, message)

			// 退出条件 1：出错或中断。这条消息里即使有工具调用也不执行：
			// 下次请求时 ai.TransformMessages 会把 error / aborted 的 assistant 消息整条丢掉，
			// 里面的 tool_use 随之消失，所以不需要补 toolResult。
			if message.StopReason == ai.StopReasonError || message.StopReason == ai.StopReasonAborted {
				emit(TurnEnd{Message: message})
				emit(AgentEnd{Messages: *newMessages})
				return
			}

			toolCalls := message.ToolCalls()
			var toolResults []*ai.ToolResultMessage
			hasMoreToolCalls = false
			if len(toolCalls) > 0 {
				var batch executedToolCallBatch
				if message.StopReason == ai.StopReasonLength {
					// 输出被 max_tokens 截断：每个工具调用的参数都可能不完整（流式解析会尽量把半截 JSON 补全，
					// 补出来的参数可能"合法但缺了一截"）。一个都不执行，全部给错误结果，让模型重新发。
					batch = failToolCallsFromTruncatedMessage(toolCalls, emit)
				} else {
					batch = executeToolCalls(ctx, cur, message, cfg, emit)
				}
				toolResults = batch.messages
				hasMoreToolCalls = !batch.terminate
				for _, r := range toolResults {
					cur.Messages = append(cur.Messages, r)
					*newMessages = append(*newMessages, r)
				}
			}

			emit(TurnEnd{Message: message, ToolResults: toolResults})

			// 退出条件 2：工具执行期间被中断。
			if ctx.Err() != nil {
				emit(AgentEnd{Messages: *newMessages})
				return
			}

			// 检查点 ①：每个回合结束后取插话。取到了就再跑一回合，即使模型没有调工具。
			pending = poll(cfg.GetSteeringMessages)
		}

		// 检查点 ②：本来要停了，看看有没有追加消息。
		if followUps := poll(cfg.GetFollowUpMessages); len(followUps) > 0 {
			pending = followUps
			continue
		}

		// 退出条件 3：正常结束。
		break
	}

	emit(AgentEnd{Messages: *newMessages})
}

// poll 调用一个可以为 nil 的消息队列回调。
func poll(get func() []ai.Message) []ai.Message {
	if get == nil {
		return nil
	}
	return get()
}

// streamAssistantResponse 请求模型一次，把 provider 的事件转成 message_* 事件，返回最终的 assistant 消息，
// 并把它追加到 cur.Messages。对应 pi 的 streamAssistantResponse。
//
// 这是 agent 消息变成模型消息的唯一地方：TransformContext（agent 消息 → agent 消息）
// → ConvertToLLM（agent 消息 → 模型消息）→ provider（provider 内部再调 ai.TransformMessages 清洗历史）。
//
// pi 在收到 start 时就把 partial 消息放进上下文，之后每个事件都替换它；goPi 的 ai.Event 只带增量、
// 没有 partial，所以这里只在最后追加一次最终消息。界面要的累积内容由前端自己从增量拼出来。
func streamAssistantResponse(ctx context.Context, cur *Context, cfg *LoopConfig, emit EmitFunc, request int) *ai.AssistantMessage {
	messages := cur.Messages
	if cfg.TransformContext != nil {
		var err error
		messages, err = cfg.TransformContext(ctx, messages)
		if err != nil {
			return emitFailedResponse(ctx, cur, cfg, emit, err)
		}
	}
	if cfg.ConvertToLLM != nil {
		messages = cfg.ConvertToLLM(messages)
	}

	conv := ai.Context{SystemPrompt: cur.SystemPrompt, Messages: messages, Tools: toolDefinitions(cur.Tools)}

	opts := cfg.StreamOptions
	if cfg.EmitRequestSent {
		userOnRequest := opts.OnRequest
		opts.OnRequest = func(body []byte) {
			// provider 在发 HTTP 请求之前、在它自己的 goroutine 里调用 OnRequest，早于 start 事件，
			// 所以 request_sent 一定在 message_start 之前（契约规则 5）。复制一份：body 之后可能被复用。
			emit(RequestSent{Turn: request, Provider: cfg.Model.Provider, Body: append([]byte(nil), body...)})
			if userOnRequest != nil {
				userOnRequest(body)
			}
		}
	}

	var raw *rawCollector
	if cfg.EmitResponseRaw {
		raw = &rawCollector{}
		userOnRaw := opts.OnRawEvent
		opts.OnRawEvent = func(event, data string) {
			raw.add(event, data)
			if userOnRaw != nil {
				userOnRaw(event, data)
			}
		}
	}

	provider := cfg.Provider
	if provider == nil {
		return emitFailedResponse(ctx, cur, cfg, emit, errors.New("no provider configured"))
	}
	if cfg.OnModelRequest != nil {
		cfg.OnModelRequest(cfg.Model, conv, opts)
	}
	stream := provider.Stream(ctx, cfg.Model, conv, opts)

	started := false
	for ev := range stream.All() {
		switch ev.Type {
		case ai.EventStart:
			// 消息头：provider 已经把内容清空了，这里再确保一次（契约：message_start 的 content 为 []）。
			header := *ev.Message
			header.Content = []ai.Content{}
			emit(MessageStart{Message: &header})
			started = true
		case ai.EventTextStart, ai.EventTextDelta, ai.EventTextEnd,
			ai.EventThinkingStart, ai.EventThinkingDelta, ai.EventThinkingEnd,
			ai.EventToolCallStart, ai.EventToolCallDelta, ai.EventToolCallEnd:
			if started {
				emit(MessageUpdate{AssistantMessageEvent: ev})
			}
		case ai.EventDone, ai.EventError:
			// 最终消息从 Result() 取，见下面。
		}
	}

	final := stream.Result()
	// 请求还没发出去就失败了（例如连不上），provider 不发 start：这时补一个 message_start，
	// 保证每条消息都是 start / end 成对的。
	if !started {
		emit(MessageStart{Message: final})
	}
	emit(MessageEnd{Message: final})
	// 原始流在 message_end 之后发：provider 在关闭流之前已经交出了全部原始事件（OnRawEvent 在它的 goroutine
	// 里同步调用），所以这时拿到的是完整的。
	if raw != nil {
		if ev, ok := raw.event(request, cfg.Model.Provider); ok {
			emit(ev)
		}
	}
	cur.Messages = append(cur.Messages, final)
	return final
}

// rawCollector 收集一次请求的原始流（ResponseRaw）。OnRawEvent 在 provider 的 goroutine 里调用，所以带锁。
// 最多保留 maxRawBytes 字节：很长的回复有成千上万个片段，全部放进事件日志太占内存。
type rawCollector struct {
	mu        sync.Mutex
	events    []RawEvent
	size      int
	truncated bool
}

const maxRawBytes = 2 << 20 // 2 MiB

func (r *rawCollector) add(event, data string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size+len(event)+len(data) > maxRawBytes {
		r.truncated = true
		return
	}
	r.size += len(event) + len(data)
	r.events = append(r.events, RawEvent{Event: event, Data: data})
}

// event 返回要发出的 ResponseRaw；provider 一个原始事件都没交出来（例如 faux 以外不支持的、或者没连上）时不发。
func (r *rawCollector) event(turn int, provider string) (ResponseRaw, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 && !r.truncated {
		return ResponseRaw{}, false
	}
	return ResponseRaw{Turn: turn, Provider: provider, Events: r.events, Truncated: r.truncated}, true
}

// emitFailedResponse 在请求模型之前就失败时（钩子返回 error、没配置 provider），
// 造一条 stopReason 为 error 的 assistant 消息，像 provider 出错一样发出去。
// ctx 已经被取消时记为 aborted：失败多半就是中断引起的。
func emitFailedResponse(ctx context.Context, cur *Context, cfg *LoopConfig, emit EmitFunc, err error) *ai.AssistantMessage {
	stop := ai.StopReasonError
	if ctx.Err() != nil {
		stop = ai.StopReasonAborted
	}
	m := &ai.AssistantMessage{
		Content:      []ai.Content{},
		API:          cfg.Model.API,
		Provider:     cfg.Model.Provider,
		Model:        cfg.Model.ID,
		StopReason:   stop,
		ErrorMessage: err.Error(),
		Timestamp:    time.Now().UnixMilli(),
	}
	emit(MessageStart{Message: m})
	emit(MessageEnd{Message: m})
	cur.Messages = append(cur.Messages, m)
	return m
}

// toolDefinitions 取出发给模型的工具定义（名字、描述、参数 schema）。
func toolDefinitions(tools []*Tool) []ai.Tool {
	if len(tools) == 0 {
		return nil
	}
	defs := make([]ai.Tool, len(tools))
	for i, t := range tools {
		defs[i] = t.Tool
	}
	return defs
}
