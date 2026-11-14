package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/read.ts：
//
//	NewReadTool          ← createReadToolDefinition / createReadTool
//	ReadPrompt           ← readToolSystemPromptContribution
//	ReadDetails          ← ReadToolDetails
//	selectLines          ← selectLinesFromBuffer（pi 还有一个边读边选的流式版本，goPi 的 env.Env 只能整个读，所以只移植这个）
//	detectImageMimeType  ← detectSupportedImageMimeTypeFromFile
//
// read 的几个设计点：
//   - 输出从头截断（TruncateHead），截断时在末尾告诉模型"下一次用 offset=N 继续"。
//     提示要能直接照做，模型才不会瞎猜参数。
//   - 一行本身超过 50KB（压缩过的 JS、日志）时不硬切，而是告诉模型改用 bash 看。
//   - 图片作为 ImageContent 交给模型（多模态模型能"看"图）。pi 会把大图缩小，goPi 暂时不缩放。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

// ReadPrompt 是 read 在 system prompt 里的一行说明和使用准则。
var ReadPrompt = PromptContribution{
	Snippet:    "Read file contents",
	Guidelines: []string{"Use read to examine files instead of cat or sed."},
}

// ReadDetails 是 read 结果的 details：只在截断时有内容。
type ReadDetails struct {
	Truncation *Truncation `json:"truncation,omitempty"`
}

var readSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to read (relative or absolute)"},
    "offset": {"type": "number", "description": "Line number to start reading from (1-indexed)"},
    "limit": {"type": "number", "description": "Maximum number of lines to read"}
  },
  "required": ["path"]
}`)

// NewReadTool 创建 read 工具，文件都通过 e 读取。
func NewReadTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "read",
			Description: fmt.Sprintf("Read the contents of a file. Supports text files and images (jpg, png, gif, webp, bmp). Images are sent as attachments. "+
				"For text files, output is truncated to %d lines or %dKB (whichever is hit first). Use offset/limit for large files. "+
				"When you need the full file, continue with offset until complete.", DefaultMaxLines, DefaultMaxBytes/1024),
			Parameters: readSchema,
		},
		Label: "read",
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Path   string   `json:"path"`
				Offset *float64 `json:"offset"`
				Limit  *float64 `json:"limit"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			return executeRead(ctx, e, p.Path, p.Offset, p.Limit)
		},
	}
}

func executeRead(ctx context.Context, e env.Env, path string, offset, limit *float64) (agent.ToolResult, error) {
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}
	abs := resolveReadPath(ctx, e, path)

	// pi 先 access 再读；错误信息模仿 Node 的格式，模型对它很熟悉。
	info, err := e.Stat(ctx, abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return agent.ToolResult{}, fmt.Errorf("ENOENT: no such file or directory, access '%s'", abs)
		}
		return agent.ToolResult{}, err
	}
	if info.IsDir() {
		return agent.ToolResult{}, errors.New("EISDIR: illegal operation on a directory, read")
	}
	data, err := e.ReadFile(ctx, abs)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Operation aborted")
	}

	if mime := detectImageMimeType(data); mime != "" {
		return agent.ToolResult{Content: []ai.Content{
			ai.TextContent{Text: fmt.Sprintf("Read image file [%s]", mime)},
			ai.ImageContent{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime},
		}}, nil
	}

	// offset 从 1 开始；JS 里 offset 为 0 或没给都表示从头读。小数按 JS 的数组下标规则向零取整。
	startLine := 0
	if offset != nil && *offset != 0 {
		startLine = max(0, int(math.Trunc(*offset))-1)
	}
	startLineDisplay := startLine + 1

	sel := selectLines(string(data), startLine, limit)
	if startLine >= sel.totalFileLines {
		return agent.ToolResult{}, fmt.Errorf("Offset %v is beyond end of file (%d lines total)", *offset, sel.totalFileLines)
	}
	tr := sel.truncation

	var text string
	var details any
	switch {
	case tr.FirstLineExceedsLimit:
		text = fmt.Sprintf("[Line %d is %s, exceeds %s limit. Use bash: sed -n '%dp' %s | head -c %d]",
			startLineDisplay, FormatSize(sel.firstLineBytes), FormatSize(DefaultMaxBytes), startLineDisplay, path, DefaultMaxBytes)
		details = ReadDetails{Truncation: &tr}
	case tr.Truncated:
		endLineDisplay := startLineDisplay + tr.OutputLines - 1
		nextOffset := endLineDisplay + 1
		text = tr.Content
		if tr.TruncatedBy == TruncatedByLines {
			text += fmt.Sprintf("\n\n[Showing lines %d-%d of %d. Use offset=%d to continue.]", startLineDisplay, endLineDisplay, sel.totalFileLines, nextOffset)
		} else {
			text += fmt.Sprintf("\n\n[Showing lines %d-%d of %d (%s limit). Use offset=%d to continue.]", startLineDisplay, endLineDisplay, sel.totalFileLines, FormatSize(DefaultMaxBytes), nextOffset)
		}
		details = ReadDetails{Truncation: &tr}
	case sel.userLimitedLines >= 0 && startLine+sel.userLimitedLines < sel.totalFileLines:
		// 没有截断，但模型自己用 limit 只读了一部分：告诉它后面还有多少行。
		remaining := sel.totalFileLines - (startLine + sel.userLimitedLines)
		nextOffset := startLine + sel.userLimitedLines + 1
		text = fmt.Sprintf("%s\n\n[%d more lines in file. Use offset=%d to continue.]", tr.Content, remaining, nextOffset)
	default:
		text = tr.Content
	}

	r := agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: text}}}
	if details != nil {
		r.Details = details
	}
	return r, nil
}

// selectedLines 是 read 选中的行和统计。
type selectedLines struct {
	totalFileLines   int // 按 strings.Split(text, "\n") 数的行数（结尾有换行时最后多一个空行，和 pi 相同）
	truncation       Truncation
	firstLineBytes   int // 第一行的字节数，第一行超长时提示用
	userLimitedLines int // 给了 limit 时实际选中的行数；没给 limit 时为 -1
}

// selectLines 从整个文件里选出 [startLine, startLine+limit) 的行，再从头截断。
func selectLines(text string, startLine int, limit *float64) selectedLines {
	all := strings.Split(text, "\n")
	end := len(all)
	userLimited := -1
	if limit != nil {
		end = min(startLine+int(math.Trunc(*limit)), len(all))
	}
	if startLine > len(all) {
		startLine = len(all)
	}
	if end < startLine {
		end = startLine
	}
	if limit != nil {
		userLimited = end - startLine
	}
	tr := TruncateHead(strings.Join(all[startLine:end], "\n"), TruncationOptions{})
	firstLineBytes := 0
	if tr.FirstLineExceedsLimit {
		firstLineBytes = len(all[startLine])
	}
	return selectedLines{totalFileLines: len(all), truncation: tr, firstLineBytes: firstLineBytes, userLimitedLines: userLimited}
}

// detectImageMimeType 按文件内容（不看扩展名）识别 pi 支持的几种图片格式。
// http.DetectContentType 按"魔数"（文件开头的几个固定字节）判断，PNG 是 \x89PNG，JPEG 是 FF D8 FF。
func detectImageMimeType(data []byte) string {
	switch mime := http.DetectContentType(data); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return mime
	}
	return ""
}
