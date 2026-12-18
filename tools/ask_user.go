package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/protocol"
)

const AskUserToolName = "ask_user"

const maxQuestionOptions = 4

var AskUserPrompt = PromptContribution{
	Snippet: "Ask the user a question, optionally with suggested answers",
	Guidelines: []string{
		"Use ask_user only when a decision materially changes the work and cannot be inferred from the request, the code or sensible defaults. Do not ask to confirm routine steps. Put the recommended option first.",
	},
}

var askUserSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "question": {"type": "string", "description": "One clear question that stands on its own"},
    "options": {
      "type": "array",
      "maxItems": 4,
      "description": "Up to 4 suggested answers, recommended first. The user may also type their own answer.",
      "items": {
        "type": "object",
        "properties": {
          "label": {"type": "string", "description": "Short answer, 1-6 words"},
          "description": {"type": "string", "description": "Optional consequence of choosing it"}
        },
        "required": ["label"]
      }
    }
  },
  "required": ["question"]
}`)

func NewAskUserTool() *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name:        AskUserToolName,
			Description: "Ask the user one question and wait for the answer. The user can pick a suggested option, type their own answer, or skip.",
			Parameters:  askUserSchema,
		},
		Label:         AskUserToolName,
		ExecutionMode: agent.ToolExecutionSequential,
		Execute: func(ctx context.Context, toolCallID string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var q protocol.Question
			if err := json.Unmarshal(args, &q); err != nil {
				return agent.ToolResult{}, err
			}
			q.Question = strings.TrimSpace(q.Question)
			if q.Question == "" {
				return agent.ToolResult{}, errors.New("question must not be empty")
			}
			opts := q.Options[:0]
			for _, o := range q.Options {
				if o.Label = strings.TrimSpace(o.Label); o.Label != "" {
					o.Description = strings.TrimSpace(o.Description)
					opts = append(opts, o)
				}
			}
			if len(opts) > maxQuestionOptions {
				return agent.ToolResult{}, fmt.Errorf("at most %d options", maxQuestionOptions)
			}
			q.Options = opts
			ask := protocol.AskFrom(ctx)
			if ask == nil {
				return agent.ToolResult{}, errors.New("No user can answer questions in this mode. Decide yourself and state the assumption you made.")
			}
			a, err := ask(ctx, toolCallID, AskUserToolName, q)
			if err != nil {
				return agent.ToolResult{}, err
			}
			text := "User answered: " + a.Text
			if a.Skipped {
				text = "The user skipped the question. Use your best judgment and state the assumption you made."
			}
			return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: text}}}, nil
		},
	}
}
