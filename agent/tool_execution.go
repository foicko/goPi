package agent

// 对应 pi 的 packages/agent/src/agent-loop.ts 的后半部分：工具执行链。
//
//	executeToolCalls                  ← executeToolCalls（选串行还是并行）
//	executeToolCallsSequential        ← executeToolCallsSequential
//	executeToolCallsParallel          ← executeToolCallsParallel
//	prepareToolCall                   ← prepareToolCall（找工具、改写参数、校验、BeforeToolCall）
//	executePreparedToolCall           ← executePreparedToolCall（真正执行，收集流式进度）
//	finalizeExecutedToolCall          ← finalizeExecutedToolCall（AfterToolCall 改写结果）
//	failToolCallsFromTruncatedMessage ← failToolCallsFromTruncatedMessage
//	createErrorToolResult / createToolResultMessage / emitToolExecutionEnd / emitToolResultMessage ← 同名函数
//
// 每个工具调用都走同一条链：
//
//	tool_execution_start → prepare ─┬─ 立即有结果（找不到工具、参数无效、被拒绝、被中断）
//	                                └─ execute → finalize
//	                     → tool_execution_end → toolResult 消息（message_start / message_end）
//
// 关键的不变量（契约规则 15）：assistant 消息里的每个工具调用都必须有一条 toolResult 消息，
// 否则下一次请求模型会因为孤立的 tool_use 报 400。所以链上每一步出错都变成一条错误结果，绝不跳过。
//
// 和 pi 的区别：pi 在中断后 break，剩下的工具调用没有任何事件和结果（下次请求时由 transformMessages 合成）。
// goPi 不 break：prepareToolCall 一开头检查 ctx，剩下的调用立刻得到 "Operation aborted" 结果，
// 于是会话历史和界面上不会留下没有结局的工具调用。

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"gopi/ai"
)

// 错误结果的文字，和 pi 相同。
const (
	msgOperationAborted = "Operation aborted"
	msgToolBlocked      = "Tool execution was blocked"
	msgTruncatedCall    = `Tool call "%s" was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the tool call with complete arguments.`
)

// executedToolCallBatch 是一批工具调用的结果。terminate 为 true 表示每个工具都要求停下（见 ToolResult.Terminate）。
type executedToolCallBatch struct {
	messages  []*ai.ToolResultMessage
	terminate bool
}

// preparedToolCall 是通过了准备阶段、可以执行的调用（pi 的 PreparedToolCall）。
type preparedToolCall struct {
	toolCall ai.ToolCall
	tool     *Tool
	args     json.RawMessage
}

// immediateOutcome 是准备阶段就得出的结果，不需要执行（pi 的 ImmediateToolCallOutcome）。
type immediateOutcome struct {
	result  ToolResult
	isError bool
}

// executedOutcome 是执行完的结果（pi 的 ExecutedToolCallOutcome）。
type executedOutcome struct {
	result     ToolResult
	isError    bool
	durationMs int64
}

// finalizedOutcome 是一个工具调用的最终结局，用来发 tool_execution_end 和造 toolResult 消息
// （pi 的 AgentToolCallOutcome）。durationMs 为 0 表示没有真正执行。
type finalizedOutcome struct {
	toolCall   ai.ToolCall
	result     ToolResult
	isError    bool
	durationMs int64
}

// failToolCallsFromTruncatedMessage 在 stopReason 为 length 时调用：每个工具调用都不执行，直接给错误结果。
// terminate 为 false，所以循环会继续，让模型用完整的参数重发。
func failToolCallsFromTruncatedMessage(toolCalls []ai.ToolCall, emit EmitFunc) executedToolCallBatch {
	var messages []*ai.ToolResultMessage
	for _, tc := range toolCalls {
		emit(ToolExecutionStart{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments})
		fin := finalizedOutcome{toolCall: tc, result: createErrorToolResult(fmt.Sprintf(msgTruncatedCall, tc.Name)), isError: true}
		emitToolExecutionEnd(fin, emit)
		m := createToolResultMessage(fin)
		emitToolResultMessage(m, emit)
		messages = append(messages, m)
	}
	return executedToolCallBatch{messages: messages}
}

// executeToolCalls 执行一条 assistant 消息里的全部工具调用。
// 配置要求串行，或者这一批里有任何一个工具声明自己必须串行，就整批串行；否则并行。
func executeToolCalls(ctx context.Context, cur *Context, msg *ai.AssistantMessage, cfg *LoopConfig, emit EmitFunc) executedToolCallBatch {
	toolCalls := msg.ToolCalls()
	sequential := cfg.ToolExecution == ToolExecutionSequential
	for _, tc := range toolCalls {
		if t := findTool(cur.Tools, tc.Name); t != nil && t.ExecutionMode == ToolExecutionSequential {
			sequential = true
		}
	}
	if sequential {
		return executeToolCallsSequential(ctx, cur, msg, toolCalls, cfg, emit)
	}
	return executeToolCallsParallel(ctx, cur, msg, toolCalls, cfg, emit)
}

// executeToolCallsSequential 一个接一个地处理：start → prepare → execute → finalize → end → toolResult。
func executeToolCallsSequential(ctx context.Context, cur *Context, msg *ai.AssistantMessage, toolCalls []ai.ToolCall, cfg *LoopConfig, emit EmitFunc) executedToolCallBatch {
	var finals []finalizedOutcome
	var messages []*ai.ToolResultMessage

	for _, tc := range toolCalls {
		emit(ToolExecutionStart{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments})

		var fin finalizedOutcome
		prepared, immediate := prepareToolCall(ctx, cur, msg, tc, cfg)
		if immediate != nil {
			fin = finalizedOutcome{toolCall: tc, result: immediate.result, isError: immediate.isError}
		} else {
			executed := executePreparedToolCall(ctx, prepared, toolUpdateEmitter(tc, emit))
			fin = finalizeExecutedToolCall(ctx, cur, msg, prepared, executed, cfg)
		}

		emitToolExecutionEnd(fin, emit)
		m := createToolResultMessage(fin)
		emitToolResultMessage(m, emit)
		finals = append(finals, fin)
		messages = append(messages, m)
		// pi 在这里检查 signal.aborted 后 break；goPi 继续，剩下的调用在 prepareToolCall 里立刻得到中断结果。
	}

	return executedToolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(finals)}
}

// executeToolCallsParallel 分两步：
//
//  1. 按顺序给每个调用发 tool_execution_start 并准备（校验、审批）。审批因此一次只问一个（契约规则 19），
//     准备阶段就有结果的调用马上发 tool_execution_end。
//  2. 所有调用都准备好之后，再同时执行需要执行的那些，谁先完成谁先发 tool_execution_end。
//
// 最后按原来的顺序发 toolResult 消息：模型看到的结果顺序和它发出调用的顺序一致，和谁先跑完无关。
func executeToolCallsParallel(ctx context.Context, cur *Context, msg *ai.AssistantMessage, toolCalls []ai.ToolCall, cfg *LoopConfig, emit EmitFunc) executedToolCallBatch {
	finals := make([]finalizedOutcome, len(toolCalls))
	// runs 是第 2 步要执行的函数（pi 里是放进 finalizedCalls 数组的 async 闭包）。
	var runs []func()

	for i, tc := range toolCalls {
		emit(ToolExecutionStart{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments})

		prepared, immediate := prepareToolCall(ctx, cur, msg, tc, cfg)
		if immediate != nil {
			finals[i] = finalizedOutcome{toolCall: tc, result: immediate.result, isError: immediate.isError}
			emitToolExecutionEnd(finals[i], emit)
			continue
		}

		// 循环变量 i、tc 在 Go 1.22 起每次迭代都是新的，闭包里直接用是安全的。
		runs = append(runs, func() {
			if ctx.Err() != nil {
				// 准备完之后、执行之前被中断（例如后面某个调用等审批时用户点了中断）。
				finals[i] = finalizedOutcome{toolCall: tc, result: createErrorToolResult(msgOperationAborted), isError: true}
			} else {
				executed := executePreparedToolCall(ctx, prepared, toolUpdateEmitter(tc, emit))
				finals[i] = finalizeExecutedToolCall(ctx, cur, msg, prepared, executed, cfg)
			}
			emitToolExecutionEnd(finals[i], emit)
		})
	}

	// 第 2 步：每个调用一个 goroutine，WaitGroup 等全部结束（pi 的 Promise.all）。
	// 每个 goroutine 只写 finals 里属于自己的那一格，所以不需要锁。
	var wg sync.WaitGroup
	for _, run := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run()
		}()
	}
	wg.Wait()

	messages := make([]*ai.ToolResultMessage, len(finals))
	for i, fin := range finals {
		messages[i] = createToolResultMessage(fin)
		emitToolResultMessage(messages[i], emit)
	}
	return executedToolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(finals)}
}

// shouldTerminateToolBatch：一批里每个工具都要求终止，才终止。只有一部分要求时，模型仍需要看到其余工具的结果。
func shouldTerminateToolBatch(finals []finalizedOutcome) bool {
	if len(finals) == 0 {
		return false
	}
	for _, f := range finals {
		if !f.result.Terminate {
			return false
		}
	}
	return true
}

// prepareToolCall 决定一个工具调用能不能执行。返回 prepared（可以执行）或 immediate（直接得出结果）之一。
//
// 顺序：已中断？→ 找工具 → PrepareArguments → 按 schema 校验 → BeforeToolCall（审批）→ 审批期间被中断？
// 任何一步失败都是一条写给模型看的错误结果，不会让整个循环失败。
func prepareToolCall(ctx context.Context, cur *Context, msg *ai.AssistantMessage, tc ai.ToolCall, cfg *LoopConfig) (*preparedToolCall, *immediateOutcome) {
	// goPi 加的：已经中断了就不必再找工具、问审批。
	if ctx.Err() != nil {
		return nil, &immediateOutcome{result: createErrorToolResult(msgOperationAborted), isError: true}
	}

	tool := findTool(cur.Tools, tc.Name)
	if tool == nil {
		return nil, &immediateOutcome{result: createErrorToolResult(fmt.Sprintf("Tool %s not found", tc.Name)), isError: true}
	}

	call := tc
	if tool.PrepareArguments != nil {
		call.Arguments = tool.PrepareArguments(tc.Arguments)
	}
	args, err := ai.ValidateToolArguments(tool.Tool, call)
	if err != nil {
		return nil, &immediateOutcome{result: createErrorToolResult(err.Error()), isError: true}
	}

	if cfg.BeforeToolCall != nil {
		before, err := cfg.BeforeToolCall(ctx, BeforeToolCallContext{AssistantMessage: msg, ToolCall: tc, Args: args, Context: cur})
		// 审批可能等了很久，期间用户点了中断：不管审批结果如何，都按中断处理。
		if ctx.Err() != nil {
			return nil, &immediateOutcome{result: createErrorToolResult(msgOperationAborted), isError: true}
		}
		if err != nil {
			return nil, &immediateOutcome{result: createErrorToolResult(err.Error()), isError: true}
		}
		if before.Block {
			reason := before.Reason
			if reason == "" {
				reason = msgToolBlocked
			}
			r := createErrorToolResult(reason)
			r.Terminate = before.Terminate
			return nil, &immediateOutcome{result: r, isError: true}
		}
	}

	return &preparedToolCall{toolCall: tc, tool: tool, args: args}, nil
}

// toolUpdateEmitter 把工具的进度回调变成 tool_execution_update 事件（pi 的 emitToolExecutionUpdate）。
func toolUpdateEmitter(tc ai.ToolCall, emit EmitFunc) ToolUpdateFunc {
	return func(partial ToolResult) {
		emit(ToolExecutionUpdate{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments, PartialResult: partial})
	}
}

// executePreparedToolCall 真正执行工具，计时，并保证 Execute 返回之后不再有 tool_execution_update。
//
// 工具可能在自己起的 goroutine 里调用 onUpdate（例如 bash 的输出读取协程），Execute 返回时那个协程可能还没停。
// 如果它晚到的 update 排在 tool_execution_end 后面，界面就乱了（契约规则 13）。
// pi 用 acceptingUpdates 标志加 await 已发出的 update 解决；Go 里用一把锁：
// update 在锁里检查标志并发出事件，Execute 返回后在锁里把标志关掉，之后的 update 都被丢弃。
func executePreparedToolCall(ctx context.Context, p *preparedToolCall, onUpdate ToolUpdateFunc) executedOutcome {
	var mu sync.Mutex
	accepting := true
	update := func(partial ToolResult) {
		mu.Lock()
		defer mu.Unlock()
		if accepting {
			onUpdate(partial)
		}
	}

	start := time.Now()
	result, err := safeExecute(ctx, p, update)
	// 至少记 1 毫秒：durationMs 为 0（字段省略）在契约里表示"没有真正执行"。
	durationMs := max(1, time.Since(start).Milliseconds())

	mu.Lock()
	accepting = false
	mu.Unlock()

	if err != nil {
		return executedOutcome{result: createErrorToolResult(err.Error()), isError: true, durationMs: durationMs}
	}
	return executedOutcome{result: result, isError: result.IsError, durationMs: durationMs}
}

// safeExecute 调用 Execute，并把 panic 变成 error：一个工具的 bug 不应该让整个进程（服务器上的所有会话）崩溃。
// 这是 pi 的 try/catch 在 Go 里的对应。
func safeExecute(ctx context.Context, p *preparedToolCall, update ToolUpdateFunc) (result ToolResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool %s panicked: %v", p.tool.Name, r)
		}
	}()
	if p.tool.Execute == nil {
		return ToolResult{}, fmt.Errorf("tool %s has no Execute function", p.tool.Name)
	}
	return p.tool.Execute(ctx, p.toolCall.ID, p.args, update)
}

// finalizeExecutedToolCall 调用 AfterToolCall，按它返回的非 nil 字段改写结果。
func finalizeExecutedToolCall(ctx context.Context, cur *Context, msg *ai.AssistantMessage, p *preparedToolCall, e executedOutcome, cfg *LoopConfig) finalizedOutcome {
	result, isError := e.result, e.isError
	if cfg.AfterToolCall != nil {
		after, err := cfg.AfterToolCall(ctx, AfterToolCallContext{
			AssistantMessage: msg, ToolCall: p.toolCall, Args: p.args, Result: result, IsError: isError, Context: cur,
		})
		switch {
		case err != nil:
			result, isError = createErrorToolResult(err.Error()), true
		case after != nil:
			if after.Content != nil {
				result.Content = after.Content
			}
			if after.Details != nil {
				result.Details = after.Details
			}
			if after.Terminate != nil {
				result.Terminate = *after.Terminate
			}
			if after.IsError != nil {
				isError = *after.IsError
			}
		}
	}
	return finalizedOutcome{toolCall: p.toolCall, result: result, isError: isError, durationMs: e.durationMs}
}

// createErrorToolResult 造一个只有一段文字的错误结果。
func createErrorToolResult(message string) ToolResult {
	return ToolResult{Content: []ai.Content{ai.TextContent{Text: message}}}
}

func emitToolExecutionEnd(f finalizedOutcome, emit EmitFunc) {
	emit(ToolExecutionEnd{ToolCallID: f.toolCall.ID, ToolName: f.toolCall.Name, Result: f.result, IsError: f.isError, DurationMs: f.durationMs})
}

// createToolResultMessage 把最终结局变成发给模型的 toolResult 消息。Details 序列化成 JSON 保存，
// 这样会话文件里也有它（界面重放时需要），但 provider 不会把它发给模型。
func createToolResultMessage(f finalizedOutcome) *ai.ToolResultMessage {
	content := f.result.Content
	if content == nil {
		content = []ai.Content{}
	}
	var details json.RawMessage
	if f.result.Details != nil {
		if b, err := json.Marshal(f.result.Details); err == nil && string(b) != "null" {
			details = b
		}
	}
	return &ai.ToolResultMessage{
		ToolCallID: f.toolCall.ID,
		ToolName:   f.toolCall.Name,
		Content:    content,
		Details:    details,
		IsError:    f.isError,
		Timestamp:  time.Now().UnixMilli(),
	}
}

func emitToolResultMessage(m *ai.ToolResultMessage, emit EmitFunc) {
	emit(MessageStart{Message: m})
	emit(MessageEnd{Message: m})
}

func findTool(tools []*Tool, name string) *Tool {
	for _, t := range tools {
		if t.Name == name {
			return t
		}
	}
	return nil
}
