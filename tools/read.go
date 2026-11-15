package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/read.ts：
//
//	NewReadTool          ← createReadToolDefinition / createReadTool
//	ReadPrompt           ← readToolSystemPromptContribution
//	ReadDetails          ← ReadToolDetails
//	selectLines          ← selectLinesFromStream
//	detectImageMimeType  ← detectSupportedImageMimeTypeFromFile
//	nonVisionImageNote   ← getNonVisionImageNote
//
// read 的几个设计点：
//   - 输出从头截断（TruncateHead），截断时在末尾告诉模型"下一次用 offset=N 继续"。
//     提示要能直接照做，模型才不会瞎猜参数。
//   - 一行本身超过 50KB（压缩过的 JS、日志）时不硬切，而是告诉模型改用 bash 看。
//   - 图片作为 ImageContent 交给模型（多模态模型能"看"图），先经过 ProcessImage 缩到模型能收的大小（image.go）。
//     当前模型不能看图时照样读，但在文字里说明图片会被省略（真正的省略在 ai.TransformMessages 里）。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// ReadOptions 是 read 工具的可选参数。
type ReadOptions struct {
	// Model 返回当前的模型（pi 通过 ctx.model 拿到）：不能看图时，读图片的结果里加一句说明。nil 表示不知道。
	Model func() ai.Model
}

// NewReadTool 创建 read 工具，文件都通过 e 读取。
func NewReadTool(e env.Env) *agent.Tool { return NewReadToolWith(e, ReadOptions{}) }

// NewReadToolWith 和 NewReadTool 一样，另外带上 ReadOptions。
func NewReadToolWith(e env.Env, o ReadOptions) *agent.Tool {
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
			return executeRead(ctx, e, o, p.Path, p.Offset, p.Limit)
		},
	}
}

// nonVisionImageNote 对应 pi 的 getNonVisionImageNote：模型不能看图时附在结果里的一句话。
func nonVisionImageNote(o ReadOptions) string {
	if o.Model == nil || o.Model().SupportsImages() {
		return ""
	}
	return "[Current model does not support images. The image will be omitted from this request.]"
}

func executeRead(ctx context.Context, e env.Env, o ReadOptions, path string, offset, limit *float64) (agent.ToolResult, error) {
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
	file, err := e.Open(ctx, abs)
	if err != nil {
		return agent.ToolResult{}, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)

	header, _ := reader.Peek(512)
	if mime := detectImageMimeType(header); mime != "" {
		const maxImageBytes = 20 << 20
		data, err := io.ReadAll(io.LimitReader(reader, maxImageBytes+1))
		if err != nil {
			return agent.ToolResult{}, err
		}
		if len(data) > maxImageBytes {
			return agent.ToolResult{}, fmt.Errorf("Image exceeds the %s limit", FormatSize(maxImageBytes))
		}
		note := nonVisionImageNote(o)
		processed := ProcessImage(data, mime, ImageResizeOptions{})
		if !processed.OK {
			text := fmt.Sprintf("Read image file [%s]\n%s", mime, processed.Message)
			if note != "" {
				text += "\n" + note
			}
			return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: text}}}, nil
		}
		text := fmt.Sprintf("Read image file [%s]", processed.MimeType)
		if len(processed.Hints) > 0 {
			text += "\n" + strings.Join(processed.Hints, "\n")
		}
		if note != "" {
			text += "\n" + note
		}
		return agent.ToolResult{Content: []ai.Content{
			ai.TextContent{Text: text},
			ai.ImageContent{Data: processed.Data, MimeType: processed.MimeType},
		}}, nil
	}

	// offset 从 1 开始；JS 里 offset 为 0 或没给都表示从头读。小数按 JS 的数组下标规则向零取整。
	startLine := 0
	if offset != nil && *offset != 0 {
		startLine = max(0, int(math.Trunc(*offset))-1)
	}
	startLineDisplay := startLine + 1

	sel, err := selectLines(ctx, reader, startLine, limit)
	if err != nil {
		return agent.ToolResult{}, err
	}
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

// selectLines 边读边统计行数，只保留足够判断截断的一段开头（pi 的 selectLinesFromStream）。
func selectLines(ctx context.Context, reader *bufio.Reader, startLine int, limit *float64) (selectedLines, error) {
	lines, selected, lineBytes, firstLineBytes, totalBytes := 0, 0, 0, 0, 0
	var prefix strings.Builder
	for {
		if err := ctx.Err(); err != nil {
			return selectedLines{}, err
		}
		part, err := reader.ReadSlice('\n')
		if err != nil && err != bufio.ErrBufferFull && err != io.EOF {
			return selectedLines{}, err
		}
		if lines >= startLine && (limit == nil || float64(selected) < math.Trunc(*limit)) {
			text := part
			if err == nil {
				text = part[:len(part)-1]
			}
			if lineBytes == 0 && selected > 0 {
				// 分隔符只在新行开始时记一次（空行也占一行）。
				totalBytes++
				if prefix.Len() <= DefaultMaxBytes && selected <= DefaultMaxLines {
					prefix.WriteByte('\n')
				}
			}
			lineBytes += len(text)
			totalBytes += len(text)
			if room := DefaultMaxBytes + 1 - prefix.Len(); room > 0 && selected <= DefaultMaxLines {
				prefix.Write(text[:min(room, len(text))])
			}
			if err != bufio.ErrBufferFull {
				if selected == 0 {
					firstLineBytes = lineBytes
				}
				selected++
				lineBytes = 0
			}
		}
		if err != bufio.ErrBufferFull {
			lines++
		}
		if err == io.EOF {
			break
		}
	}
	tr := TruncateHead(prefix.String(), TruncationOptions{})
	tr.TotalBytes = totalBytes
	tr.TotalLines = selected
	if !tr.Truncated && selected > DefaultMaxLines && totalBytes > prefix.Len() {
		tr.Truncated, tr.TruncatedBy = true, TruncatedByLines
	}
	userLimited := -1
	if limit != nil {
		userLimited = selected
	}
	return selectedLines{totalFileLines: lines, truncation: tr, firstLineBytes: firstLineBytes, userLimitedLines: userLimited}, nil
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
