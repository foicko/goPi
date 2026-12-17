package compaction

import (
	"reflect"
	"slices"

	"gopi/ai"
)

// RequestSnapshot holds the model input after the agent's context conversion.
// Request and tool blocks are immutable; only the message slice is copied.
type RequestSnapshot struct {
	model   ai.Model
	context ai.Context
	options ai.StreamOptions
}

func SnapshotRequest(model ai.Model, context ai.Context, options ai.StreamOptions) *RequestSnapshot {
	context.Messages = slices.Clone(context.Messages)
	return &RequestSnapshot{
		model: model, context: context,
		options: ai.StreamOptions{MaxTokens: options.MaxTokens, Reasoning: options.Reasoning},
	}
}

func (s Summarizer) prefixRequest(p *Preparation, instructions string) (ai.Context, ai.StreamOptions, bool) {
	last := s.LastRequest
	if last == nil || len(p.prefix) == 0 || len(p.prefix) > len(last.context.Messages) {
		return ai.Context{}, ai.StreamOptions{}, false
	}
	model := s.Model
	if (model.API != ai.APIAnthropicMessages && model.API != ai.APIOpenAIResponses) ||
		model.API != last.model.API || model.Provider != last.model.Provider ||
		model.ID != last.model.ID || model.BaseURL != last.model.BaseURL ||
		model.Reasoning != last.model.Reasoning || model.SupportsImages() != last.model.SupportsImages() ||
		s.ThinkingLevel != last.options.Reasoning {
		return ai.Context{}, ai.StreamOptions{}, false
	}
	prefix := last.context.Messages[:len(p.prefix)]
	if !reflect.DeepEqual(prefix, p.prefix) || (model.SupportsImages() && containsImages(last.context.Messages)) {
		return ai.Context{}, ai.StreamOptions{}, false
	}

	instruction := summarizationPrompt
	if p.PreviousSummary != "" {
		instruction = "The opening checkpoint is the previous summary. Update it using the later messages above.\n\n" + instruction
	}
	if p.IsSplitTurn {
		instruction += "\n\nPreserve the current task's original request, work completed so far, and context needed to resume its remaining steps."
	}
	instruction += "\n\nReturn only the summary. Do not continue the task or call tools."
	if instructions != "" {
		instruction += "\n\nAdditional focus: " + instructions
	}
	instruction += p.sources.prefixIndex(p.prefix)
	conv := last.context
	conv.Messages = append(slices.Clone(prefix), &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: instruction}}})
	return conv, last.options, true
}

func containsImages(messages []ai.Message) bool {
	for _, message := range messages {
		var content []ai.Content
		switch m := message.(type) {
		case *ai.UserMessage:
			content = m.Content
		case *ai.ToolResultMessage:
			content = m.Content
		}
		for _, block := range content {
			if _, ok := block.(ai.ImageContent); ok {
				return true
			}
		}
	}
	return false
}
