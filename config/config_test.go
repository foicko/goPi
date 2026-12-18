package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopi/ai"
)

func clearEnv(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "GOPI_MODEL"} {
		t.Setenv(k, "")
	}
}

func ptr[T any](v T) *T { return &v }

func load(t *testing.T, content string, ov Overrides) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Load(path, ov)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

const twoProviders = `{
  "defaultProvider": "deepseek",
  "defaultModel": "deepseek-flash",
  "defaultThinkingLevel": "high",
  "providers": {
    "deepseek": {"name": "DeepSeek", "api": "openai-responses", "baseUrl": "https://api.deepseek.com", "apiKey": "sk-deepseek-1234567890",
      "models": [{"id": "deepseek-flash", "reasoning": true, "contextWindow": 1000000, "maxTokens": 384000}, {"id": "deepseek-chat"}]},
    "anthropic": {"api": "anthropic-messages", "baseUrl": "https://api.anthropic.com", "apiKey": "$TEST_ANTHROPIC_KEY",
      "models": [{"id": "claude-opus-5-5", "reasoning": true}]}
  }
}`

func TestNoFileStartsFromEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("ANTHROPIC_BASE_URL", "https://api.deepseek.com/anthropic")
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890")
	t.Setenv("GOPI_MODEL", "deepseek-flash")
	s, _ := load(t, "", Overrides{})
	res, level, err := s.Resolve(s.Default())
	if err != nil {
		t.Fatal(err)
	}
	if res.ProviderID != "deepseek" || res.ProviderName != "DeepSeek" || res.Model.ID != "deepseek-flash" || res.Key != "env-key-1234567890" || level != ai.ThinkingLow {
		t.Fatalf("got %+v %s", res, level)
	}
	if p := s.Public().Providers[0]; p.APIKeyEnv != "ANTHROPIC_API_KEY" || !p.HasAPIKey || !slices.Equal(p.Models[0].Input, []string{"text", "image"}) {
		t.Fatalf("public: %+v", p)
	}
}

func TestLoadKeepsProviderOrderAndResolves(t *testing.T) {
	clearEnv(t)
	t.Setenv("TEST_ANTHROPIC_KEY", "sk-ant-abcdefghijkl")
	s, _ := load(t, twoProviders, Overrides{})
	pub := s.Public()
	if len(pub.Providers) != 2 || pub.Providers[0].ID != "deepseek" || pub.Providers[1].ID != "anthropic" || pub.Providers[1].Name != "anthropic" {
		t.Fatalf("order/name: %+v", pub.Providers)
	}
	if m := pub.Providers[0].Models[1]; m.ContextWindow != DefaultContextWindow || m.MaxTokens != DefaultMaxTokens || !slices.Equal(m.Input, []string{"text", "image"}) {
		t.Fatalf("defaults: %+v", m)
	}
	res, level, err := s.Resolve(Choice{Provider: "anthropic", Model: "claude-opus-5-5", ThinkingLevel: ai.ThinkingMedium})
	if err != nil || res.Key != "sk-ant-abcdefghijkl" || res.API != ai.APIAnthropicMessages || level != ai.ThinkingMedium {
		t.Fatalf("got %+v %s %v", res, level, err)
	}
	if _, level, _ := s.Resolve(Choice{Provider: "deepseek", Model: "deepseek-chat", ThinkingLevel: ai.ThinkingHigh}); level != ai.ThinkingOff {
		t.Fatalf("non-reasoning model got %s", level)
	}
	if res, level, _ := s.Resolve(Choice{Provider: "gone", Model: "x"}); res.Model.ID != "deepseek-flash" || level != ai.ThinkingHigh {
		t.Fatalf("fallback: %+v %s", res, level)
	}
}

func TestMigrateLegacyFile(t *testing.T) {
	clearEnv(t)
	s, path := load(t, `{"model":"deepseek-flash","api":"openai-responses","baseUrl":"https://api.deepseek.com/","apiKey":"sk-legacy-1234567890",
		"reasoning":true,"thinkingLevel":"medium","maxTokens":384000,"contextWindow":1000000}`, Overrides{})
	res, level, err := s.Resolve(s.Default())
	if err != nil {
		t.Fatal(err)
	}
	if res.ProviderID != "deepseek" || res.BaseURL != "https://api.deepseek.com" || res.Key != "sk-legacy-1234567890" ||
		res.Model.Window() != 1000000 || res.Model.OutputLimit() != 384000 || !res.Model.Reasoning || level != ai.ThinkingMedium {
		t.Fatalf("got %+v %s", res, level)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"model":"deepseek-flash"`) {
		t.Fatalf("file rewritten on load: %s", data)
	}
	if err := s.SetDefaults(DefaultsUpdate{DefaultThinkingLevel: ptr(ai.ThinkingHigh)}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var raw map[string]json.RawMessage
	json.Unmarshal(data, &raw)
	if _, ok := raw["model"]; ok || raw["providers"] == nil || !strings.Contains(string(data), "sk-legacy-1234567890") {
		t.Fatalf("saved: %s", data)
	}
}

func TestPutProviderKeepsKeyAndOrder(t *testing.T) {
	clearEnv(t)
	s, path := load(t, twoProviders, Overrides{})
	u := ProviderUpdate{Name: "DeepSeek 2", API: ai.APIAnthropicMessages, BaseURL: "https://api.deepseek.com/anthropic/", Models: []Model{{ID: "deepseek-flash", Reasoning: true}}}
	if err := s.PutProvider("deepseek", u); err != nil {
		t.Fatal(err)
	}
	res, _, _ := s.Resolve(s.Default())
	if res.Key != "sk-deepseek-1234567890" || res.BaseURL != "https://api.deepseek.com/anthropic" || res.ProviderName != "DeepSeek 2" {
		t.Fatalf("empty apiKey should keep the old key: %+v", res)
	}
	if err := s.PutProvider("local", ProviderUpdate{API: ai.APIOpenAIResponses, BaseURL: "http://127.0.0.1:11434/v1", APIKey: "ollama", Models: []Model{{ID: "qwen", Input: []string{"text"}}}}); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if local := s2.Public().Providers[2].Models[0]; !slices.Equal(local.Input, []string{"text"}) {
		t.Fatalf("explicit text-only input lost: %+v", local)
	}
	ids := []string{}
	for _, p := range s2.Public().Providers {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "deepseek,anthropic,local" {
		t.Fatalf("order after save: %v", ids)
	}
	if err := s.PutProvider("deepseek", ProviderUpdate{API: ai.APIAnthropicMessages, BaseURL: "https://api.deepseek.com/anthropic", ClearAPIKey: true, Models: []Model{{ID: "deepseek-flash"}}}); err != nil {
		t.Fatal(err)
	}
	if res, _, _ := s.Resolve(s.Default()); res.Key != "" {
		t.Fatalf("key should be cleared: %+v", res)
	}
}

func TestDeleteDefaultProviderMovesDefault(t *testing.T) {
	clearEnv(t)
	s, _ := load(t, twoProviders, Overrides{})
	if err := s.DeleteProvider("deepseek"); err != nil {
		t.Fatal(err)
	}
	if d := s.Default(); d.Provider != "anthropic" || d.Model != "claude-opus-5-5" || d.ThinkingLevel != ai.ThinkingHigh {
		t.Fatalf("default after delete: %+v", d)
	}
	if err := s.DeleteProvider("nope"); err == nil {
		t.Fatal("deleting an unknown provider should fail")
	}
}

func TestInvalidChangesNothing(t *testing.T) {
	clearEnv(t)
	s, path := load(t, twoProviders, Overrides{})
	before, _ := os.ReadFile(path)
	bad := []ProviderUpdate{
		{API: "openai-completions", BaseURL: "https://x.example", Models: []Model{{ID: "m"}}},
		{API: ai.APIAnthropicMessages, BaseURL: "ftp://x.example", Models: []Model{{ID: "m"}}},
		{API: ai.APIAnthropicMessages, BaseURL: "https://x.example", Models: []Model{{ID: "m"}, {ID: "m"}}},
		{API: ai.APIAnthropicMessages, BaseURL: "https://x.example", Models: []Model{{ID: "m", ContextWindow: 8000, MaxTokens: 9000}}},
		{API: ai.APIAnthropicMessages, BaseURL: "https://x.example", APIKey: "!cat key.txt", Models: []Model{{ID: "m"}}},
	}
	for i, u := range bad {
		if err := s.PutProvider("x", u); err == nil {
			t.Fatalf("case %d should fail", i)
		}
	}
	if err := s.PutProvider("Bad ID", ProviderUpdate{API: ai.APIAnthropicMessages, BaseURL: "https://x.example"}); err == nil {
		t.Fatal("bad id should fail")
	}
	if err := s.SetDefaults(DefaultsUpdate{DefaultModel: ptr("nope")}); err == nil {
		t.Fatal("unknown default model should fail")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("file changed:\n%s", after)
	}
}

func TestResolveKey(t *testing.T) {
	t.Setenv("MY_KEY", "from-env")
	for raw, want := range map[string]string{"": "", "plain": "plain", "$MY_KEY": "from-env", "${MY_KEY}": "from-env", "$$abc": "$abc", "$!abc": "!abc", "$not a var": "$not a var"} {
		if got, err := resolveKey(raw); err != nil || got != want {
			t.Errorf("resolveKey(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := resolveKey("!echo hi"); err == nil {
		t.Error("!command should be rejected")
	}
}

func TestCommandLineOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890")
	s, path := load(t, twoProviders, Overrides{Model: "anthropic/claude-opus-5-5", ThinkingLevel: ai.ThinkingLow, MaxTokens: 2048})
	res, level, _ := s.Resolve(s.Default())
	if res.ProviderID != "anthropic" || level != ai.ThinkingLow || res.Model.OutputLimit() != 2048 {
		t.Fatalf("got %+v %s", res, level)
	}
	if strings.Join(s.Public().Overrides, " ") != "-model -effort -max-tokens" {
		t.Fatalf("overrides: %v", s.Public().Overrides)
	}
	s, _ = load(t, twoProviders, Overrides{BaseURL: "https://api.deepseek.com/", API: ai.APIOpenAIResponses, Model: "deepseek-flash"})
	res, _, _ = s.Resolve(s.Default())
	if res.ProviderID != "cli" || res.Key != "sk-deepseek-1234567890" || res.Model.Window() != 1000000 {
		t.Fatalf("cli provider: %+v", res)
	}
	if err := s.PutProvider("other", ProviderUpdate{API: ai.APIAnthropicMessages, BaseURL: "https://o.example", Models: []Model{{ID: "m"}}}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), `"cli"`) {
		t.Fatalf("cli provider written to file: %s", data)
	}
	if _, err := Load(path, Overrides{Model: "no-such-model"}); err == nil {
		t.Fatal("unknown -model without -base-url should fail")
	}
}

func TestPublicNeverContainsKey(t *testing.T) {
	clearEnv(t)
	s, _ := load(t, twoProviders, Overrides{})
	data, _ := json.Marshal(s.Public())
	if strings.Contains(string(data), "sk-deepseek-1234567890") {
		t.Fatalf("key leaked: %s", data)
	}
	if !strings.Contains(string(data), `"apiKeyHint":"sk-…7890"`) {
		t.Fatalf("hint missing: %s", data)
	}
}

func TestIDFromURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.deepseek.com/anthropic": "deepseek", "https://api.anthropic.com": "anthropic",
		"https://api.openai.com/v1": "openai", "http://127.0.0.1:11434/v1": "local", "http://localhost:8080": "local",
		"https://gateway.example.co.uk": "gateway",
	} {
		if got := idFromURL(in); got != want {
			t.Errorf("idFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApprovalModePersistenceAndValidation(t *testing.T) {
	clearEnv(t)
	s, path := load(t, twoProviders, Overrides{})
	if s.ApprovalMode() != ApprovalModeDefault || s.Public().ApprovalMode != ApprovalModeDefault {
		t.Fatalf("default approvalMode = %q", s.ApprovalMode())
	}
	turbo := ApprovalModeTurbo
	if err := s.SetDefaults(DefaultsUpdate{ApprovalMode: &turbo}); err != nil {
		t.Fatalf("set turbo: %v", err)
	}
	if s.ApprovalMode() != ApprovalModeTurbo {
		t.Fatalf("expected turbo, got %q", s.ApprovalMode())
	}
	reloaded, err := Load(path, Overrides{})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.ApprovalMode() != ApprovalModeTurbo {
		t.Fatalf("reloaded approvalMode = %q", reloaded.ApprovalMode())
	}
	bad := "yolo"
	if err := s.SetDefaults(DefaultsUpdate{ApprovalMode: &bad}); err == nil {
		t.Fatal("invalid approvalMode should fail")
	}
}

func TestSharedStoreDoesNotRestoreTurbo(t *testing.T) {
	a, path := load(t, `{"approvalMode":"turbo"}`, Overrides{})
	b, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.SetDefaults(DefaultsUpdate{ApprovalMode: ptr("default")}); err != nil {
		t.Fatal(err)
	}
	if b.ApprovalMode() != "default" {
		t.Fatal("stale approval mode")
	}
	if err = b.SetDefaults(DefaultsUpdate{AutoRetry: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if a.AutoRetry() || a.ApprovalMode() != "default" {
		t.Fatal("stale write")
	}
	if err = b.SetDefaults(DefaultsUpdate{ApprovalMode: ptr("turbo")}); err != nil {
		t.Fatal(err)
	}
	if a.ApprovalMode() != "turbo" {
		t.Fatal("not refreshed")
	}
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.ApprovalMode() != "default" || a.SetDefaults(DefaultsUpdate{}) == nil {
		t.Fatal("must fail closed on malformed settings")
	}
}

func TestConcurrentSharedStore(t *testing.T) {
	a, path := load(t, twoProviders, Overrides{})
	b, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		on := i%2 != 0
		done := make(chan error, 2)
		go func() { done <- a.SetDefaults(DefaultsUpdate{AutoRetry: &on}) }()
		go func() { done <- b.SetDefaults(DefaultsUpdate{AutoCompaction: &on}) }()
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if a.AutoCompaction() != on || b.AutoRetry() != on {
			t.Fatal("lost concurrent update")
		}
	}
}

func TestSharedStoreRespectsEmptyProviders(t *testing.T) {
	a, path := load(t, twoProviders, Overrides{})
	b, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"deepseek", "anthropic"} {
		if err := a.DeleteProvider(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SetDefaults(DefaultsUpdate{AutoRetry: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if len(a.Public().Providers) != 0 {
		t.Fatal("deleted provider came back")
	}
}

func TestRunSettingsSnapshot(t *testing.T) {
	store, _ := load(t, twoProviders, Overrides{})
	before, _, err := store.Resolve(Choice{})
	if err != nil {
		t.Fatal(err)
	}
	off, preset := false, "custom"
	if err := store.SetDefaults(DefaultsUpdate{AutoRetry: &off, AutoCompaction: &off, SystemPrompt: &preset}); err != nil {
		t.Fatal(err)
	}
	after, _, err := store.Resolve(Choice{})
	if err != nil {
		t.Fatal(err)
	}
	if !before.AutoRetry || !before.AutoCompaction || before.SystemPrompt != "" ||
		after.AutoRetry || after.AutoCompaction || after.SystemPrompt != preset {
		t.Fatal("run settings did not follow the selected snapshot")
	}
}

func TestResponsesOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if _, err := Load(path, Overrides{API: ai.APIOpenAIResponses}); err == nil {
		t.Fatal("must not guess an Anthropic model")
	}
	s, err := Load(path, Overrides{API: ai.APIOpenAIResponses, Model: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	if s.cli.APIKey != "$OPENAI_API_KEY" {
		t.Fatal("incorrect responses key variable")
	}
}

func TestSettingsReadersAllowReplacement(t *testing.T) {
	writer, path := load(t, twoProviders, Overrides{})
	reader, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
				if err := reader.reloadLocked(); err != nil {
					done <- err
					return
				}
			}
		}
	}()
	for i := 0; i < 30; i++ {
		if err := writer.SetDefaults(DefaultsUpdate{AutoRetry: ptr(i%2 == 0)}); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryKey(t *testing.T) {
	clearEnv(t)
	s, _ := load(t, twoProviders, Overrides{})
	const api = ai.APIOpenAIResponses
	const base = "https://api.deepseek.com"
	if key, err := s.DiscoveryKey("deepseek", api, base+"/", ""); err != nil || key != "sk-deepseek-1234567890" {
		t.Fatal("stored key unavailable", err)
	}
	for _, url := range []string{"https://example.org", "not a url", base + "/other"} {
		if key, err := s.DiscoveryKey("deepseek", api, url, ""); err == nil || key != "" {
			t.Fatal("reused key", url)
		}
	}
	t.Setenv("TEST_DISCOVERY", "fixture")
	if key, err := s.DiscoveryKey("", api, base, "$TEST_DISCOVERY"); err != nil || key != "fixture" {
		t.Fatal("env not resolved", err)
	}
	if err := s.PutProvider("deepseek", ProviderUpdate{API: api, BaseURL: "https://example.org"}); err == nil {
		t.Fatal("moved credential")
	}
}

func TestEmptyProvidersArray(t *testing.T) {
	clearEnv(t)
	s, _ := load(t, `{"providers":{}}`, Overrides{})
	raw, err := json.Marshal(s.Public())
	if err != nil || !strings.Contains(string(raw), `"providers":[]`) {
		t.Fatalf("%s %v", raw, err)
	}
}
