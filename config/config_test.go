package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/ai"
)

// clearEnv 让测试不受本机环境变量影响。
func clearEnv(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "GOPI_MODEL"} {
		t.Setenv(k, "")
	}
}

func ptr[T any](v T) *T { return &v }

func TestLoadPrecedence(t *testing.T) {
	clearEnv(t)
	t.Setenv("GOPI_MODEL", "env-model")
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890")
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(`{"model":"file-model","baseUrl":"https://file.example","maxTokens":4096}`), 0o600)

	s, err := Load(path, Settings{BaseURL: "https://flag.example"})
	if err != nil {
		t.Fatal(err)
	}
	got := s.Get()
	if got.Model != "file-model" || got.BaseURL != "https://flag.example" || got.MaxTokens != 4096 || got.ThinkingLevel != ai.ThinkingLow {
		t.Fatalf("got %+v", got)
	}
	if got.APIKey != "env-key-1234567890" || s.Public().APIKeySource != "env" {
		t.Fatalf("key should come from env: %+v", s.Public())
	}
}

func TestLoadMissingFile(t *testing.T) {
	clearEnv(t)
	s, err := Load(filepath.Join(t.TempDir(), "nope", "settings.json"), Settings{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Get() != Defaults() {
		t.Fatalf("got %+v", s.Get())
	}
	if p := s.Public(); p.HasAPIKey || p.APIKeyHint != "" {
		t.Fatalf("no key expected: %+v", p)
	}
}

func TestLoadBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(`{`), 0o600)
	if _, err := Load(path, Settings{}); err == nil {
		t.Fatal("want error")
	}
}

func TestApplySavesOnlyChangedFields(t *testing.T) {
	clearEnv(t)
	t.Setenv("ANTHROPIC_BASE_URL", "https://env.example")
	path := filepath.Join(t.TempDir(), "gopi", "settings.json")
	s, _ := Load(path, Settings{})

	err := s.Apply(Update{Model: ptr(" deepseek-flash "), APIKey: ptr("sk-test-abcdefgh9876"), ThinkingLevel: ptr(ai.ThinkingHigh)})
	if err != nil {
		t.Fatal(err)
	}
	got := s.Get()
	if got.Model != "deepseek-flash" || got.APIKey != "sk-test-abcdefgh9876" || got.ThinkingLevel != ai.ThinkingHigh {
		t.Fatalf("got %+v", got)
	}

	// 文件里只有改过的字段：baseUrl 来自环境变量，不应该被"冻结"进文件。
	var onDisk map[string]any
	data, _ := os.ReadFile(path)
	json.Unmarshal(data, &onDisk)
	if onDisk["baseUrl"] != nil || onDisk["model"] != "deepseek-flash" || onDisk["apiKey"] != "sk-test-abcdefgh9876" {
		t.Fatalf("file: %s", data)
	}

	// 重新加载得到同样的设置。
	again, _ := Load(path, Settings{})
	if again.Get() != got {
		t.Fatalf("reload %+v != %+v", again.Get(), got)
	}
	if p := again.Public(); p.APIKeyHint != "sk-…9876" || p.APIKeySource != "file" {
		t.Fatalf("public %+v", p)
	}
}

func TestApplyEmptyKeyKeepsKey(t *testing.T) {
	clearEnv(t)
	s, _ := Load(filepath.Join(t.TempDir(), "settings.json"), Settings{})
	s.Apply(Update{APIKey: ptr("sk-first-key-0001")})
	if err := s.Apply(Update{APIKey: ptr(""), MaxTokens: ptr(2048)}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.APIKey != "sk-first-key-0001" || got.MaxTokens != 2048 {
		t.Fatalf("got %+v", got)
	}
}

func TestApplyClearKeyFallsBackToEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890")
	s, _ := Load(filepath.Join(t.TempDir(), "settings.json"), Settings{})
	s.Apply(Update{APIKey: ptr("sk-file-key-0001")})
	if s.Public().APIKeySource != "file" {
		t.Fatal("want file")
	}
	if err := s.Apply(Update{ClearAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get().APIKey; got != "env-key-1234567890" || s.Public().APIKeySource != "env" {
		t.Fatalf("got %q %+v", got, s.Public())
	}
}

func TestApplyInvalidChangesNothing(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	s, _ := Load(path, Settings{})
	before := s.Get()
	cases := []Update{
		{Model: ptr("  ")},
		{BaseURL: ptr("api.deepseek.com")},
		{ThinkingLevel: ptr(ai.ThinkingLevel("max"))},
		{MaxTokens: ptr(10)},
		{Model: ptr("ok"), MaxTokens: ptr(0)},
	}
	for _, u := range cases {
		if err := s.Apply(u); err == nil {
			t.Errorf("%+v: want error", u)
		}
	}
	if s.Get() != before {
		t.Fatalf("changed: %+v", s.Get())
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("invalid update must not write the file")
	}
}

func TestBaseURLTrailingSlash(t *testing.T) {
	clearEnv(t)
	s, _ := Load(filepath.Join(t.TempDir(), "settings.json"), Settings{})
	s.Apply(Update{BaseURL: ptr("https://api.deepseek.com/anthropic/ ")})
	if got := s.Get().BaseURL; got != "https://api.deepseek.com/anthropic" {
		t.Fatalf("got %q", got)
	}
}

func TestPublicNeverContainsKey(t *testing.T) {
	clearEnv(t)
	s, _ := Load(filepath.Join(t.TempDir(), "settings.json"), Settings{})
	s.Apply(Update{APIKey: ptr("sk-secret-value-777")})
	data, _ := json.Marshal(s.Public())
	if strings.Contains(string(data), "secret-value") {
		t.Fatalf("key leaked: %s", data)
	}
}

// 接口协议可以换成 OpenAI Responses（阶段 8），不认识的协议被拒绝；换协议会写进设置文件。
func TestApplyAPI(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	s, _ := Load(path, Settings{})
	if err := s.Apply(Update{API: ptr("openai-chat")}); err == nil {
		t.Fatal("unknown API accepted")
	}
	if err := s.Apply(Update{API: ptr(ai.APIOpenAIResponses), BaseURL: ptr("https://api.deepseek.com/")}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.API != ai.APIOpenAIResponses || got.BaseURL != "https://api.deepseek.com" {
		t.Fatalf("settings = %+v", got)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"api": "openai-responses"`) {
		t.Fatalf("file = %s", data)
	}
}
