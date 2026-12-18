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

func TestParseOneByteReader(t *testing.T) {
	in := "event: a\r\ndata: 1\r\n\r\nevent: b\rdata: 2\r\rdata: 3\n\n"
	got := collect(t, iotest.OneByteReader(strings.NewReader(in)))
	want := []Event{{"a", "1"}, {"b", "2"}, {"", "3"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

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

func TestBOMAndEmptyEvent(t *testing.T) {
	got := collect(t, strings.NewReader("\ufeffdata: first\n\nevent: pending\n\ndata:\n\n"))
	if !reflect.DeepEqual(got, []Event{{Data: "first"}, {}}) {
		t.Fatal(got)
	}
}
