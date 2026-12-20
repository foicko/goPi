package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/rpc"
	"gopi/tools/env"
	"gopi/tools/shell"
)

const testSettings = `{
  "defaultProvider": "deepseek", "defaultModel": "deepseek-flash", "defaultThinkingLevel": "low",
  "providers": {
    "deepseek": {"name": "DeepSeek", "api": "anthropic-messages", "baseUrl": "https://api.deepseek.com/anthropic",
      "models": [{"id": "deepseek-flash", "reasoning": true, "maxTokens": 4096}]},
    "openai": {"name": "OpenAI", "api": "openai-responses", "baseUrl": "https://api.openai.com/v1", "apiKey": "sk-openai-0000000000",
      "models": [{"id": "gpt-6", "contextWindow": 400000}]}
  }
}`

func TestSettingsRunnerUsesTheSessionsModel(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "GOPI_MODEL"} {
		t.Setenv(k, "")
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(testSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.Load(path, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	p := faux.New(faux.Reply(faux.Message(faux.Text("one"))), faux.Reply(faux.Message(faux.Text("two"))), faux.Reply(faux.Message(faux.Text("title"))))
	type call struct {
		model ai.Model
		opts  ai.StreamOptions
		key   string
	}
	var calls []call
	provider := ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		key, _ := ctx.Value(requestKey{}).(string)
		calls = append(calls, call{m, opts, key})
		return p.Stream(ctx, m, conv, opts)
	})
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	sess, err := coding.NewSession(coding.Options{Provider: provider, Env: env.NewMemory("/p", nil), Shell: &sh}, nil, ai.RetryPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	r := newSettingsRunner(sess, store, store.Default())
	run := func() error {
		return r.Run(context.Background(), protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}, protocol.RunIO{Emit: func(any) {}})
	}

	if err := run(); err == nil || !strings.Contains(err.Error(), "DeepSeek") {
		t.Fatalf("want a missing-key error naming DeepSeek, got %v", err)
	}
	if len(calls) != 0 {
		t.Fatal("must not call the provider without a key")
	}
	if c := r.CurrentModel(); c.Provider != "deepseek" || c.Label != "DeepSeek · deepseek-flash" || c.ThinkingLevel != "low" {
		t.Fatalf("current %+v", c)
	}

	if err := r.SelectModel(protocol.ModelChoice{Provider: "openai", Model: "gpt-6", ThinkingLevel: "high"}, true); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if d := store.Default(); d.Provider != "openai" || d.ThinkingLevel != ai.ThinkingHigh {
		t.Fatalf("persist: %+v", d)
	}

	if err := store.PutProvider("deepseek", config.ProviderUpdate{Name: "DeepSeek", API: ai.APIAnthropicMessages, BaseURL: "https://api.deepseek.com/anthropic",
		APIKey: "sk-deepseek-000000", Models: []config.Model{{ID: "deepseek-flash", Reasoning: true, MaxTokens: 4096}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.SelectModel(protocol.ModelChoice{Provider: "deepseek", Model: "deepseek-flash"}, false); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}

	if len(calls) != 2 {
		t.Fatalf("calls: %d", len(calls))
	}
	first, second := calls[0], calls[1]
	if first.model.ID != "gpt-6" || first.model.Provider != "openai" || first.model.API != ai.APIOpenAIResponses || first.model.ContextWindow != 400000 ||
		first.opts.Reasoning != ai.ThinkingOff || first.key != "sk-openai-0000000000" {
		t.Fatalf("first run: %+v %+v %s", first.model, first.opts, first.key)
	}
	if second.model.ID != "deepseek-flash" || second.model.Provider != "deepseek" || second.model.MaxTokens != 4096 ||
		second.opts.Reasoning != ai.ThinkingHigh || second.key != "sk-deepseek-000000" {
		t.Fatalf("second run: %+v %+v %s", second.model, second.opts, second.key)
	}

	title, err := r.GenerateTitle(t.Context())
	if err != nil || title != "title" || len(calls) != 3 || calls[2].key != second.key || calls[2].model.ID != second.model.ID {
		t.Fatalf("title=%q err=%v calls=%d", title, err, len(calls))
	}
	child, _, err := r.Fork("", true)
	if err != nil {
		t.Fatal(err)
	}
	if child.Core().Session().ID() == r.Core().Session().ID() {
		t.Fatal("clone reused the parent session")
	}
	original := r.CurrentModel()
	if err := r.SelectModel(protocol.ModelChoice{Provider: "openai", Model: "gpt-6"}, false); err != nil {
		t.Fatal(err)
	}
	if got := child.SessionStats().Model; got == nil || *got != original {
		t.Fatalf("cloned model = %+v, want %+v", got, original)
	}

	if err := r.SelectModel(protocol.ModelChoice{Provider: "openai", Model: "nope"}, false); err == nil {
		t.Fatal("selecting an unknown model should fail")
	}
}

func TestInitialSessionResumesOnlyPersistedWorkspace(t *testing.T) {
	root := t.TempDir()
	store, err := config.Load(filepath.Join(root, "settings.json"), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	opts := options{cwd: root, demo: true, continueLast: true, noContextFiles: true}
	open := func() *coding.AgentSession {
		t.Helper()
		dir, err := sessionDir(opts)
		if err != nil {
			t.Fatal(err)
		}
		host := rpcHost{c: opts, Store: store, dir: dir}
		r, err := host.initialSession()
		if err != nil {
			t.Fatal(err)
		}
		return r.Core()
	}
	if open().SessionStats().SessionFile != "" {
		t.Fatal("demo must default to memory")
	}
	opts.sessionDir = filepath.Join(root, "sessions")
	s := open()
	if _, err := s.Session().AppendMessage(&ai.UserMessage{Timestamp: 123, Content: []ai.Content{ai.TextContent{Text: "saved"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session().AppendMessage(&ai.AssistantMessage{Timestamp: 124, Content: []ai.Content{ai.TextContent{Text: "answer"}}}); err != nil {
		t.Fatal(err)
	}
	for _, paged := range []bool{false, true} {
		opts.pagedHistory = paged
		resumed := open()
		if resumed.Session().ID() != s.Session().ID() || len(resumed.Session().Transcript()) != 2 {
			t.Fatalf("failed to restore session, paged=%v", paged)
		}
	}
	opts.noSession = true
	if len(open().Session().Transcript()) != 0 {
		t.Fatal("no-session resumed saved history")
	}

	// Direct -session opens the requested session immediately and falls back to
	// a new session if the file is missing or unreadable.
	opts.noSession = false
	opts.continueLast = false
	opts.pagedHistory = true
	opts.sessionPath = s.Session().File()
	direct := open()
	if direct.Session().ID() != s.Session().ID() || len(direct.Session().Transcript()) != 2 {
		t.Fatalf("direct -session did not open target: id=%s len=%d", direct.Session().ID(), len(direct.Session().Transcript()))
	}
	opts.sessionPath = filepath.Join(opts.sessionDir, "missing.jsonl")
	fallback := open()
	if fallback.Session().ID() == s.Session().ID() || len(fallback.Session().Transcript()) != 0 {
		t.Fatalf("missing -session did not fall back to new session: id=%s", fallback.Session().ID())
	}
}

func TestDiscoveryCredentialsStayAtConfiguredEndpoint(t *testing.T) {
	root := t.TempDir()
	store, err := config.Load(filepath.Join(root, "settings.json"), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request to another endpoint") }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing credential")
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()
	if err = store.PutProvider("local", config.ProviderUpdate{API: ai.APIOpenAIResponses, BaseURL: srv.URL, APIKey: "fixture", Models: []config.Model{{ID: "m"}}}); err != nil {
		t.Fatal(err)
	}
	host := rpcHost{Store: store}
	for _, url := range []string{srv.URL, other.URL} {
		_, err := host.DiscoverModels(t.Context(), rpc.DiscoverRequest{ProviderID: "local", API: ai.APIOpenAIResponses, BaseURL: url})
		if err == nil {
			t.Error("invalid discovery succeeded")
		}
	}
}
