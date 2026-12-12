package main

import (
	"os"
	"path/filepath"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/session"
)

func (h *rpcHost) initialSession() (protocol.Runner, error) {
	if h.c.continueLast && h.dir != "" {
		if path := session.FindMostRecent(h.dir, h.c.cwd); path != "" {
			return h.SwitchSession(path)
		}
	}
	return h.NewSession()
}

func sessionDir(c options) (string, error) {
	if c.noSession || (c.demo && c.sessionDir == "") {
		return "", nil
	}
	if c.sessionDir != "" {
		return c.sessionDir, nil
	}
	root, err := session.DefaultRoot()
	if err != nil {
		return "", err
	}
	return session.DefaultDir(root, c.cwd), nil
}

func (h *rpcHost) runner(sm *session.Manager) (protocol.Runner, error) {
	c := h.c
	dir := agentDir()
	resources := coding.ResourceOptions{
		ContextFiles:       !c.noContextFiles,
		SystemPrompt:       c.systemPrompt,
		AppendSystemPrompt: c.appendPrompts,
	}
	load := func() coding.Resources {
		opts := resources
		opts.SystemPromptPreset = h.Store.SystemPrompt()
		return coding.LoadResources(c.cwd, dir, opts)
	}
	loaded := load()
	opts := coding.Options{
		Cwd:                c.cwd,
		Tools:              toolList(c),
		LoadResources:      load,
		ContextFiles:       loaded.ContextFiles,
		Skills:             loaded.Skills,
		PromptTemplates:    loaded.PromptTemplates,
		Preamble:           loaded.Preamble,
		SystemPrompt:       loaded.SystemPrompt,
		AppendSystemPrompt: loaded.AppendSystemPrompt,
	}
	if c.sequentialTools {
		opts.ToolExecution = agent.ToolExecutionSequential
	}
	if c.demo {
		opts.Model, opts.Provider, opts.ThinkingLevel = demoModel, demoProvider(), ai.ThinkingLow
		s, err := coding.NewSession(opts, sm, demoRetryPolicy)
		if err == nil {
			s.SetCompactionSettings(demoCompaction)
		}
		return s, err
	}
	choice := sessionChoice(h.Store, sm)
	res, level, _ := h.Store.Resolve(choice)
	opts.Model, opts.Provider, opts.ThinkingLevel = modelFor(res), settingsProvider(c.showRaw), level
	s, err := coding.NewSession(opts, sm, ai.DefaultRetryPolicy)
	if err != nil {
		return nil, err
	}
	r := newSettingsRunner(s, h.Store, choice)
	r.loadPrompt = func(preset string) coding.Resources {
		opts := resources
		opts.SystemPromptPreset = preset
		return coding.LoadPromptResources(c.cwd, dir, opts)
	}
	return r, nil
}

func toolList(c options) []string {
	var names []string
	for _, n := range strings.Split(c.tools, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return names
}

func agentDir() string {
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "gopi")
	}
	return ""
}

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
