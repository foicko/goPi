package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/truncate.ts：工具输出的截断。
//
//	DefaultMaxLines / DefaultMaxBytes ← DEFAULT_MAX_LINES / DEFAULT_MAX_BYTES
//	Truncation                        ← TruncationResult
//	FormatSize                        ← formatSize
//	TruncateHead                      ← truncateHead（保留开头，给 read 用）
//	TruncateTail                      ← truncateTail（保留结尾，给 bash 用）
//	truncateStringToBytesFromEnd      ← truncateStringToBytesFromEnd
//	TruncateLine                      ← truncateLine
//
// 为什么要截断：模型的上下文是有限的，一个 10MB 的日志文件或一次 `npm install` 的输出就能把它塞满。
// 截断有两个互相独立的上限，先碰到哪个算哪个：行数（2000 行）和字节数（50KB）。
// 除了 bash 的一个边界情况（最后一行本身就超过上限），永远不返回半行：半行代码会误导模型。
//
// 字节按 UTF-8 计（pi 的 Buffer.byteLength），Go 的 len(string) 本来就是 UTF-8 字节数。
// pi 的 truncateLine 按 UTF-16 码元计字符数，goPi 按 rune 计，对中文更准确。

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxLines = 2000
	DefaultMaxBytes = 50 * 1024
	// GrepMaxLineLength 是 TruncateLine 的默认字符数（pi 给 grep 用，goPi 暂时没有 grep 工具）。
	GrepMaxLineLength = 500
)

// TruncatedBy 说明是哪个上限触发了截断。
type TruncatedBy string

const (
	TruncatedByLines TruncatedBy = "lines"
	TruncatedByBytes TruncatedBy = "bytes"
)

// Truncation 是截断的结果。JSON 字段名和 pi 相同：它会原样放进工具结果的 details 里给界面用。
type Truncation struct {
	Content     string      `json:"content"`
	Truncated   bool        `json:"truncated"`
	TruncatedBy TruncatedBy `json:"truncatedBy"` // 没截断时为 ""
	TotalLines  int         `json:"totalLines"`
	TotalBytes  int         `json:"totalBytes"`
	OutputLines int         `json:"outputLines"` // 输出里完整的行数
	OutputBytes int         `json:"outputBytes"`
	// LastLinePartial：TruncateTail 时最后一行本身就超过字节上限，只保留了它的结尾。
	LastLinePartial bool `json:"lastLinePartial"`
	// FirstLineExceedsLimit：TruncateHead 时第一行本身就超过字节上限，输出为空。
	FirstLineExceedsLimit bool `json:"firstLineExceedsLimit"`
	MaxLines              int  `json:"maxLines"`
	MaxBytes              int  `json:"maxBytes"`
}

// TruncationOptions 的零值表示用默认上限。
type TruncationOptions struct {
	MaxLines int
	MaxBytes int
}

func (o TruncationOptions) limits() (int, int) {
	maxLines, maxBytes := o.MaxLines, o.MaxBytes
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	return maxLines, maxBytes
}

// splitLinesForCounting 按 \n 分行；结尾的换行不算多出来的一个空行（"a\nb\n" 是 2 行，不是 3 行）。
func splitLinesForCounting(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// FormatSize 把字节数格式化成 "512B"、"1.5KB"、"2.0MB"。
func FormatSize(bytes int) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%dB", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(bytes)/(1024*1024))
	}
}

// TruncateHead 保留开头：从第一行开始逐行累加，直到行数或字节数超过上限。适合读文件（先看开头）。
//
// 第一行本身就超过字节上限时，返回空内容并设置 FirstLineExceedsLimit：
// 调用方（read）会改为提示模型用 bash 的 head -c 之类去看。
func TruncateHead(content string, opts TruncationOptions) Truncation {
	maxLines, maxBytes := opts.limits()
	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)

	r := Truncation{TotalLines: totalLines, TotalBytes: totalBytes, MaxLines: maxLines, MaxBytes: maxBytes}
	if totalLines <= maxLines && totalBytes <= maxBytes {
		r.Content, r.OutputLines, r.OutputBytes = content, totalLines, totalBytes
		return r
	}

	r.Truncated = true
	if len(lines[0]) > maxBytes {
		r.TruncatedBy = TruncatedByBytes
		r.FirstLineExceedsLimit = true
		return r
	}

	var out []string
	outBytes := 0
	r.TruncatedBy = TruncatedByLines
	for i := 0; i < len(lines) && i < maxLines; i++ {
		lineBytes := len(lines[i])
		if i > 0 {
			lineBytes++ // 换行符
		}
		if outBytes+lineBytes > maxBytes {
			r.TruncatedBy = TruncatedByBytes
			break
		}
		out = append(out, lines[i])
		outBytes += lineBytes
	}
	// 行数先到上限、字节数没超：算按行截断（两个同时到时以行为准，和 pi 相同）。
	if len(out) >= maxLines && outBytes <= maxBytes {
		r.TruncatedBy = TruncatedByLines
	}

	r.Content = strings.Join(out, "\n")
	r.OutputLines = len(out)
	r.OutputBytes = len(r.Content)
	return r
}

// TruncateTail 保留结尾：从最后一行往前累加。适合命令输出（错误和最终结果通常在最后）。
//
// 唯一会返回半行的情况：最后一行本身就超过字节上限，这时保留它的最后 maxBytes 字节
// （从 UTF-8 字符边界开始），并设置 LastLinePartial。
func TruncateTail(content string, opts TruncationOptions) Truncation {
	maxLines, maxBytes := opts.limits()
	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)

	r := Truncation{TotalLines: totalLines, TotalBytes: totalBytes, MaxLines: maxLines, MaxBytes: maxBytes}
	if totalLines <= maxLines && totalBytes <= maxBytes {
		r.Content, r.OutputLines, r.OutputBytes = content, totalLines, totalBytes
		return r
	}

	r.Truncated = true
	r.TruncatedBy = TruncatedByLines
	// 先倒着收集，最后再反转，避免每次往切片头部插入。
	var rev []string
	outBytes := 0
	for i := len(lines) - 1; i >= 0 && len(rev) < maxLines; i-- {
		lineBytes := len(lines[i])
		if len(rev) > 0 {
			lineBytes++
		}
		if outBytes+lineBytes > maxBytes {
			r.TruncatedBy = TruncatedByBytes
			if len(rev) == 0 {
				partial := truncateStringToBytesFromEnd(lines[i], maxBytes)
				rev = append(rev, partial)
				outBytes = len(partial)
				r.LastLinePartial = true
			}
			break
		}
		rev = append(rev, lines[i])
		outBytes += lineBytes
	}
	if len(rev) >= maxLines && outBytes <= maxBytes {
		r.TruncatedBy = TruncatedByLines
	}

	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	r.Content = strings.Join(rev, "\n")
	r.OutputLines = len(rev)
	r.OutputBytes = len(r.Content)
	return r
}

// truncateStringToBytesFromEnd 保留 s 的最后 maxBytes 字节，起点向后挪到 UTF-8 字符的开头，
// 不会切开一个多字节字符（UTF-8 的后续字节都是 10xxxxxx）。
func truncateStringToBytesFromEnd(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// TruncateLine 把一行截到 maxChars 个字符，并加上 "... [truncated]"。maxChars <= 0 时用 GrepMaxLineLength。
func TruncateLine(line string, maxChars int) (text string, wasTruncated bool) {
	if maxChars <= 0 {
		maxChars = GrepMaxLineLength
	}
	if utf8.RuneCountInString(line) <= maxChars {
		return line, false
	}
	runes := []rune(line)
	return string(runes[:maxChars]) + "... [truncated]", true
}
