package main

// 【RPC 模式】本文件属于 2026-12-10 移植的 RPC 模式（分支 rpc-mode，回退点是标签 pre-rpc-mode）。
//
// -rpc：把 gopi 当成子进程，用 stdin / stdout 上的 JSONL 驱动（pi 的 --mode rpc，协议见 gopi/rpc 包）。
// 这里只做接线：选一开始的会话（和打印模式一样：新建、-c 继续、-no-session 只在内存里），
// 实现 rpc.Host（新建 / 打开会话、列出模型和会话、自动压缩 / 重试的开关），然后交给 rpc.Run。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"

	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/rpc"
	"gopi/session"
)

// rpcMode 对应 pi main.ts 里 mode === "rpc" 的分支（runRpcMode(runtime)）。
func rpcMode(ctx context.Context, c options, store *config.Store) int {
	// pi 的 takeOverStdout：stdout 只能放协议记录。把真正的 stdout 留给 rpc.Run，
	// 其余代码里万一有人往 os.Stdout 写东西，也只会落到 stderr，不会弄坏协议流。
	out := os.Stdout
	os.Stdout = os.Stderr

	host := &rpcHost{c: c, store: store}
	if persistSessions(c) {
		dir, err := sessionDir(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gopi:", err)
			return 1
		}
		host.dir = dir
	}
	sm, err := printSession(c) // 和打印模式一样：-no-session 只在内存里，-c 继续最近的一个，否则新建
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	runner, err := host.runner(sm)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}

	// 审批：-yes 全部放行；否则和 Web 一样看设置里的审批模式（Turbo 全部放行），每次工具调用时现读。
	needs := func(toolName string) bool {
		if host.ApprovalMode() == config.ApprovalModeTurbo {
			return false
		}
		return coding.NeedsApproval(toolName)
	}
	if err := rpc.Run(ctx, rpc.Options{In: os.Stdin, Out: out, Runner: runner, Host: host, NeedsApproval: needs}); err != nil {
		fmt.Fprintln(os.Stderr, "gopi: rpc:", err)
		return 1
	}
	return 0
}

// rpcHost 实现 rpc.Host。dir 为空表示不保存会话（-no-session 或演示模式）。
type rpcHost struct {
	c     options
	store *config.Store
	dir   string

	mu           sync.Mutex
	demoApproval string // 演示模式的审批模式只在内存里改，不写设置文件
}

var _ rpc.Host = (*rpcHost)(nil)

// runner 用会话管理器 sm 组装一个会话（和 Web 模式的 fileStore 一样：newSession + runnerFor）。
func (h *rpcHost) runner(sm *session.Manager) (protocol.Runner, error) {
	s, err := newSession(h.c, h.store, sm)
	if err != nil {
		return nil, err
	}
	return runnerFor(h.c, h.store, s, sm), nil
}

func (h *rpcHost) NewSession() (protocol.Runner, error) {
	if h.dir == "" {
		return h.runner(session.InMemory(h.c.cwd))
	}
	sm, err := session.Create(h.c.cwd, h.dir)
	if err != nil {
		return nil, err
	}
	return h.runner(sm)
}

func (h *rpcHost) SwitchSession(path string) (protocol.Runner, error) {
	if h.dir == "" {
		return nil, errors.New("sessions are not saved in this run (-no-session or -demo), so there is nothing to switch to")
	}
	sm, err := session.Open(path)
	if err != nil {
		return nil, err
	}
	return h.runner(sm)
}

func (h *rpcHost) ListSessions(ctx context.Context) ([]rpc.SessionSummary, error) {
	if h.dir == "" {
		return nil, nil
	}
	infos, err := session.ListIndexed(ctx, h.dir, h.c.cwd, nil)
	if err != nil {
		return nil, err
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
	for _, p := range h.store.Public().Providers {
		for _, m := range p.Models {
			out = append(out, rpc.ModelInfo{
				Provider: p.ID, ProviderName: p.Name, API: p.API, ID: m.ID, Name: m.Name, Reasoning: m.Reasoning,
				Input: m.InputTypes(), ContextWindow: m.ContextWindow, MaxTokens: m.MaxTokens, HasAPIKey: p.HasAPIKey,
			})
		}
	}
	return out
}

// ThinkingLevels：支持思考的模型可以选全部强度，其余只有 off（和设置里 Resolve 的处理一致）。
func (h *rpcHost) ThinkingLevels(provider, model string) []string {
	reasoning := false
	if h.c.demo {
		reasoning = demoModel.Reasoning
	} else {
		i := slices.IndexFunc(h.AvailableModels(), func(m rpc.ModelInfo) bool { return m.Provider == provider && m.ID == model })
		reasoning = i >= 0 && h.AvailableModels()[i].Reasoning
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

// SetAutoCompaction / SetAutoRetry：真实模型的会话每次运行前都从设置文件读这两个开关（settingsRunner.resolve），
// 所以写进设置（pi 也写进 settings.json）；演示模式不读设置，直接改这个会话。
func (h *rpcHost) SetAutoCompaction(r protocol.Runner, on bool) error {
	if h.c.demo {
		return demoToggle(r, func(s *coding.AgentSession) { s.SetAutoCompactionEnabled(on) })
	}
	return h.store.SetDefaults(config.DefaultsUpdate{AutoCompaction: &on})
}

func (h *rpcHost) SetAutoRetry(r protocol.Runner, on bool) error {
	if h.c.demo {
		return demoToggle(r, func(s *coding.AgentSession) { s.SetAutoRetryEnabled(on) })
	}
	return h.store.SetDefaults(config.DefaultsUpdate{AutoRetry: &on})
}

// ApprovalMode 是现在生效的审批模式：-yes 等于 turbo；演示模式看内存里的值；否则读设置文件（和 Web 共用）。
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
	return h.store.ApprovalMode()
}

// SetApprovalMode 写进 settings.json 的 approvalMode（Web 设置页的同一个开关）；演示模式只改内存。
func (h *rpcHost) SetApprovalMode(mode string) error {
	if h.c.demo {
		h.mu.Lock()
		h.demoApproval = mode
		h.mu.Unlock()
		return nil
	}
	return h.store.SetDefaults(config.DefaultsUpdate{ApprovalMode: &mode})
}

// 设置命令（rpc.SettingsHost，桌面端的设置页用）：直接转给 *config.Store，
// key 永远不回传（Store.Public 只给 hasApiKey / apiKeyHint）。
var _ rpc.SettingsHost = (*rpcHost)(nil)

func (h *rpcHost) Settings() config.Public                   { return h.store.Public() }
func (h *rpcHost) SetDefaults(u config.DefaultsUpdate) error { return h.store.SetDefaults(u) }
func (h *rpcHost) PutProvider(id string, u config.ProviderUpdate) error {
	return h.store.PutProvider(id, u)
}
func (h *rpcHost) DeleteProvider(id string) error { return h.store.DeleteProvider(id) }

// DiscoverModels 见 settings.go 的 discoverModels（GET /v1/models 或 /models）。
func (h *rpcHost) DiscoverModels(ctx context.Context, req rpc.DiscoverRequest) ([]config.Model, error) {
	return discoverModels(h.store)(ctx, req)
}

// SystemPrompts 见 sysprompts.go：每次现扫 system-prompts 目录。
func (h *rpcHost) SystemPrompts() any { return listSystemPrompts(h.c, h.store) }

func demoToggle(r protocol.Runner, set func(*coding.AgentSession)) error {
	s, ok := r.(*coding.AgentSession)
	if !ok {
		return errors.New("unexpected runner in demo mode")
	}
	set(s)
	return nil
}
