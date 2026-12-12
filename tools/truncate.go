package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxLines   = 2000
	DefaultMaxBytes   = 50 * 1024
	GrepMaxLineLength = 500
)

type TruncatedBy string

const (
	TruncatedByLines TruncatedBy = "lines"
	TruncatedByBytes TruncatedBy = "bytes"
)

type Truncation struct {
	Content               string      `json:"content"`
	Truncated             bool        `json:"truncated"`
	TruncatedBy           TruncatedBy `json:"truncatedBy"`
	TotalLines            int         `json:"totalLines"`
	TotalBytes            int         `json:"totalBytes"`
	OutputLines           int         `json:"outputLines"`
	OutputBytes           int         `json:"outputBytes"`
	LastLinePartial       bool        `json:"lastLinePartial"`
	FirstLineExceedsLimit bool        `json:"firstLineExceedsLimit"`
	MaxLines              int         `json:"maxLines"`
	MaxBytes              int         `json:"maxBytes"`
}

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
			lineBytes++
		}
		if outBytes+lineBytes > maxBytes {
			r.TruncatedBy = TruncatedByBytes
			break
		}
		out = append(out, lines[i])
		outBytes += lineBytes
	}
	if len(out) >= maxLines && outBytes <= maxBytes {
		r.TruncatedBy = TruncatedByLines
	}

	r.Content = strings.Join(out, "\n")
	r.OutputLines = len(out)
	r.OutputBytes = len(r.Content)
	return r
}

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
