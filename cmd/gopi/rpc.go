package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/internal/storage"
	"gopi/protocol"
	"gopi/rpc"
	"gopi/session"
	"gopi/tools/shell"
)

func rpcMode(ctx context.Context, c options, store *config.Store) int {
	// Keep stdout exclusive to JSONL, even when dependencies log to stdout.
	out := os.Stdout
	os.Stdout = os.Stderr

	cwd, err := filepath.Abs(c.cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	c.cwd = cwd
	dir, err := sessionDir(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	// Warm up shell detection concurrently with session loading so Windows
	// bash probing overlaps with opening a large initial session.
	go func() { _, _ = shell.Default() }()

	host := &rpcHost{c: c, Store: store, dir: dir}
	runner, err := host.initialSession()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}

	// The global mode is read on every call so settings changes apply at once.
	needs := func(req protocol.ApprovalRequest) bool {
		return coding.ApprovalPolicy(host.ApprovalMode(), c.cwd)(req)
	}
	if err := rpc.Run(ctx, rpc.Options{AllowSessionApproval: true, PagedHistory: c.pagedHistory, In: os.Stdin, Out: out, Runner: runner, Host: host, NeedsApproval: needs}); err != nil {
		fmt.Fprintln(os.Stderr, "gopi: rpc:", err)
		return 1
	}
	return 0
}

type rpcHost struct {
	c options
	*config.Store
	dir string

	mu           sync.Mutex
	demoApproval string
	cachedRes    *coding.Resources
	cachedPreset string
}

var _ rpc.Host = (*rpcHost)(nil)

func (h *rpcHost) NewSession() (coding.Runtime, error) {
	if h.dir == "" {
		return h.runner(session.InMemory(h.c.cwd))
	}
	sm, err := session.Create(h.c.cwd, h.dir)
	if err != nil {
		return nil, err
	}
	return h.runner(sm)
}

func (h *rpcHost) SwitchSession(path string) (coding.Runtime, error) {
	if h.dir == "" {
		return nil, errors.New("sessions are not saved in this run (-no-session or -demo), so there is nothing to switch to")
	}
	if storage.Portable {
		local, err := storage.Local(h.dir, path)
		if err != nil {
			return nil, err
		}
		path = local
	}
	open := session.OpenForWorkspace
	if h.c.pagedHistory {
		open = session.OpenPaged
	}
	sm, err := open(path, h.c.cwd)
	if err != nil {
		return nil, err
	}
	return h.runner(sm)
}

func (h *rpcHost) ListSessions(ctx context.Context) ([]rpc.SessionSummary, error) {
	return h.ListSessionsWithResident(ctx, nil)
}

func (h *rpcHost) ListSessionsWithResident(ctx context.Context, active *session.Manager) ([]rpc.SessionSummary, error) {
	if h.dir == "" {
		return nil, nil
	}
	var (
		resident map[string]struct{}
		inMemory *session.Info
	)
	if active != nil {
		if info, ok := active.PersistedInfo(); ok {
			if _, err := os.Stat(info.Path); err == nil {
				resident = map[string]struct{}{info.ID: {}}
				inMemory = &info
			}
		}
	}
	infos, err := session.ListIndexed(ctx, h.dir, h.c.cwd, resident)
	if err != nil {
		return nil, err
	}
	if inMemory != nil {
		if idx := slices.IndexFunc(infos, func(x session.Info) bool { return x.ID == inMemory.ID }); idx >= 0 {
			infos[idx] = *inMemory
		} else {
			infos = append(infos, *inMemory)
		}
		slices.SortFunc(infos, func(a, b session.Info) int { return b.Modified.Compare(a.Modified) })
	}
	out := make([]rpc.SessionSummary, len(infos))
	for i, in := range infos {
		out[i] = rpc.SessionSummary{
			Path: in.Path, ID: in.ID, Title: in.Title(), Name: in.Name, Archived: in.Archived,
			Created: in.Created.UnixMilli(), Modified: in.Modified.UnixMilli(), MessageCount: in.MessageCount,
		}
	}
	return out, nil
}

func (h *rpcHost) DeleteSession(ctx context.Context, id string) error {
	sessions, err := h.ListSessions(ctx)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.ID == id {
			if err := session.Delete(s.Path); err != nil {
				return err
			}
			session.RemoveListIndex(s.Path)
			return nil
		}
	}
	return errors.New("这个工作区里找不到该会话")
}

func (h *rpcHost) AvailableModels() []rpc.ModelInfo {
	if h.c.demo {
		return []rpc.ModelInfo{{Provider: demoModel.Provider, ProviderName: "演示", API: demoModel.API, ID: demoModel.ID,
			Reasoning: demoModel.Reasoning, Input: []string{"text"}, ContextWindow: demoModel.ContextWindow, HasAPIKey: true}}
	}
	var out []rpc.ModelInfo
	for _, p := range h.Store.Public().Providers {
		for _, m := range p.Models {
			out = append(out, rpc.ModelInfo{
				Provider: p.ID, ProviderName: p.Name, API: p.API, ID: m.ID, Name: m.Name, Reasoning: m.Reasoning,
				Input: m.InputTypes(), ContextWindow: m.ContextWindow, MaxTokens: m.MaxTokens, HasAPIKey: p.HasAPIKey,
			})
		}
	}
	return out
}

func (h *rpcHost) ThinkingLevels(provider, model string) []string {
	reasoning := false
	if h.c.demo {
		reasoning = demoModel.Reasoning
	} else {
		models := h.AvailableModels()
		i := slices.IndexFunc(models, func(m rpc.ModelInfo) bool { return m.Provider == provider && m.ID == model })
		reasoning = i >= 0 && models[i].Reasoning
	}
	if !reasoning {
		return []string{string(ai.ThinkingOff)}
	}
	out := make([]string, len(config.ThinkingLevels))
	for i, l := range config.ThinkingLevels {
		out[i] = string(l)
	}
	return out
}

func (h *rpcHost) SetAutoCompaction(r coding.Runtime, on bool) error {
	if h.c.demo {
		r.Core().SetAutoCompactionEnabled(on)
		return nil
	}
	return h.Store.SetDefaults(config.DefaultsUpdate{AutoCompaction: &on})
}

func (h *rpcHost) SetAutoRetry(r coding.Runtime, on bool) error {
	if h.c.demo {
		r.Core().SetAutoRetryEnabled(on)
		return nil
	}
	return h.Store.SetDefaults(config.DefaultsUpdate{AutoRetry: &on})
}

func (h *rpcHost) ApprovalMode() string {
	if h.c.yes {
		return config.ApprovalModeTurbo
	}
	if h.c.demo {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.demoApproval != "" {
			return h.demoApproval
		}
	}
	return h.Store.ApprovalMode()
}

// SessionTitles is off in demo mode: a title request would consume one of
// the scripted model replies.
func (h *rpcHost) SessionTitles() bool { return !h.c.demo && h.Store.SessionTitles() }

func (h *rpcHost) SetApprovalMode(mode string) error {
	if h.c.demo {
		h.mu.Lock()
		h.demoApproval = mode
		h.mu.Unlock()
		return nil
	}
	return h.Store.SetDefaults(config.DefaultsUpdate{ApprovalMode: &mode})
}

var _ rpc.SettingsHost = (*rpcHost)(nil)

func (h *rpcHost) Settings() config.Public { return h.Store.Public() }
func (h *rpcHost) SystemPrompts() any      { return listSystemPrompts(h.c, h.Store) }
