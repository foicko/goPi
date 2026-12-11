package openai

import (
	"slices"

	"gopi/ai"
)

const (
	requestImageBudget = 16 << 20
	imageRemovalBatch  = 4 << 20
)

func imageBlocks(message ai.Message) []ai.Content {
	switch m := message.(type) {
	case *ai.UserMessage:
		return m.Content
	case *ai.ToolResultMessage:
		return m.Content
	default:
		return nil
	}
}

// Drop the oldest occurrences in batches so small additions can reuse the
// request prefix. Copy only affected messages; the transcript still has every image.
func limitRequestImages(messages []ai.Message) []ai.Message {
	total := 0
	for _, message := range messages {
		for _, block := range imageBlocks(message) {
			if image, ok := block.(ai.ImageContent); ok {
				total += len(image.Data)
			}
		}
	}
	if total <= requestImageBudget {
		return messages
	}
	excess := total - requestImageBudget
	remove := (excess + imageRemovalBatch - 1) / imageRemovalBatch * imageRemovalBatch
	result := slices.Clone(messages)
	for mi, message := range messages {
		content := imageBlocks(message)
		var replaced []ai.Content
		for i, block := range content {
			if remove <= 0 {
				break
			}
			if image, ok := block.(ai.ImageContent); ok {
				if replaced == nil {
					replaced = slices.Clone(content)
				}
				replaced[i] = ai.TextContent{Text: "[Earlier image omitted from the model request to fit the image budget.]"}
				remove -= len(image.Data)
			}
		}
		if replaced != nil {
			switch m := message.(type) {
			case *ai.UserMessage:
				copy := *m
				copy.Content = replaced
				result[mi] = &copy
			case *ai.ToolResultMessage:
				copy := *m
				copy.Content = replaced
				result[mi] = &copy
			}
		}
		if remove <= 0 {
			break
		}
	}
	return result
}
