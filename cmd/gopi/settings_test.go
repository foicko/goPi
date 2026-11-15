package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// 设置改了以后，同一个 agent 的下一次运行用的是新模型、新思考强度、新的最大输出。
func TestSettingsRunnerAppliesSettingsEachRun(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "GOPI_MODEL"} {
		t.Setenv(k, "")
	}
	store, err := config.Load(filepath.Join(t.TempDir(), "settings.json"), config.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	p := faux.New(faux.Reply(faux.Message(faux.Text("one"))), faux.Reply(faux.Message(faux.Text("two"))))
	type call struct {
		model ai.Model
		opts  ai.StreamOptions
	}
	var calls []call
	provider := ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		calls = append(calls, call{m, opts})
		return p.Stream(ctx, m, conv, opts)
	})
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	sess, err := coding.NewSession(coding.Options{Provider: provider, Env: env.NewMemory("/p", nil), Shell: &sh}, nil, ai.RetryPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	r := settingsRunner{sess: sess, store: store}
	run := func() error {
		return r.Run(context.Background(), protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hi"}}}}, protocol.RunIO{Emit: func(any) {}})
	}

	// 没有 key：一开始就失败，不发请求。
	if err := run(); !errors.Is(err, errNoAPIKey) {
		t.Fatalf("want errNoAPIKey, got %v", err)
	}
	if len(calls) != 0 {
		t.Fatal("must not call the provider without a key")
	}

	key := "sk-test-0000000000"
	if err := store.Apply(config.Update{APIKey: &key}); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}

	model, base, effort, max := "deepseek-flash", "https://api.deepseek.com/anthropic", ai.ThinkingHigh, 4096
	if err := store.Apply(config.Update{Model: &model, BaseURL: &base, ThinkingLevel: &effort, MaxTokens: &max}); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}

	if len(calls) != 2 {
		t.Fatalf("calls: %d", len(calls))
	}
	first, second := calls[0], calls[1]
	if first.model.ID != config.Defaults().Model || first.opts.Reasoning != ai.ThinkingLow || first.model.MaxTokens != 16384 {
		t.Fatalf("first run: %+v %+v", first.model, first.opts)
	}
	if second.model.ID != "deepseek-flash" || second.model.Provider != base || second.model.BaseURL != base ||
		second.opts.Reasoning != ai.ThinkingHigh || second.model.MaxTokens != 4096 {
		t.Fatalf("second run: %+v %+v", second.model, second.opts)
	}
}

func TestProviderName(t *testing.T) {
	cases := map[string]string{
		"https://api.anthropic.com":          "https://api.anthropic.com",
		"https://api.deepseek.com/anthropic": "https://api.deepseek.com/anthropic",
		"http://localhost:8080":              "http://localhost:8080",
		"::bad":                              "anthropic",
	}
	for in, want := range cases {
		if got := providerName(in); got != want {
			t.Errorf("providerName(%q) = %q, want %q", in, got, want)
		}
	}
}
