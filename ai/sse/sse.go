// Package sse 把 Server-Sent Events 字节流切分成一个个事件。
//
// 这一层故意保持"愚蠢"：只按 SSE 规范切分 event 和 data，不解析 JSON，也不认识任何厂商的事件。
// Anthropic（阶段 1）和 OpenAI Responses（阶段 8）都用它。
//
// 对应 pi 的 consumeLine / decodeSseLine / flushSseEvent / iterateSseMessages
// （study/02-anthropic-provider/anthropic-messages.ts）。
package sse

import (
	"bufio"
	"bytes"
	"io"
	"iter"
	"strings"
)

// Event 是一个 SSE 事件。
type Event struct {
	Event string // "event:" 字段；没有时为空（OpenAI Chat Completions 就只有 data）
	Data  string // 所有 "data:" 行，用 "\n" 连接
}

// MaxLineSize 是单行的最大长度。Responses 协议的 response.completed 会带上完整输出，可能很长。
const MaxLineSize = 16 << 20

// Parse 逐个产出 r 里的事件。读取出错时产出 (Event{}, err) 并结束。
//
// 处理的情况：
//   - 行结束符可以是 \n、\r\n 或单独的 \r；
//   - 多行 data: 用 \n 连接；
//   - 以 ":" 开头的是注释行，忽略；
//   - "字段:值" 里值开头的一个空格要去掉；没有冒号的行，整行是字段名、值为空；
//   - 空行表示一个事件结束；既没有 event 也没有 data 的空事件不产出；
//   - 流结束时最后一个事件后面没有空行，也照样产出（和 pi 一样，比规范宽松）。
//   - id、retry 等其他字段忽略。
func Parse(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), MaxLineSize)
		sc.Split(scanLines)

		var (
			event   string
			hasData bool
			data    strings.Builder
		)
		flush := func() bool {
			if event == "" && !hasData {
				return true
			}
			ev := Event{Event: event, Data: data.String()}
			event, hasData = "", false
			data.Reset()
			return yield(ev, nil)
		}

		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if !flush() {
					return
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue // 注释
			}
			field, value, found := strings.Cut(line, ":")
			if found {
				value = strings.TrimPrefix(value, " ")
			}
			switch field {
			case "event":
				event = value
			case "data":
				if hasData {
					data.WriteByte('\n')
				}
				data.WriteString(value)
				hasData = true
			}
		}
		if err := sc.Err(); err != nil {
			yield(Event{}, err)
			return
		}
		flush()
	}
}

// scanLines 是 bufio.SplitFunc：按 \n、\r\n 或单独的 \r 切行，返回的行不含行结束符。
func scanLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		if data[i] == '\n' {
			return i + 1, data[:i], nil
		}
		// data[i] == '\r'：要看下一个字节是不是 '\n'
		if i+1 < len(data) {
			if data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			return i + 1, data[:i], nil
		}
		if atEOF {
			return i + 1, data[:i], nil
		}
		return 0, nil, nil // '\r' 正好在缓冲区末尾，再读一点才能判断
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}
