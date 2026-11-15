package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/find.ts：
//
//	NewFindTool               ← createFindToolDefinition / createFindTool
//	FindPrompt                ← findToolSystemPromptContribution
//	FindDetails               ← FindToolDetails
//	findMatcher               ← execute 里给 fd 拼参数的那一段（模式怎么解释），加上 Windows 上 minimatch 的那条路
//	relativizeFindResultPath  ← relativizeFindResultPath
//
// pi 默认调用 fd（找不到就下载），也允许传入自定义的 glob 函数（FindOperations.glob，远程执行时用）。
// goPi 走的相当于后一条路：自己遍历 env.Env（glob.go 的 walkTree），这样工具在 env.Memory 上也能测试。
// 模式的解释照搬 pi 对 fd 的约定：
//   - 没有 / 的模式（*.ts）在任意深度匹配文件名；
//   - 有 / 的相对模式（src/*.ts）从搜索目录开始匹配，'**/src/*.ts' 才匹配更深的 src；绝对模式按绝对路径匹配；
//   - 开头的 ./ 去掉；Windows 上 \ 当成 /；
//   - 全小写的模式不分大小写（fd 的 smart case）；
//   - 结尾的 /** 换成 /**/*：src/** 不匹配 src 本身。
// 遵守 .gitignore，跳过 .git 和 node_modules（pi 给自定义 glob 传的 ignore 就是这两个）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"runtime"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

const findDefaultLimit = 1000

// FindPrompt 是 find 在 system prompt 里的一行说明。
var FindPrompt = PromptContribution{Snippet: "Find files by glob pattern (respects .gitignore)"}

// FindDetails 是 find 结果的 details。
type FindDetails struct {
	Truncation         *Truncation `json:"truncation,omitempty"`
	ResultLimitReached int         `json:"resultLimitReached,omitempty"`
}

var findSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "pattern": {"type": "string", "description": "Glob pattern relative to the search directory, e.g. 'src/**/*.ts'. Without '/', e.g. '*.ts', it matches file names at any depth"},
    "path": {"type": "string", "description": "Directory to search in (default: current directory)"},
    "limit": {"type": "number", "description": "Maximum number of results (default: 1000)"}
  },
  "required": ["pattern"]
}`)

// NewFindTool 创建 find 工具。
func NewFindTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "find",
			Description: fmt.Sprintf("Search for files by glob pattern. Returns matching file paths relative to the search directory. Respects .gitignore. "+
				"Output is truncated to %d results or %dKB (whichever is hit first).", findDefaultLimit, DefaultMaxBytes/1024),
			Parameters: findSchema,
		},
		Label: "find",
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Pattern string   `json:"pattern"`
				Path    string   `json:"path"`
				Limit   *float64 `json:"limit"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			return executeFind(ctx, e, p.Pattern, p.Path, p.Limit)
		},
	}
}

// findMatcher 判断一个条目是否匹配模式。rel 是相对搜索目录的路径，abs 是绝对路径（都用 /）。
type findMatcher struct {
	pattern  string
	fold     bool
	absolute bool // 绝对模式：按绝对路径匹配
	path     bool // 模式里有 /：按路径匹配；否则只看名字
}

func newFindMatcher(pattern string) findMatcher {
	if runtime.GOOS == "windows" {
		pattern = strings.ReplaceAll(pattern, `\`, "/")
	}
	for strings.HasPrefix(pattern, "./") {
		pattern = strings.TrimPrefix(pattern, "./")
	}
	m := findMatcher{fold: pattern == strings.ToLower(pattern), path: strings.Contains(pattern, "/")}
	m.absolute = strings.HasPrefix(pattern, "/") || len(pattern) > 2 && pattern[1] == ':' && pattern[2] == '/'
	if strings.HasSuffix(pattern, "/**") {
		pattern += "/*"
	}
	m.pattern = pattern
	return m
}

func (m findMatcher) match(rel, abs string) bool {
	switch {
	case m.absolute:
		return matchGlob(m.pattern, abs, m.fold)
	case m.path:
		return matchGlob(m.pattern, rel, m.fold)
	default:
		name := rel[strings.LastIndex(rel, "/")+1:]
		return matchGlob(m.pattern, name, m.fold)
	}
}

func executeFind(ctx context.Context, e env.Env, pattern, searchDir string, limit *float64) (agent.ToolResult, error) {
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	if searchDir == "" {
		searchDir = "."
	}
	searchPath := resolveToCwd(e, searchDir)
	lim := effectiveLimit(limit, findDefaultLimit)
	if _, err := e.Stat(ctx, searchPath); err != nil {
		return agent.ToolResult{}, fmt.Errorf("Path not found: %s", searchPath)
	}

	m := newFindMatcher(pattern)
	root := strings.TrimRight(strings.ReplaceAll(searchPath, `\`, "/"), "/")
	var results []string
	resultLimitReached := false
	err := walkTree(ctx, e, searchPath, walkOptions{skipNames: []string{"node_modules"}}, func(rel string, d fs.DirEntry) error {
		if !m.match(rel, root+"/"+rel) {
			return nil
		}
		// 多找一个，才能分清"正好 N 个"和"不止 N 个"（pi #7121）。
		if len(results) == lim {
			resultLimitReached = true
			return fs.SkipAll
		}
		results = append(results, relativizeFindResultPath(rel, d.IsDir()))
		return nil
	})
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	if err != nil {
		return agent.ToolResult{}, err
	}
	if len(results) == 0 {
		return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: "No files found matching pattern"}}}, nil
	}

	tr := TruncateHead(strings.Join(results, "\n"), TruncationOptions{MaxLines: math.MaxInt32})
	var details FindDetails
	var notices []string
	if resultLimitReached {
		notices = append(notices, fmt.Sprintf("%d results limit reached. Use limit=%d for more, or refine pattern", lim, lim*2))
		details.ResultLimitReached = lim
	}
	if tr.Truncated {
		notices = append(notices, fmt.Sprintf("%s limit reached", FormatSize(DefaultMaxBytes)))
		details.Truncation = &tr
	}
	return limitedResult(tr.Content, notices, details, resultLimitReached || tr.Truncated), nil
}

// relativizeFindResultPath 对应 pi 的同名函数：结果相对搜索目录、用 / 分隔。fd 给目录加了结尾的分隔符，
// pi 原样保留；goPi 自己遍历，按同样的样子给目录加 /。
func relativizeFindResultPath(rel string, isDir bool) string {
	if isDir {
		return rel + "/"
	}
	return rel
}
