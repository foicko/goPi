package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/rpc"
)

func modelFor(r config.Resolved) ai.Model {
	return ai.Model{
		ID:            r.Model.ID,
		API:           r.API,
		Provider:      r.ProviderID,
		BaseURL:       r.BaseURL,
		Reasoning:     r.Model.Reasoning,
		MaxTokens:     r.Model.OutputLimit(),
		ContextWindow: r.Model.Window(),
		Input:         r.Model.InputTypes(),
	}
}

func modelLabel(r config.Resolved) string {
	name := r.Model.Name
	if name == "" {
		name = r.Model.ID
	}
	return r.ProviderName + " · " + name
}

// A run and its compactions share one credential even if settings change.
type requestKey struct{}

func settingsProvider(showRaw bool) ai.Provider {
	return ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		key, _ := ctx.Value(requestKey{}).(string)
		registry := ai.Registry{
			ai.APIAnthropicMessages: &anthropic.Client{APIKey: key},
			ai.APIOpenAIResponses:   &openai.Client{APIKey: key},
		}
		if showRaw {
			prev := opts.OnRequest
			url := strings.TrimRight(m.BaseURL, "/") + "/v1/messages"
			if m.API == ai.APIOpenAIResponses {
				url = openai.Endpoint(m.BaseURL)
			}
			opts.OnRequest = func(body []byte) {
				fmt.Fprintf(os.Stderr, "→ POST %s\n%s\n\n", url, body)
				if prev != nil {
					prev(body)
				}
			}
		}
		return registry.Stream(ctx, m, conv, opts)
	})
}

func noKeyError(r config.Resolved) error {
	return fmt.Errorf("服务商 %s 还没有 API key：请在「设置」或 settings.json 中填写", r.ProviderName)
}

// Only operations that depend on live model settings override AgentSession methods.
type settingsRunner struct {
	*coding.AgentSession
	store      *config.Store
	loadPrompt func(string) coding.Resources

	mu     sync.Mutex
	choice config.Choice
}

func newSettingsRunner(sess *coding.AgentSession, store *config.Store, choice config.Choice) *settingsRunner {
	return &settingsRunner{AgentSession: sess, store: store, choice: choice}
}

func (r *settingsRunner) resolve() (config.Resolved, error) {
	res, level, err := r.store.Resolve(r.choiceNow())
	if err != nil {
		return res, err
	}
	if res.Key == "" {
		return res, noKeyError(res)
	}
	r.Agent().SetModel(modelFor(res))
	r.Agent().SetThinkingLevel(level)
	r.SetAutoCompactionEnabled(res.AutoCompaction)
	r.SetAutoRetryEnabled(res.AutoRetry)
	if r.loadPrompt != nil {
		prompt := r.loadPrompt(res.SystemPrompt)
		r.ApplySystemPrompt(prompt.Preamble, prompt.SystemPrompt, prompt.AppendSystemPrompt)
	}
	return res, nil
}

func (r *settingsRunner) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	res, err := r.resolve()
	if err != nil {
		return err
	}
	return r.AgentSession.Run(context.WithValue(ctx, requestKey{}, res.Key), req, io)
}

func (r *settingsRunner) Compact(ctx context.Context, instructions string, io protocol.RunIO) error {
	res, err := r.resolve()
	if err != nil {
		return err
	}
	return r.AgentSession.Compact(context.WithValue(ctx, requestKey{}, res.Key), instructions, io)
}

func (r *settingsRunner) GenerateTitle(ctx context.Context) (string, error) {
	res, _, err := r.store.Resolve(r.choiceNow())
	if err != nil {
		return "", err
	}
	if res.Key == "" {
		return "", noKeyError(res)
	}
	return r.AgentSession.GenerateTitleFor(context.WithValue(ctx, requestKey{}, res.Key), modelFor(res))
}

func modelChoice(res config.Resolved, level ai.ThinkingLevel) protocol.ModelChoice {
	return protocol.ModelChoice{Provider: res.ProviderID, Model: res.Model.ID, ThinkingLevel: string(level), Label: modelLabel(res)}
}

func (r *settingsRunner) CurrentModel() protocol.ModelChoice {
	res, level, err := r.store.Resolve(r.choiceNow())
	if err != nil {
		return protocol.ModelChoice{}
	}
	return modelChoice(res, level)
}

func (r *settingsRunner) SelectModel(c protocol.ModelChoice, persist bool) error {
	next := r.choiceNow()
	if c.Provider != "" || c.Model != "" {
		next.Provider, next.Model = c.Provider, c.Model
		if !r.store.Exists(next) {
			return fmt.Errorf("设置里没有模型 %s/%s", c.Provider, c.Model)
		}
	}
	if c.ThinkingLevel != "" {
		level := ai.ThinkingLevel(c.ThinkingLevel)
		if !slices.Contains(config.ThinkingLevels, level) {
			return fmt.Errorf("不认识的思考强度 %q", c.ThinkingLevel)
		}
		next.ThinkingLevel = level
	}
	r.mu.Lock()
	r.choice = next
	r.mu.Unlock()
	if !persist || next.Provider == "cli" {
		return nil
	}
	u := config.DefaultsUpdate{DefaultThinkingLevel: &next.ThinkingLevel}
	if c.Provider != "" {
		u.DefaultProvider, u.DefaultModel = &next.Provider, &next.Model
	}
	return r.store.SetDefaults(u)
}

func (r *settingsRunner) SessionStats() protocol.SessionStats {
	st := r.AgentSession.SessionStats()
	if res, level, err := r.store.Resolve(r.choiceNow()); err == nil {
		choice := modelChoice(res, level)
		st.Model = &choice
		st.AutoCompaction, st.AutoRetry = res.AutoCompaction, res.AutoRetry
		st.ContextWindow = res.Model.Window()
	} else {
		st.AutoCompaction, st.AutoRetry = r.store.AutoCompaction(), r.store.AutoRetry()
	}
	return st
}

func (r *settingsRunner) choiceNow() config.Choice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.choice
}

func (r *settingsRunner) Fork(entryID string, clone bool) (coding.Runtime, string, error) {
	child, text, err := r.AgentSession.Fork(entryID, clone)
	if err != nil {
		return nil, "", err
	}
	next := newSettingsRunner(child.Core(), r.store, r.choiceNow())
	next.loadPrompt = r.loadPrompt
	return next, text, nil
}

func (h *rpcHost) DiscoverModels(ctx context.Context, req rpc.DiscoverRequest) ([]config.Model, error) {
	key, err := h.Store.DiscoveryKey(req.ProviderID, req.API, req.BaseURL, req.APIKey)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, errors.New("先填写 API key")
	}
	var infos []ai.ModelInfo
	switch req.API {
	case ai.APIAnthropicMessages:
		infos, err = anthropic.ListModels(ctx, req.BaseURL, key)
	case ai.APIOpenAIResponses:
		infos, err = openai.ListModels(ctx, req.BaseURL, key)
	default:
		return nil, fmt.Errorf("不认识的接口协议 %q", req.API)
	}
	if err != nil {
		return nil, err
	}
	out := make([]config.Model, 0, len(infos))
	for _, in := range infos {
		out = append(out, config.Model{
			ID:            in.ID,
			Name:          in.Name,
			Reasoning:     likelyReasoningModel(in.ID),
			ContextWindow: in.ContextWindow,
			MaxTokens:     in.MaxTokens,
			Input:         in.Input,
		})
	}
	return out, nil
}

func likelyReasoningModel(id string) bool {
	s := strings.ToLower(strings.TrimSpace(id))
	for _, prefix := range []string{
		"o1", "o3", "o4",
		"gpt-5", "gpt-6",
		"claude-3-7", "claude-3.7", "claude-4", "claude-sonnet-4", "claude-opus-4", "claude-opus-5", "claude-haiku-4",
		"deepseek-r1", "deepseek-reasoner", "deepseek-v4",
		"qwq", "qwen3", "gemini-2.5", "gemini-3",
	} {
		if s == prefix || strings.HasPrefix(s, prefix+"-") || strings.HasPrefix(s, prefix+".") || strings.Contains(s, "reasoner") || strings.Contains(s, "thinking") {
			return true
		}
	}
	return false
}
