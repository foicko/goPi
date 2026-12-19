package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

const grepDefaultLimit = 100
const maxGrepLine = 1 << 20

var GrepPrompt = PromptContribution{Snippet: "Search file contents for patterns (respects .gitignore)"}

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
    "context": {"type": "number", "description": "Number of lines to show before and after each match (default: 0, maximum: 1000)"},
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

type grepState struct {
	limit, context int

	matchCount        int
	matchLimitReached bool
	linesTruncated    bool
	skipped           bool
	limitHit          bool
	trailingEnd       int
	lastFile          string
	done              bool

	lines       []string
	outputBytes int
	lineCount   int
}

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
	if g.outputBytes-1 <= DefaultMaxBytes {
		g.lines = append(g.lines, line)
	}
	g.outputBytes += len(line) + 1
	g.lineCount++
}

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

func (g *grepState) searchFile(ctx context.Context, e env.Env, abs, display string, re *regexp.Regexp) {
	f, err := e.Open(ctx, abs)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 8192)
	head, _ := r.Peek(8000)
	if bytes.IndexByte(head, 0) >= 0 {
		return
	}

	type numberedLine struct {
		num  int
		text string
	}
	var before []numberedLine
	if g.context > 0 {
		before = make([]numberedLine, g.context)
	}
	beforeHead, beforeCount := 0, 0
	afterRemaining := 0
	lineNum := 0

	var lineBuf []byte
	for {
		if g.done || ctx.Err() != nil {
			return
		}
		raw, err := grepLineBytes(ctx, r, lineBuf[:0])
		if err == bufio.ErrBufferFull {
			g.skipped = true
			lineNum++
			beforeHead, beforeCount, afterRemaining = 0, 0, 0
			continue
		}
		if len(raw) > 0 || err == nil {
			lineNum++
			raw = bytes.TrimSuffix(raw, []byte{'\n'})
			raw = bytes.TrimSuffix(raw, []byte{'\r'})

			if re.Match(raw) {
				for k := 0; k < beforeCount; k++ {
					bl := before[(beforeHead+k)%len(before)]
					g.event(display, bl.num, bl.text, false)
				}
				beforeHead, beforeCount = 0, 0
				g.event(display, lineNum, string(raw), true)
				afterRemaining = g.context
			} else if afterRemaining > 0 {
				g.event(display, lineNum, string(raw), false)
				afterRemaining--
			} else if len(before) > 0 {
				kept := raw
				if len(kept) > 4*GrepMaxLineLength {
					kept = kept[:4*GrepMaxLineLength]
				}
				line := string(kept)
				if beforeCount < len(before) {
					before[(beforeHead+beforeCount)%len(before)] = numberedLine{num: lineNum, text: line}
					beforeCount++
				} else {
					before[beforeHead] = numberedLine{num: lineNum, text: line}
					beforeHead = (beforeHead + 1) % len(before)
				}
			}
		}
		if cap(raw) <= 64*1024 {
			lineBuf = raw
		}
		if err != nil {
			return
		}
	}
}

// Discard the rest of an overlong line before resuming the search.
func grepLineBytes(ctx context.Context, r *bufio.Reader, buf []byte) ([]byte, error) {
	for ctx.Err() == nil {
		part, err := r.ReadSlice('\n')
		if len(buf)+len(part) > maxGrepLine {
			for err == bufio.ErrBufferFull && ctx.Err() == nil {
				_, err = r.ReadSlice('\n')
			}
			return nil, bufio.ErrBufferFull
		}
		if len(buf) == 0 && err != bufio.ErrBufferFull {
			return part, err
		}
		buf = append(buf, part...)
		if err != bufio.ErrBufferFull {
			return buf, err
		}
	}
	return nil, ctx.Err()
}

type grepGlob struct {
	patterns [][]string
	negate   bool
	path     bool
}

func newGrepGlob(glob string) *grepGlob {
	if glob == "" {
		return nil
	}
	glob = filepath.ToSlash(glob)
	g := &grepGlob{}
	if strings.HasPrefix(glob, "!") {
		g.negate = true
		glob = glob[1:]
	}
	for strings.HasPrefix(glob, "./") {
		glob = glob[2:]
	}
	g.path = strings.Contains(glob, "/")
	expanded := expandBraces(glob)
	g.patterns = make([][]string, len(expanded))
	for i, p := range expanded {
		g.patterns[i] = strings.Split(p, "/")
	}
	return g
}

func (g *grepGlob) matches(rel string) bool {
	target := rel
	if !g.path {
		target = rel[strings.LastIndex(rel, "/")+1:]
	}
	segs := strings.Split(target, "/")
	for _, pat := range g.patterns {
		if matchSegments(pat, segs, false) {
			return true
		}
	}
	return false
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
		return agent.ToolResult{}, fmt.Errorf("regex parse error: %s", err.Error())
	}

	contextLines := 0
	if p.Context != nil && *p.Context > 0 {
		if *p.Context > 1000 {
			return agent.ToolResult{}, errors.New("context cannot exceed 1000 lines")
		}
		contextLines = int(math.Floor(*p.Context))
	}
	g := &grepState{limit: effectiveLimit(p.Limit, grepDefaultLimit), context: contextLines}

	if !info.IsDir() {
		name := strings.ReplaceAll(searchPath, `\`, "/")
		g.searchFile(ctx, e, searchPath, name[strings.LastIndex(name, "/")+1:], re)
	} else {
		filter := newGrepGlob(p.Glob)
		if filter != nil && len(filter.patterns) == 0 {
			return agent.ToolResult{}, errors.New("glob pattern too complex")
		}
		err := walkTree(ctx, e, searchPath, walkOptions{}, func(rel string, d fs.DirEntry) error {
			if d.IsDir() {
				if filter != nil && filter.negate && filter.matches(rel) {
					return fs.SkipDir
				}
				return nil
			}
			isRegular := d.Type().IsRegular()
			if !isRegular && d.Type()&fs.ModeSymlink != 0 {
				if st, stErr := e.Stat(ctx, joinPath(searchPath, rel)); stErr == nil && st.Mode().IsRegular() {
					isRegular = true
				}
			}
			if !isRegular || filter != nil && filter.matches(rel) == filter.negate {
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
	var notices []string
	if g.skipped {
		notices = append(notices, "Lines longer than 1 MiB were skipped")
	}
	if g.matchCount == 0 {
		return limitedResult("No matches found", notices, GrepDetails{}, g.skipped), nil
	}

	tr := TruncateHead(strings.Join(g.lines, "\n"), TruncationOptions{MaxLines: math.MaxInt32})
	tr.TotalLines = g.lineCount
	tr.TotalBytes = g.outputBytes - 1
	var details GrepDetails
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
