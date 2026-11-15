package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/grep.ts：
//
//	NewGrepTool  ← createGrepToolDefinition / createGrepTool
//	GrepPrompt   ← grepToolSystemPromptContribution
//	GrepDetails  ← GrepToolDetails
//	grepState    ← execute 里 rl.on("line") 的那一段：数匹配、限额之后只保留最后一个匹配的后文、按字节截断
//	executeGrep  ← execute 的其余部分（formatPath 在这里：搜目录显示相对路径，搜一个文件只显示文件名）
//
// pi 调用 ripgrep（rg --json），一行行读它的 match / context 事件。goPi 不调用外部程序：自己遍历 env.Env
// （glob.go 的 walkTree，遵守 .gitignore），用 Go 的 regexp 逐行匹配，产生同样的"匹配行 / 上下文行"序列，
// 后面的处理（限额、截断、提示文字）和 pi 一行一行对应。
//
// 和 rg 的差别：正则是 Go 的 RE2 语法（和 rg 的 Rust regex 几乎一样，都没有回溯引用）；跳过二进制文件
// （前 8000 字节里有 NUL，rg 的默认做法）；不跟随符号链接；按名字排序遍历，所以结果顺序是确定的
// （rg 多线程搜索，顺序不固定）。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"regexp"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

const grepDefaultLimit = 100

// GrepPrompt 是 grep 在 system prompt 里的一行说明。
var GrepPrompt = PromptContribution{Snippet: "Search file contents for patterns (respects .gitignore)"}

// GrepDetails 是 grep 结果的 details。
type GrepDetails struct {
	Truncation        *Truncation `json:"truncation,omitempty"`
	MatchLimitReached int         `json:"matchLimitReached,omitempty"`
	LinesTruncated    bool        `json:"linesTruncated,omitempty"`
}

var grepSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "pattern": {"type": "string", "description": "Search pattern (regex or literal string)"},
    "path": {"type": "string", "description": "Directory or file to search (default: current directory)"},
    "glob": {"type": "string", "description": "Filter files by glob pattern relative to path, e.g. 'src/**/*.ts'. Without '/', e.g. '*.ts', it matches file names at any depth"},
    "ignoreCase": {"type": "boolean", "description": "Case-insensitive search (default: false)"},
    "literal": {"type": "boolean", "description": "Treat pattern as literal string instead of regex (default: false)"},
    "context": {"type": "number", "description": "Number of lines to show before and after each match (default: 0)"},
    "limit": {"type": "number", "description": "Maximum number of matches to return (default: 100)"}
  },
  "required": ["pattern"]
}`)

type grepParams struct {
	Pattern    string   `json:"pattern"`
	Path       string   `json:"path"`
	Glob       string   `json:"glob"`
	IgnoreCase bool     `json:"ignoreCase"`
	Literal    bool     `json:"literal"`
	Context    *float64 `json:"context"`
	Limit      *float64 `json:"limit"`
}

// NewGrepTool 创建 grep 工具。
func NewGrepTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "grep",
			Description: fmt.Sprintf("Search file contents for a pattern. Returns matching lines with file paths and line numbers. Respects .gitignore. "+
				"Output is truncated to %d matches or %dKB (whichever is hit first). Long lines are truncated to %d chars.",
				grepDefaultLimit, DefaultMaxBytes/1024, GrepMaxLineLength),
			Parameters: grepSchema,
		},
		Label: "grep",
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p grepParams
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			return executeGrep(ctx, e, p)
		},
	}
}

// grepState 收集输出行，规则和 pi 处理 rg 事件时一样。
type grepState struct {
	limit, context int

	matchCount        int
	matchLimitReached bool
	linesTruncated    bool
	// limitHit：已经有 limit 个匹配了。之后只保留最后那个匹配的后文（到 trailingEnd 行为止），
	// 再出现匹配才证明结果确实被截掉了（matchLimitReached）。
	limitHit    bool
	trailingEnd int
	lastFile    string
	done        bool

	lines       []string
	outputBytes int // 所有行（含超出字节上限、没有保存的）加上换行的字节数
	lineCount   int
}

// pushLine 对应 pi 的 pushLine：匹配行是 "路径:行号: 内容"，上下文行是 "路径-行号- 内容"。
func (g *grepState) pushLine(file string, lineNumber int, text string, isMatch bool) {
	g.lastFile = file
	truncated, was := TruncateLine(text, 0)
	if was {
		g.linesTruncated = true
	}
	var line string
	if isMatch {
		line = fmt.Sprintf("%s:%d: %s", file, lineNumber, truncated)
	} else {
		line = fmt.Sprintf("%s-%d- %s", file, lineNumber, truncated)
	}
	// 超过字节上限的部分反正会被截掉，只计数不保存（pi #9276）。
	if g.outputBytes-1 <= DefaultMaxBytes {
		g.lines = append(g.lines, line)
	}
	g.outputBytes += len(line) + 1
	g.lineCount++
}

// event 处理一个"行事件"（相当于 rg 的 match / context）。
func (g *grepState) event(file string, lineNumber int, text string, isMatch bool) {
	if g.done {
		return
	}
	if !g.limitHit {
		g.pushLine(file, lineNumber, text, isMatch)
		if !isMatch {
			return
		}
		g.matchCount++
		if g.matchCount >= g.limit {
			g.limitHit = true
			g.trailingEnd = lineNumber + g.context
		}
		return
	}
	inWindow := file == g.lastFile && lineNumber <= g.trailingEnd
	// 最后一个匹配的后文里又有匹配：当作上下文显示。
	if inWindow {
		g.pushLine(file, lineNumber, text, false)
	}
	if isMatch {
		g.matchLimitReached = true
	}
	if g.matchLimitReached && !(inWindow && lineNumber < g.trailingEnd) {
		g.done = true
	}
}

// searchFile 在一个文件里找匹配，按 rg 的样子产生匹配行和上下文行（重叠的上下文只出现一次）。
func (g *grepState) searchFile(ctx context.Context, e env.Env, abs, display string, re *regexp.Regexp) {
	f, err := e.Open(ctx, abs)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReader(f)
	head, _ := r.Peek(8000)
	if bytes.IndexByte(head, 0) >= 0 {
		return // 二进制文件
	}
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if line != "" || err == nil {
			// 只去掉行尾的换行（\r\n 或 \n）：行中间单独的 \r 是内容，和 read 工具一样。
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			lines = append(lines, line)
		}
		if err != nil {
			if err != io.EOF {
				return
			}
			break
		}
	}
	shownUntil := -1 // 已经输出到第几行（下标），避免重叠的上下文重复输出
	for i, line := range lines {
		if g.done || ctx.Err() != nil {
			return
		}
		if !re.MatchString(line) {
			continue
		}
		from := max(i-g.context, shownUntil+1)
		for j := from; j < i; j++ {
			g.event(display, j+1, lines[j], false)
		}
		g.event(display, i+1, line, true)
		shownUntil = i
		// 后文：遇到下一个匹配就停下，交给外层循环（它会作为匹配输出）。
		for j := i + 1; j <= i+g.context && j < len(lines); j++ {
			if re.MatchString(lines[j]) {
				break
			}
			g.event(display, j+1, lines[j], false)
			shownUntil = j
		}
	}
}

// grepGlob 是 grep 的 glob 过滤（rg 的 --glob）：没有 / 的模式匹配文件名，有 / 的从搜索目录开始匹配；
// 开头的 ! 表示排除。
type grepGlob struct {
	pattern string
	negate  bool
	path    bool
}

func newGrepGlob(glob string) *grepGlob {
	if glob == "" {
		return nil
	}
	g := &grepGlob{}
	if strings.HasPrefix(glob, "!") {
		g.negate = true
		glob = glob[1:]
	}
	// rg 永远匹配不上开头的 "./"（"./src/*.ts" 什么都找不到），所以去掉。
	for strings.HasPrefix(glob, "./") {
		glob = glob[2:]
	}
	g.pattern = glob
	g.path = strings.Contains(glob, "/")
	return g
}

func (g *grepGlob) matches(rel string) bool {
	if g.path {
		return matchGlob(g.pattern, rel, false)
	}
	return matchGlob(g.pattern, rel[strings.LastIndex(rel, "/")+1:], false)
}

func executeGrep(ctx context.Context, e env.Env, p grepParams) (agent.ToolResult, error) {
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	searchDir := p.Path
	if searchDir == "" {
		searchDir = "."
	}
	searchPath := resolveToCwd(e, searchDir)
	info, err := e.Stat(ctx, searchPath)
	if err != nil {
		return agent.ToolResult{}, fmt.Errorf("Path not found: %s", searchPath)
	}

	expr := p.Pattern
	if p.Literal {
		expr = regexp.QuoteMeta(expr)
	}
	if p.IgnoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		// rg 的错误信息写给人看；这里同样把正则的错误原样交给模型，它会改写模式。
		return agent.ToolResult{}, fmt.Errorf("regex parse error: %s", err.Error())
	}

	contextLines := 0
	if p.Context != nil && *p.Context > 0 {
		contextLines = int(math.Min(math.Floor(*p.Context), 1e9))
	}
	g := &grepState{limit: effectiveLimit(p.Limit, grepDefaultLimit), context: contextLines}

	if !info.IsDir() {
		// 搜一个文件：显示的路径是文件名（pi 的 formatPath 用 basename）。
		name := strings.ReplaceAll(searchPath, `\`, "/")
		g.searchFile(ctx, e, searchPath, name[strings.LastIndex(name, "/")+1:], re)
	} else {
		filter := newGrepGlob(p.Glob)
		err := walkTree(ctx, e, searchPath, walkOptions{}, func(rel string, d fs.DirEntry) error {
			if d.IsDir() {
				// 排除模式也作用于目录（rg 不会进入被 --glob '!dir' 排除的目录）。
				if filter != nil && filter.negate && filter.matches(rel) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || filter != nil && filter.matches(rel) == filter.negate {
				return nil
			}
			g.searchFile(ctx, e, joinPath(searchPath, rel), rel, re)
			if g.done {
				return fs.SkipAll
			}
			return nil
		})
		if err != nil && ctx.Err() == nil {
			return agent.ToolResult{}, err
		}
	}
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	if g.matchCount == 0 {
		return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: "No matches found"}}}, nil
	}

	// 只按字节截断：行数已经被匹配数限制住了。总行数、总字节数用全部输出（包括没保存的）。
	tr := TruncateHead(strings.Join(g.lines, "\n"), TruncationOptions{MaxLines: math.MaxInt32})
	tr.TotalLines = g.lineCount
	tr.TotalBytes = g.outputBytes - 1
	var details GrepDetails
	var notices []string
	if g.matchLimitReached {
		notices = append(notices, fmt.Sprintf("%d matches limit reached. Use limit=%d for more, or refine pattern", g.limit, g.limit*2))
		details.MatchLimitReached = g.limit
	}
	if tr.Truncated {
		notices = append(notices, fmt.Sprintf("%s limit reached", FormatSize(DefaultMaxBytes)))
		details.Truncation = &tr
	}
	if g.linesTruncated {
		notices = append(notices, fmt.Sprintf("Some lines truncated to %d chars. Use read tool to see full lines", GrepMaxLineLength))
		details.LinesTruncated = true
	}
	return limitedResult(tr.Content, notices, details, len(notices) > 0), nil
}
