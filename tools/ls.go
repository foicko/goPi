package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/ls.ts：
//
//	NewLsTool  ← createLsToolDefinition / createLsTool
//	LsPrompt   ← lsToolSystemPromptContribution
//	LsDetails  ← LsToolDetails
//
// ls 是 pi 默认不启用的三个只读工具之一（grep、find、ls，用 --tools 打开；goPi 用 -tools）。
// 有了它们，模型浏览项目时不用再写 shell 命令，也就不用每次都请用户审批（只读工具不需要审批）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"sort"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

const lsDefaultLimit = 500

// LsPrompt 是 ls 在 system prompt 里的一行说明（pi 没有给 ls 写使用准则）。
var LsPrompt = PromptContribution{Snippet: "List directory contents"}

// LsDetails 是 ls 结果的 details：截断了，或者条目数到了上限。
type LsDetails struct {
	Truncation        *Truncation `json:"truncation,omitempty"`
	EntryLimitReached int         `json:"entryLimitReached,omitempty"`
}

var lsSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Directory to list (default: current directory)"},
    "limit": {"type": "number", "description": "Maximum number of entries to return (default: 500)"}
  }
}`)

// NewLsTool 创建 ls 工具，目录都通过 e 读取。
func NewLsTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "ls",
			Description: fmt.Sprintf("List directory contents. Returns entries sorted alphabetically, with '/' suffix for directories. Includes dotfiles. "+
				"Output is truncated to %d entries or %dKB (whichever is hit first).", lsDefaultLimit, DefaultMaxBytes/1024),
			Parameters: lsSchema,
		},
		Label: "ls",
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Path  string   `json:"path"`
				Limit *float64 `json:"limit"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			return executeLs(ctx, e, p.Path, p.Limit)
		},
	}
}

// effectiveLimit 是 pi 的 Math.max(1, Math.floor(limit ?? defaultLimit))：limit 为 0 会什么都不列，所以至少是 1。
func effectiveLimit(limit *float64, def int) int {
	if limit == nil {
		return def
	}
	return max(1, int(math.Floor(*limit)))
}

func executeLs(ctx context.Context, e env.Env, path string, limit *float64) (agent.ToolResult, error) {
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	if path == "" {
		path = "."
	}
	dirPath := resolveToCwd(e, path)
	lim := effectiveLimit(limit, lsDefaultLimit)

	st, err := e.Stat(ctx, dirPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return agent.ToolResult{}, fmt.Errorf("Path not found: %s", dirPath)
		}
		return agent.ToolResult{}, err
	}
	if !st.IsDir() {
		return agent.ToolResult{}, fmt.Errorf("Not a directory: %s", dirPath)
	}
	entries, err := e.ReadDir(ctx, dirPath)
	if err != nil {
		return agent.ToolResult{}, fmt.Errorf("Cannot read directory: %s", err.Error())
	}

	// 按名字排序，不分大小写（pi 的 toLowerCase().localeCompare）。
	sort.SliceStable(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})

	var results []string
	entryLimitReached := false
	for _, d := range entries {
		if len(results) >= lim {
			entryLimitReached = true
			break
		}
		suffix := ""
		// pi 对每个条目再 stat 一次（跟随符号链接）；stat 失败的条目跳过。
		info, err := e.Stat(ctx, joinPath(dirPath, d.Name()))
		if err != nil {
			continue
		}
		if info.IsDir() {
			suffix = "/"
		}
		results = append(results, d.Name()+suffix)
	}
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	if len(results) == 0 {
		return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: "(empty directory)"}}}, nil
	}

	// 条目数已经有上限，所以只按字节截断，不再限制行数。
	tr := TruncateHead(strings.Join(results, "\n"), TruncationOptions{MaxLines: math.MaxInt32})
	output := tr.Content
	var details LsDetails
	var notices []string
	if entryLimitReached {
		notices = append(notices, fmt.Sprintf("%d entries limit reached. Use limit=%d for more", lim, lim*2))
		details.EntryLimitReached = lim
	}
	if tr.Truncated {
		notices = append(notices, fmt.Sprintf("%s limit reached", FormatSize(DefaultMaxBytes)))
		details.Truncation = &tr
	}
	return limitedResult(output, notices, details, entryLimitReached || tr.Truncated), nil
}

// limitedResult 拼出 grep / find / ls 共同的结尾：有提示时在输出后面加一行 "[提示. 提示]"，details 只在有内容时给。
func limitedResult(output string, notices []string, details any, hasDetails bool) agent.ToolResult {
	if len(notices) > 0 {
		output += "\n\n[" + strings.Join(notices, ". ") + "]"
	}
	r := agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: output}}}
	if hasDetails {
		r.Details = details
	}
	return r
}
