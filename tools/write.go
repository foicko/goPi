package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/write.ts：
//
//	NewWriteTool ← createWriteToolDefinition / createWriteTool
//	WritePrompt  ← writeToolSystemPromptContribution
//
// write 很简单：覆盖写入，父目录不存在就创建（env.Env.WriteFile 负责 mkdir -p）。
// 值得注意的是两点：
//   - 写操作放进 withFileMutationQueue：同一批并行的工具调用里如果还有对这个文件的 edit，两者排队执行；
//   - 每个可能耗时的步骤之后都检查一次 ctx（pi 的 throwIfAborted），而不是注册一个"中断就立刻返回"的回调：
//     立刻返回会在写到一半时就释放文件锁，下一个排队的操作可能读到写了一半的文件。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

// WritePrompt 是 write 在 system prompt 里的说明和准则。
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

// NewWriteTool 创建 write 工具。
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
