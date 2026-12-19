package tools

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
	"net/http"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

var ReadPrompt = PromptContribution{
	Snippet:    "Read file contents",
	Guidelines: []string{"Use read to examine files instead of cat or sed."},
}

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

type ReadOptions struct {
	Model func() ai.Model
}

func NewReadTool(e env.Env) *agent.Tool { return NewReadToolWith(e, ReadOptions{}) }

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

	if bytes.IndexByte(header, 0) >= 0 {
		return agent.ToolResult{}, errors.New("Cannot read binary file as text")
	}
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
		totalDesc := fmt.Sprintf("of %d", sel.totalFileLines)
		if sel.moreLinesBeyondScan {
			totalDesc = fmt.Sprintf("of %d+", sel.totalFileLines)
		}
		if tr.TruncatedBy == TruncatedByLines {
			text += fmt.Sprintf("\n\n[Showing lines %d-%d %s. Use offset=%d to continue.]", startLineDisplay, endLineDisplay, totalDesc, nextOffset)
		} else {
			text += fmt.Sprintf("\n\n[Showing lines %d-%d %s (%s limit). Use offset=%d to continue.]", startLineDisplay, endLineDisplay, totalDesc, FormatSize(DefaultMaxBytes), nextOffset)
		}
		details = ReadDetails{Truncation: &tr}
	case sel.userLimitedLines >= 0 && (sel.moreLinesBeyondScan || startLine+sel.userLimitedLines < sel.totalFileLines):
		nextOffset := startLine + sel.userLimitedLines + 1
		if sel.moreLinesBeyondScan {
			text = fmt.Sprintf("%s\n\n[More lines in file (%d+ total). Use offset=%d to continue.]", tr.Content, sel.totalFileLines, nextOffset)
		} else {
			remaining := sel.totalFileLines - (startLine + sel.userLimitedLines)
			text = fmt.Sprintf("%s\n\n[%d more lines in file. Use offset=%d to continue.]", tr.Content, remaining, nextOffset)
		}
	default:
		text = tr.Content
	}

	r := agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: text}}}
	if details != nil {
		r.Details = details
	}
	return r, nil
}

const readLineCountScanCap = 4 * 1024 * 1024

type selectedLines struct {
	totalFileLines      int
	moreLinesBeyondScan bool
	truncation          Truncation
	firstLineBytes      int
	userLimitedLines    int
}

func selectLines(ctx context.Context, reader *bufio.Reader, startLine int, limit *float64) (selectedLines, error) {
	lines, selected, lineBytes, firstLineBytes, totalBytes := 0, 0, 0, 0, 0
	postSelectionBytes := 0
	moreLinesBeyondScan := false
	var prefix strings.Builder
	for {
		if err := ctx.Err(); err != nil {
			return selectedLines{}, err
		}
		part, err := reader.ReadSlice('\n')
		if err != nil && err != bufio.ErrBufferFull && err != io.EOF {
			return selectedLines{}, err
		}
		withinLimit := limit == nil || float64(selected) < math.Trunc(*limit)
		if lines >= startLine && withinLimit {
			text := part
			if err == nil {
				text = part[:len(part)-1]
			}
			if lineBytes == 0 && selected > 0 {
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
		} else if lines >= startLine && (selected > DefaultMaxLines || !withinLimit || prefix.Len() > DefaultMaxBytes) {
			postSelectionBytes += len(part)
		}
		if err != bufio.ErrBufferFull {
			lines++
		}
		if err == io.EOF {
			break
		}
		if postSelectionBytes >= readLineCountScanCap {
			moreLinesBeyondScan = true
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
	return selectedLines{
		totalFileLines:      lines,
		moreLinesBeyondScan: moreLinesBeyondScan,
		truncation:          tr,
		firstLineBytes:      firstLineBytes,
		userLimitedLines:    userLimited,
	}, nil
}

func detectImageMimeType(data []byte) string {
	switch mime := http.DetectContentType(data); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return mime
	}
	return ""
}
