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
//
// 一个 SSE 事件在线上长这样（每行一个字段，空行结束）：
//
//	event: content_block_delta
//	data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}
//
// iter.Seq2 让调用方写 for ev, err := range sse.Parse(body)；调用方 break 时 yield 返回 false，
// 我们立刻停止读取（真正关闭 HTTP 连接是调用方 resp.Body.Close 的事）。
func Parse(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		sc := bufio.NewScanner(r)
		// bufio.Scanner 默认单行最多 64KB，超过就报 ErrTooLong。初始缓冲 64KB，最多允许涨到 MaxLineSize。
		sc.Buffer(make([]byte, 0, 64*1024), MaxLineSize)
		// 默认的 ScanLines 不认单独的 \r，所以换成自己的切行函数。
		sc.Split(scanLines)

		// 正在累积的事件：遇到空行时由 flush 交出去并清空。
		var (
			event   string
			hasData bool // 区分"没有 data 行"和"有一行空的 data:"，后者也算一个事件
			data    strings.Builder
		)
		// flush 返回 false 表示调用方不想再要了，外层应该立刻 return。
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
			// strings.Cut 只按第一个冒号切："data: {"a":1}" → field="data"，value=` {"a":1}`，
			// JSON 里的冒号不受影响。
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
		// sc.Scan 返回 false 有两种原因：正常读到 EOF（Err 为 nil），或者读取出错（例如连接中断、行太长）。
		if err := sc.Err(); err != nil {
			yield(Event{}, err)
			return
		}
		// 正常结束：交出最后一个没有以空行结尾的事件（如果有）。
		flush()
	}
}

// scanLines 是 bufio.SplitFunc：按 \n、\r\n 或单独的 \r 切行，返回的行不含行结束符。
//
// SplitFunc 的约定：Scanner 把缓冲区里还没处理的字节 data 交给我们，
//   - 返回 (advance>0, token, nil)：消耗 advance 个字节，产出 token 这一行；
//   - 返回 (0, nil, nil)：数据不够，请再多读一些再来问我；
//   - atEOF 为 true 表示后面不会再有数据了，剩下的必须处理掉。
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
