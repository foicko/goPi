package tools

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

var FindPrompt = PromptContribution{Snippet: "Find files by glob pattern (respects .gitignore)"}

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

type findMatcher struct {
	pattern  string
	fold     bool
	absolute bool
	path     bool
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
	if expandBraces(m.pattern) == nil {
		return agent.ToolResult{}, errors.New("glob pattern too complex")
	}
	root := strings.TrimRight(strings.ReplaceAll(searchPath, `\`, "/"), "/")
	var results []string
	resultLimitReached := false
	err := walkTree(ctx, e, searchPath, walkOptions{skipNames: []string{"node_modules"}}, func(rel string, d fs.DirEntry) error {
		if !m.match(rel, root+"/"+rel) {
			return nil
		}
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

func relativizeFindResultPath(rel string, isDir bool) string {
	if isDir {
		return rel + "/"
	}
	return rel
}
