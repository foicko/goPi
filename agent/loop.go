package agent

import (
	"context"
	"errors"
	"time"

	"gopi/ai"
)

// Tool workers may emit concurrently. Callers that require ordering must serialize events.
type EmitFunc func(Event)

func RunAgentLoop(ctx context.Context, prompts []ai.Message, c Context, cfg LoopConfig, emit EmitFunc) []ai.Message {
	cur := c
	cur.Messages = append(append([]ai.Message(nil), c.Messages...), prompts...)
	newMessages := append([]ai.Message(nil), prompts...)

	emit(AgentStart{})
	emit(TurnStart{})
	for _, m := range prompts {
		emit(MessageStart{Message: m})
		emit(MessageEnd{Message: m})
	}

	runLoop(ctx, &cur, &newMessages, &cfg, emit)
	return newMessages
}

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

// Steering interrupts between turns. Follow-ups wait until the tool loop drains.
func runLoop(ctx context.Context, cur *Context, newMessages *[]ai.Message, cfg *LoopConfig, emit EmitFunc) {
	pending := poll(cfg.GetSteeringMessages)
	for {
		for _, m := range pending {
			emit(MessageStart{Message: m})
			emit(MessageEnd{Message: m})
			cur.Messages = append(cur.Messages, m)
			*newMessages = append(*newMessages, m)
		}

		message := streamAssistantResponse(ctx, cur, cfg, emit)
		*newMessages = append(*newMessages, message)

		if message.StopReason == ai.StopReasonError || message.StopReason == ai.StopReasonAborted {
			emit(TurnEnd{Message: message})
			emit(AgentEnd{Messages: *newMessages})
			return
		}

		toolCalls := message.ToolCalls()
		var toolResults []*ai.ToolResultMessage
		hasMoreToolCalls := false
		if len(toolCalls) > 0 {
			var batch executedToolCallBatch
			if message.StopReason == ai.StopReasonLength {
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

		if ctx.Err() != nil {
			emit(AgentEnd{Messages: *newMessages})
			return
		}

		// Keep messages retractable while preparing the next turn.
		if cfg.HasQueuedMessages == nil {
			pending = nextMessages(cfg, hasMoreToolCalls)
			if !hasMoreToolCalls && len(pending) == 0 {
				break
			}
		} else if !hasMoreToolCalls && !cfg.HasQueuedMessages() {
			break
		}
		if cfg.PrepareNextTurn != nil {
			if messages := cfg.PrepareNextTurn(ctx); messages != nil {
				cur.Messages = messages
			}
		}
		if ctx.Err() != nil {
			break
		}
		if cfg.HasQueuedMessages != nil {
			pending = nextMessages(cfg, hasMoreToolCalls)
			if !hasMoreToolCalls && len(pending) == 0 {
				break
			}
		}
		emit(TurnStart{})
	}
	emit(AgentEnd{Messages: *newMessages})
}

func nextMessages(cfg *LoopConfig, toolsPending bool) []ai.Message {
	if steering := poll(cfg.GetSteeringMessages); len(steering) > 0 || toolsPending {
		return steering
	}
	return poll(cfg.GetFollowUpMessages)
}

func poll(get func() []ai.Message) []ai.Message {
	if get == nil {
		return nil
	}
	return get()
}

func streamAssistantResponse(ctx context.Context, cur *Context, cfg *LoopConfig, emit EmitFunc) *ai.AssistantMessage {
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
		}
	}

	final := stream.Result()
	if !started {
		emit(MessageStart{Message: final})
	}
	emit(MessageEnd{Message: final})
	cur.Messages = append(cur.Messages, final)
	return final
}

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
