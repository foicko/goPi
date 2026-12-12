package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

var WritePrompt = PromptContribution{
	Snippet:    "Create or overwrite files",
	Guidelines: []string{"Use write only for new files or complete rewrites."},
}

var writeSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to write (relative or absolute)"},
    "content": {"type": "string", "description": "Content to write to the file"}
  },
  "required": ["path", "content"]
}`)

var errAborted = errors.New("Operation aborted")

func NewWriteTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name:        "write",
			Description: "Write content to a file. Creates the file if it doesn't exist, overwrites if it does. Automatically creates parent directories.",
			Parameters:  writeSchema,
		},
		Label: "write",
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			abs := resolveToCwd(e, p.Path)
			return withFileMutationQueue(abs, func() (agent.ToolResult, error) {
				if ctx.Err() != nil {
					return agent.ToolResult{}, errAborted
				}
				if err := e.WriteFile(ctx, abs, []byte(p.Content)); err != nil {
					return agent.ToolResult{}, err
				}
				if ctx.Err() != nil {
					return agent.ToolResult{}, errAborted
				}
				return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: fmt.Sprintf("Successfully wrote to %s", p.Path)}}}, nil
			})
		},
	}
}
