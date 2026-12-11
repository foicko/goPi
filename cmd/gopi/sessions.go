package main

// 会话存在哪里、怎么打开：把 gopi/session（文件格式）、gopi/coding（AgentSession）和 server.SessionStore 接起来。
//
// 对应 pi 的 main.ts 里选会话的部分（--continue、--no-session、--session-dir 这几个参数和
// SessionManager.create / continueRecent / inMemory 的选择）。Web 模式要同时管理很多会话，
// 所以多了一个 fileStore，它让 server 能列出、打开保存过的会话。

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/server"
	"gopi/session"
)

// sessionDir 返回会话文件放在哪里：-session-dir 指定的目录，或者 <用户配置目录>/gopi/sessions/--<工作目录>--。
func sessionDir(c options) (string, error) {
	if c.sessionDir != "" {
		return c.sessionDir, nil
	}
	root, err := session.DefaultRoot()
	if err != nil {
		return "", err
	}
	return session.DefaultDir(root, c.cwd), nil
}

// persistSessions 报告这次运行要不要把会话写进文件：-no-session 不写；演示模式默认不写
// （假模型的对话不该混进真正的会话列表），除非明确给了 -session-dir（测试"重启后恢复"时用）。
func persistSessions(c options) bool {
	if c.noSession {
		return false
	}
	return !c.demo || flagGiven("session-dir")
}

// flagGiven 报告命令行上有没有明确写出某个参数（flag.Visit 只访问写出来的参数）。
func flagGiven(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

// newSession 用会话管理器 sm 创建一个 AgentSession：模型、provider、工具、项目说明文件（AGENTS.md 等）、
// 技能和提示词模板，加上 sm 里保存的历史。这些资源在创建或显式重载（reload_context）时读取。
func newSession(c options, store *config.Store, sm *session.Manager) (*coding.AgentSession, error) {
	load := func() coding.Resources { return resources(c, store) }
	loaded := load()
	var toolExecution agent.ToolExecutionMode
	if c.sequentialTools {
		toolExecution = agent.ToolExecutionSequential
	}
	toolNames := toolList(c)
	if c.demo {
		s, err := coding.NewSession(coding.Options{Model: demoModel, Provider: demoProvider(), Cwd: c.cwd, ThinkingLevel: ai.ThinkingLow,
			ContextFiles: loaded.ContextFiles, Skills: loaded.Skills, PromptTemplates: loaded.PromptTemplates, LoadResources: load,
			Preamble: loaded.Preamble, SystemPrompt: loaded.SystemPrompt, AppendSystemPrompt: loaded.AppendSystemPrompt,
			EmitRequestSent: c.web, EmitResponseRaw: c.web, ToolExecution: toolExecution, Tools: toolNames}, sm, demoRetryPolicy)
		if err == nil {
			s.SetCompactionSettings(demoCompaction)
		}
		return s, err
	}
	// 起始的模型：会话文件里记的（恢复的会话），否则是默认模型。key 每次运行前才取（settingsRunner）。
	// 一个模型都没配置时 res 是零值，Run 会报 config.ErrNoModel。
	res, level, _ := store.Resolve(sessionChoice(store, sm))
	return coding.NewSession(coding.Options{
		Model:           modelFor(res),
		Provider:        settingsProvider(c.showRaw),
		Cwd:             c.cwd,
		ThinkingLevel:   level,
		ContextFiles:    loaded.ContextFiles,
		Skills:          loaded.Skills,
		PromptTemplates: loaded.PromptTemplates,
		LoadResources:   load,
		// 自定义 / 追加的 system prompt（-system-prompt、-append-system-prompt，或 system-prompts/*.md、SYSTEM.md、APPEND_SYSTEM.md）。
		Preamble:           loaded.Preamble,
		SystemPrompt:       loaded.SystemPrompt,
		AppendSystemPrompt: loaded.AppendSystemPrompt,
		// Web 界面的 Inspector 要看每次请求的请求体和原始响应；打印模式不需要（-raw 直接打印请求体）。
		EmitRequestSent: c.web,
		EmitResponseRaw: c.web,
		ToolExecution:   toolExecution,
		Tools:           toolNames,
		// MaxTokens 不在这里给：留空时 provider 用 Model.MaxTokens，这样改设置时只要换模型（见 settings.go）。
	}, sm, ai.DefaultRetryPolicy)
}

// toolList 把 -tools 的值拆成工具名；空表示默认的四个（tools.DefaultToolNames）。
func toolList(c options) []string {
	var names []string
	for _, n := range strings.Split(c.tools, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return names
}

// agentDir 是 <用户配置目录>/gopi（pi 的 ~/.pi/agent）：全局的 AGENTS.md、skills/、prompts/ 都在这里。
func agentDir() string {
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "gopi")
	}
	return ""
}

// resources 加载项目说明文件（全局的加上从工作目录往上每一层的；-no-context-files 时不加载，pi 的
// --no-context-files）、技能、提示词模板和自定义 / 追加的 system prompt。
func resources(c options, store *config.Store) coding.Resources {
	preset := ""
	if store != nil {
		preset = store.SystemPrompt()
	}
	return coding.LoadResources(c.cwd, agentDir(), coding.ResourceOptions{
		ContextFiles:       !c.noContextFiles,
		SystemPrompt:       c.systemPrompt,
		AppendSystemPrompt: c.appendPrompts,
		SystemPromptPreset: preset,
	})
}

// contextFiles 只加载项目说明文件（启动时打印、/api/info 显示用）。
func contextFiles(c options) []coding.ContextFile {
	if c.noContextFiles {
		return nil
	}
	return coding.LoadProjectContextFiles(c.cwd, agentDir())
}

// sessionChoice 返回会话一开始用的模型：会话文件里最后记下的模型和思考强度（pi 恢复会话时也这样做），
// 那个模型已经不在设置里时（被删掉了，或者是旧版本按接口地址记的服务商）用默认模型。
func sessionChoice(store *config.Store, sm *session.Manager) config.Choice {
	ctx := sm.BuildSessionContext()
	c := store.Default()
	if ctx.Model != nil {
		recorded := config.Choice{Provider: ctx.Model.Provider, Model: ctx.Model.ModelID, ThinkingLevel: c.ThinkingLevel}
		if store.Exists(recorded) {
			c = recorded
		}
	}
	if ctx.ThinkingLevel != "" && ctx.Model != nil {
		c.ThinkingLevel = ai.ThinkingLevel(ctx.ThinkingLevel)
	}
	return c
}

// runnerFor 把 AgentSession 包成交给 server / 打印模式的 Runner：真实模型每次运行前按这个会话选的模型读一次设置
// （settingsRunner），演示模式用固定的假模型，不看设置。
func runnerFor(c options, store *config.Store, s *coding.AgentSession, sm *session.Manager) protocol.Runner {
	if c.demo {
		return s
	}
	r := newSettingsRunner(s, store, sessionChoice(store, sm))
	r.loadPrompt = func(presetID string) (string, string, string) {
		res := coding.LoadResources(c.cwd, agentDir(), coding.ResourceOptions{
			ContextFiles:       false,
			SystemPrompt:       c.systemPrompt,
			AppendSystemPrompt: c.appendPrompts,
			SystemPromptPreset: presetID,
		})
		return res.Preamble, res.SystemPrompt, res.AppendSystemPrompt
	}
	return r
}

// fileStore 实现 server.SessionStore：会话是 dir 里的 JSONL 文件。
type fileStore struct {
	c     options
	store *config.Store
	dir   string
	cwd   string
}

var _ server.SessionStore = (*fileStore)(nil)

// Create 新建会话。文件要等第一条消息才创建（session.Manager 的约定），所以建了不说话的会话不会留下文件，
// 服务重启后也就不会出现在列表里。
func (f *fileStore) Create() (server.StoredSession, error) {
	sm, err := session.Create(f.cwd, f.dir)
	if err != nil {
		return server.StoredSession{}, err
	}
	s, err := newSession(f.c, f.store, sm)
	if err != nil {
		return server.StoredSession{}, err
	}
	now := time.Now()
	return server.StoredSession{ID: sm.ID(), Runner: runnerFor(f.c, f.store, s, sm), CreatedAt: now, UpdatedAt: now}, nil
}

// Open 按 id 找到会话文件并打开，历史交给 agent，也交给 server（放进 session_loaded 事件）。
func (f *fileStore) Open(id string) (server.StoredSession, error) {
	path := session.FindByID(f.dir, id)
	if path == "" {
		return server.StoredSession{}, server.ErrSessionNotFound
	}
	sm, err := session.Open(path)
	if err != nil {
		return server.StoredSession{}, err
	}
	s, err := newSession(f.c, f.store, sm)
	if err != nil {
		return server.StoredSession{}, err
	}
	info := sm.Info()
	return server.StoredSession{
		ID: id, Runner: runnerFor(f.c, f.store, s, sm), Title: info.Title(), Archived: info.Archived,
		CreatedAt: info.Created, UpdatedAt: info.Modified,
		History: sm.Transcript(),
	}, nil
}

// List 列出 dir 里属于这个工作目录的会话。
func (f *fileStore) List() ([]server.StoredInfo, error) {
	return f.ListNonresident(context.Background(), nil)
}

func (f *fileStore) ListNonresident(ctx context.Context, resident map[string]struct{}) ([]server.StoredInfo, error) {
	infos, err := session.ListIndexed(ctx, f.dir, f.cwd, resident)
	if err != nil {
		return nil, err
	}
	out := make([]server.StoredInfo, len(infos))
	for i, in := range infos {
		out[i] = server.StoredInfo{ID: in.ID, Title: in.Title(), Archived: in.Archived, CreatedAt: in.Created, UpdatedAt: in.Modified}
	}
	return out, nil
}

// Delete 删除磁盘上对应的会话文件（尚未落盘的空会话直接返回 nil）。
func (f *fileStore) Delete(id string) error {
	path := session.FindByID(f.dir, id)
	if path == "" {
		return nil
	}
	if err := session.Delete(path); err != nil {
		return err
	}
	session.RemoveListIndex(path)
	return nil
}
