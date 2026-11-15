package ai

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseModelList(t *testing.T) {
	// Anthropic 的 display_name / max_input_tokens，OpenAI 兼容端点只有 id，有的还带 context_length。
	body := `{"data":[
		{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","max_input_tokens":1000000,"max_tokens":128000},
		{"id":"deepseek-flash","object":"model","owned_by":"deepseek","input_modalities":["text","audio"]},
		{"id":"qwen","name":"qwen","context_length":32768},
		{"display_name":"no id"}]}`
	got, err := ParseModelList(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	want := []ModelInfo{
		{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", ContextWindow: 1000000, MaxTokens: 128000},
		{ID: "deepseek-flash", Input: []string{"text"}},
		{ID: "qwen", ContextWindow: 32768},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("[%d] got %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, err := ParseModelList(strings.NewReader("<html>")); err == nil {
		t.Fatal("non-JSON should fail")
	}
}

func TestModelListErrorMessage(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"message":"Authentication Fails, Your api key is invalid","type":"authentication_error"}}`: "Authentication Fails, Your api key is invalid",
		`{"type":"error","error":{"type":"not_found_error","message":"Not found"}}`:                           "Not found",
		`{"error":"bad key"}`:  "bad key",
		`{"message":"nope"}`:   "nope",
		"  <html>502</html>\n": "<html>502</html>",
		"":                     "",
	} {
		if got := errorMessage([]byte(body)); got != want {
			t.Errorf("errorMessage(%q) = %q, want %q", body, got, want)
		}
	}
}
