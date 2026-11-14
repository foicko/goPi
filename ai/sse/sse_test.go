package sse

import (
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

// collect 把 Parse 的所有事件收集成切片，任何解析错误都让测试失败。
func collect(t *testing.T, r io.Reader) []Event {
	t.Helper()
	var out []Event
	for ev, err := range Parse(r) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		out = append(out, ev)
	}
	return out
}

// 用 T0.4 录制的真实数据：113 个事件，类型序列符合 Anthropic 的流结构。
func TestParseRecordedAnthropicText(t *testing.T) {
	f, err := os.Open("../providers/anthropic/testdata/text.sse")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	events := collect(t, f)
	if len(events) != 113 {
		t.Fatalf("got %d events, want 113", len(events))
	}
	counts := map[string]int{}
	for _, ev := range events {
		counts[ev.Event]++
		if !strings.HasPrefix(ev.Data, `{"type":"`+ev.Event+`"`) {
			t.Fatalf("event %q has unexpected data %s", ev.Event, ev.Data)
		}
	}
	want := map[string]int{
		"message_start": 1, "content_block_start": 2, "ping": 1, "content_block_delta": 105,
		"content_block_stop": 2, "message_delta": 1, "message_stop": 1,
	}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("counts = %v, want %v", counts, want)
	}
	if events[0].Event != "message_start" || events[len(events)-1].Event != "message_stop" {
		t.Fatalf("first=%s last=%s", events[0].Event, events[len(events)-1].Event)
	}
}

// 逐字节读取也要得到同样的结果（检验跨缓冲区边界的处理，尤其是 \r 落在末尾的情况）。
func TestParseOneByteReader(t *testing.T) {
	in := "event: a\r\ndata: 1\r\n\r\nevent: b\rdata: 2\r\rdata: 3\n\n"
	got := collect(t, iotest.OneByteReader(strings.NewReader(in)))
	want := []Event{{"a", "1"}, {"b", "2"}, {"", "3"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

// 表驱动测试（table-driven test）：Go 里最常见的测试写法。每个用例一行，t.Run 给每个用例一个子测试名，
// 失败时能直接看出是哪一种情况。这些用例对照的是 SSE 规范里容易写错的细节。
func TestParseEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []Event
	}{
		{"multi-line data", "event: x\ndata: line1\ndata: line2\n\n", []Event{{"x", "line1\nline2"}}},
		{"CRLF", "event: x\r\ndata: {}\r\n\r\n", []Event{{"x", "{}"}}},
		{"lone CR", "event: x\rdata: {}\r\r", []Event{{"x", "{}"}}},
		{"comment lines", ": keep-alive\nevent: x\n: another\ndata: 1\n\n", []Event{{"x", "1"}}},
		{"no trailing blank line", "event: x\ndata: last", []Event{{"x", "last"}}},
		{"data without event", "data: [DONE]\n\n", []Event{{"", "[DONE]"}}},
		{"only one leading space removed", "data:  two\n\n", []Event{{"", " two"}}},
		{"no space after colon", "data:{}\n\n", []Event{{"", "{}"}}},
		{"empty data line", "data\n\n", []Event{{"", ""}}},
		{"blank lines between events", "\n\nevent: a\ndata: 1\n\n\n\nevent: b\ndata: 2\n\n", []Event{{"a", "1"}, {"b", "2"}}},
		{"id and retry ignored", "id: 7\nretry: 100\nevent: a\ndata: 1\n\n", []Event{{"a", "1"}}},
		{"colon inside data", "data: {\"a\":\"b:c\"}\n\n", []Event{{"", `{"a":"b:c"}`}}},
		{"empty input", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := collect(t, strings.NewReader(c.in))
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v, want %#v", got, c.want)
			}
		})
	}
}

// 调用方 break 之后不再产出事件（yield 返回 false 时 Parse 必须立刻返回，否则会 panic）。
func TestParseStopsWhenConsumerBreaks(t *testing.T) {
	n := 0
	for range Parse(strings.NewReader("data: 1\n\ndata: 2\n\ndata: 3\n\n")) {
		n++
		if n == 2 {
			break
		}
	}
	if n != 2 {
		t.Fatalf("n = %d", n)
	}
}

// 读到一半连接断了：已经完整的事件照常交出，然后报告错误。
// iotest.ErrReader 是标准库提供的"一读就出错"的 Reader，专门用来测这种情况。
func TestParseReportsReadError(t *testing.T) {
	boom := errors.New("connection reset")
	r := io.MultiReader(strings.NewReader("data: 1\n\n"), iotest.ErrReader(boom))
	var events []Event
	var gotErr error
	for ev, err := range Parse(r) {
		if err != nil {
			gotErr = err
			continue
		}
		events = append(events, ev)
	}
	if len(events) != 1 || !errors.Is(gotErr, boom) {
		t.Fatalf("events=%v err=%v", events, gotErr)
	}
}
