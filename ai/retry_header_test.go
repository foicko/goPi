package ai

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// 测试里可以用 net/http：_test.go 不算进 ai 包对外的依赖（go list -deps ./agent 看不到它）。
// 这里用真的 http.Header，顺便确认它满足 Header 接口；日期和 http.ParseTime 的结果对照。
func TestRetryAfterHeader(t *testing.T) {
	future := time.Now().Add(90 * time.Second).UTC()
	cases := []struct {
		name     string
		header   http.Header
		min, max time.Duration
	}{
		{"毫秒优先", http.Header{"Retry-After-Ms": {"1500"}, "Retry-After": {"9"}}, 1500 * time.Millisecond, 1500 * time.Millisecond},
		{"秒数", http.Header{"Retry-After": {"7"}}, 7 * time.Second, 7 * time.Second},
		{"IMF-fixdate", http.Header{"Retry-After": {future.Format(http.TimeFormat)}}, 80 * time.Second, 90 * time.Second},
		{"RFC 850", http.Header{"Retry-After": {future.Format(time.RFC850)}}, 80 * time.Second, 90 * time.Second},
		{"asctime", http.Header{"Retry-After": {future.Format(time.ANSIC)}}, 80 * time.Second, 90 * time.Second},
		{"过去的日期", http.Header{"Retry-After": {"Mon, 02 Jan 2006 15:04:05 GMT"}}, 0, 0},
		{"看不懂", http.Header{"Retry-After": {"soon"}}, 0, 0},
		{"没有", http.Header{}, 0, 0},
	}
	for _, c := range cases {
		if got := RetryAfterHeader(c.header); got < c.min || got > c.max {
			t.Errorf("%s: got %v, want between %v and %v", c.name, got, c.min, c.max)
		}
	}
}

// parseHTTPDate 必须和 net/http 的 ParseTime 认同样的写法、得到同样的时间。
func TestParseHTTPDateMatchesNetHTTP(t *testing.T) {
	for _, v := range []string{
		"Sun, 06 Nov 1994 08:49:37 GMT",
		"Sunday, 06-Nov-94 08:49:37 GMT",
		"Sun Nov  6 08:49:37 1994",
		"2026-11-18T10:00:00Z",
		"",
	} {
		want, wantErr := http.ParseTime(v)
		got, ok := parseHTTPDate(v)
		if ok != (wantErr == nil) || (ok && !got.Equal(want)) {
			t.Errorf("parseHTTPDate(%q) = %v, %v; net/http: %v, %v", v, got, ok, want, wantErr)
		}
	}
}

func TestModelListError(t *testing.T) {
	err := ModelListError(401, "401 Unauthorized", strings.NewReader(`{"error":{"message":"bad key"}}`))
	if err == nil || err.Error() != "获取模型列表失败（HTTP 401）：bad key" {
		t.Fatalf("got %v", err)
	}
	err = ModelListError(404, "404 Not Found", strings.NewReader(""))
	if err == nil || err.Error() != "获取模型列表失败（HTTP 404）：404 Not Found" {
		t.Fatalf("got %v", err)
	}
}
