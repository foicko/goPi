package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"gopi/ai"
)

const (
	msgOperationAborted = "Operation aborted"
	msgToolBlocked      = "Tool execution was blocked"
	msgSkippedSteering  = "Skipped due to queued user steering message."
	msgTruncatedCall    = `Tool call "%s" was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the tool call with complete arguments.`
)

type executedToolCallBatch struct {
	messages  []*ai.ToolResultMessage
	terminate bool
}

type preparedToolCall struct {
	toolCall ai.ToolCall
	tool     *Tool
	args     json.RawMessage
}

type immediateOutcome struct {
	result  ToolResult
	isError bool
}

type executedOutcome struct {
	result     ToolResult
	isError    bool
	durationMs int64
}

type finalizedOutcome struct {
	toolCall   ai.ToolCall
	result     ToolResult
	isError    bool
	durationMs int64
}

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

func executeToolCalls(ctx context.Context, cur *Context, msg *ai.AssistantMessage, cfg *LoopConfig, emit EmitFunc) executedToolCallBatch {
	toolCalls := msg.ToolCalls()
	if cfg.ToolExecution == ToolExecutionSequential {
		return executeToolCallsSequential(ctx, cur, msg, toolCalls, cfg, emit)
	}
	// Partition consecutive parallel-capable calls from sequential ones so read-only
	// calls run concurrently while stateful calls (shell, edit, write, ask_user)
	// preserve ordering and recheck approval after prior calls finish.
	var finals []finalizedOutcome
	var messages []*ai.ToolResultMessage
	i := 0
	for i < len(toolCalls) {
		if i > 0 && hasSteering(cfg) {
			sk := skipRemainingToolCalls(toolCalls[i:], emit)
			finals = append(finals, sk.finals...)
			messages = append(messages, sk.messages...)
			break
		}
		if isSequentialTool(cur.Tools, toolCalls[i].Name) {
			fin, m := runSingleToolCall(ctx, cur, msg, toolCalls[i], cfg, emit)
			finals = append(finals, fin)
			messages = append(messages, m)
			i++
			continue
		}
		j := i + 1
		for j < len(toolCalls) && !isSequentialTool(cur.Tools, toolCalls[j].Name) {
			j++
		}
		if j-i == 1 {
			fin, m := runSingleToolCall(ctx, cur, msg, toolCalls[i], cfg, emit)
			finals = append(finals, fin)
			messages = append(messages, m)
		} else {
			seg := executeToolCallsParallelSegment(ctx, cur, msg, toolCalls[i:j], cfg, emit)
			finals = append(finals, seg.finals...)
			messages = append(messages, seg.messages...)
		}
		i = j
	}
	return executedToolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(finals)}
}

func isSequentialTool(tools []*Tool, name string) bool {
	t := findTool(tools, name)
	return t != nil && t.ExecutionMode == ToolExecutionSequential
}

func hasSteering(cfg *LoopConfig) bool {
	return cfg.HasSteeringMessages != nil && cfg.HasSteeringMessages()
}

type toolSegmentResult struct {
	finals   []finalizedOutcome
	messages []*ai.ToolResultMessage
}

func skipRemainingToolCalls(toolCalls []ai.ToolCall, emit EmitFunc) toolSegmentResult {
	var res toolSegmentResult
	for _, tc := range toolCalls {
		emit(ToolExecutionStart{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments})
		fin := finalizedOutcome{toolCall: tc, result: createErrorToolResult(msgSkippedSteering), isError: true}
		emitToolExecutionEnd(fin, emit)
		m := createToolResultMessage(fin)
		emitToolResultMessage(m, emit)
		res.finals = append(res.finals, fin)
		res.messages = append(res.messages, m)
	}
	return res
}

func runSingleToolCall(ctx context.Context, cur *Context, msg *ai.AssistantMessage, tc ai.ToolCall, cfg *LoopConfig, emit EmitFunc) (finalizedOutcome, *ai.ToolResultMessage) {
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
	return fin, m
}

func executeToolCallsSequential(ctx context.Context, cur *Context, msg *ai.AssistantMessage, toolCalls []ai.ToolCall, cfg *LoopConfig, emit EmitFunc) executedToolCallBatch {
	var finals []finalizedOutcome
	var messages []*ai.ToolResultMessage

	for i, tc := range toolCalls {
		if i > 0 && hasSteering(cfg) {
			sk := skipRemainingToolCalls(toolCalls[i:], emit)
			finals = append(finals, sk.finals...)
			messages = append(messages, sk.messages...)
			break
		}
		fin, m := runSingleToolCall(ctx, cur, msg, tc, cfg, emit)
		finals = append(finals, fin)
		messages = append(messages, m)
	}

	return executedToolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(finals)}
}

func executeToolCallsParallelSegment(ctx context.Context, cur *Context, msg *ai.AssistantMessage, toolCalls []ai.ToolCall, cfg *LoopConfig, emit EmitFunc) toolSegmentResult {
	finals := make([]finalizedOutcome, len(toolCalls))
	var runs []func()

	for i, tc := range toolCalls {
		emit(ToolExecutionStart{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments})

		prepared, immediate := prepareToolCall(ctx, cur, msg, tc, cfg)
		if immediate != nil {
			finals[i] = finalizedOutcome{toolCall: tc, result: immediate.result, isError: immediate.isError}
			emitToolExecutionEnd(finals[i], emit)
			continue
		}

		runs = append(runs, func() {
			if ctx.Err() != nil {
				finals[i] = finalizedOutcome{toolCall: tc, result: createErrorToolResult(msgOperationAborted), isError: true}
			} else {
				executed := executePreparedToolCall(ctx, prepared, toolUpdateEmitter(tc, emit))
				finals[i] = finalizeExecutedToolCall(ctx, cur, msg, prepared, executed, cfg)
			}
			emitToolExecutionEnd(finals[i], emit)
		})
	}

	var wg sync.WaitGroup
	var panics sync.Once
	var failure any
	for _, run := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if v := recover(); v != nil {
					panics.Do(func() { failure = v })
				}
			}()
			run()
		}()
	}
	wg.Wait()
	if failure != nil {
		panic(failure)
	}

	messages := make([]*ai.ToolResultMessage, len(finals))
	for i, fin := range finals {
		messages[i] = createToolResultMessage(fin)
		emitToolResultMessage(messages[i], emit)
	}
	return toolSegmentResult{finals: finals, messages: messages}
}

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

func prepareToolCall(ctx context.Context, cur *Context, msg *ai.AssistantMessage, tc ai.ToolCall, cfg *LoopConfig) (*preparedToolCall, *immediateOutcome) {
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

func toolUpdateEmitter(tc ai.ToolCall, emit EmitFunc) ToolUpdateFunc {
	return func(partial ToolResult) {
		emit(ToolExecutionUpdate{ToolCallID: tc.ID, ToolName: tc.Name, Args: tc.Arguments, PartialResult: partial})
	}
}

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
	durationMs := max(1, time.Since(start).Milliseconds())

	mu.Lock()
	accepting = false
	mu.Unlock()

	if err != nil {
		return executedOutcome{result: createErrorToolResult(err.Error()), isError: true, durationMs: durationMs}
	}
	return executedOutcome{result: result, isError: result.IsError, durationMs: durationMs}
}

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

func createErrorToolResult(message string) ToolResult {
	return ToolResult{Content: []ai.Content{ai.TextContent{Text: message}}}
}

func emitToolExecutionEnd(f finalizedOutcome, emit EmitFunc) {
	emit(ToolExecutionEnd{ToolCallID: f.toolCall.ID, ToolName: f.toolCall.Name, Result: f.result, IsError: f.isError, DurationMs: f.durationMs})
}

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
