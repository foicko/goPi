package coding

import (
	"fmt"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/protocol"
	"gopi/tools"
	"gopi/tools/env"
	"gopi/tools/shell"
)

type Options struct {
	Model    ai.Model
	Provider ai.Provider
	Env      env.Env
	Cwd      string
	Shell    *shell.Shell

	ThinkingLevel ai.ThinkingLevel
	MaxTokens     int
	SessionID     string
	ToolExecution agent.ToolExecutionMode
	Messages      []ai.Message
	Tools         []string

	Preamble           string
	SystemPrompt       string
	AppendSystemPrompt string
	ContextFiles       []ContextFile
	Skills             []Skill
	PromptTemplates    []PromptTemplate
	LoadResources      func() Resources
}

type Resources struct {
	ContextFiles       []ContextFile
	Skills             []Skill
	PromptTemplates    []PromptTemplate
	Preamble           string
	SystemPrompt       string
	AppendSystemPrompt string
	SystemPromptFiles  []string
	Diagnostics        []Diagnostic
}

type ResourceOptions struct {
	ContextFiles       bool
	SystemPrompt       string
	AppendSystemPrompt []string
	SystemPromptPreset string
}

func LoadResources(cwd, agentDir string, o ResourceOptions) Resources {
	r := LoadPromptResources(cwd, agentDir, o)
	var d []Diagnostic
	if o.ContextFiles {
		r.ContextFiles = LoadProjectContextFiles(cwd, agentDir)
	}
	r.Skills, d = LoadSkills(SkillDirs(cwd, agentDir))
	r.Diagnostics = append(r.Diagnostics, d...)
	r.PromptTemplates, d = LoadPromptTemplates(PromptTemplateDirs(cwd, agentDir))
	r.Diagnostics = append(r.Diagnostics, d...)
	return r
}

// LoadPromptResources refreshes the active prompt without rescanning skills or templates.
func LoadPromptResources(cwd, agentDir string, o ResourceOptions) Resources {
	var r Resources
	var appends []string
	var d []Diagnostic
	r.SystemPrompt, appends, r.SystemPromptFiles, d = loadSystemPrompts(cwd, agentDir, o.SystemPrompt, o.AppendSystemPrompt)
	r.Diagnostics = append(r.Diagnostics, d...)
	if r.SystemPrompt == "" {
		presets, pd := LoadSystemPromptPresets(cwd, agentDir)
		r.Diagnostics = append(r.Diagnostics, pd...)
		presetID := strings.TrimSpace(o.SystemPromptPreset)
		if presetID == "" {
			presetID = "default"
		}
		if preset, ok := FindSystemPromptPreset(presets, presetID); ok && preset.Content != "" {
			r.SystemPromptFiles = append(r.SystemPromptFiles, preset.FilePath)
			switch preset.Mode {
			case "replace":
				r.SystemPrompt = preset.Content
			case "append":
				appends = append(appends, preset.Content)
			default:
				r.Preamble = preset.Content
			}
		}
	}
	r.AppendSystemPrompt = strings.Join(appends, "\n\n")
	return r
}

func New(o Options) (*agent.Agent, error) {
	a, _, err := newAgent(o, nil)
	return a, err
}

func newAgent(o Options, historyTool *agent.Tool) (*agent.Agent, SystemPromptOptions, error) {
	e := o.Env
	if e == nil {
		local, err := env.NewLocal(o.Cwd)
		if err != nil {
			return nil, SystemPromptOptions{}, err
		}
		e = local
	}
	var sh shell.Shell
	if o.Shell != nil {
		sh = *o.Shell
	} else {
		var err error
		if sh, err = shell.Default(); err != nil {
			return nil, SystemPromptOptions{}, fmt.Errorf("no shell for the bash tool: %w", err)
		}
	}
	if local, ok := e.(*env.Local); ok && local.Shell == nil {
		local.Shell = &sh
	}

	var a *agent.Agent
	currentModel := func() ai.Model {
		if a == nil {
			return o.Model
		}
		return a.Model()
	}
	toolList, err := tools.Select(tools.AllTools(e, sh, tools.ReadOptions{Model: currentModel}), o.Tools)
	if err != nil {
		return nil, SystemPromptOptions{}, err
	}
	prompts := tools.Prompts(sh)
	names := make([]string, len(toolList))
	snippets := map[string]string{}
	guidelines := map[string][]string{}
	for i, t := range toolList {
		names[i] = t.Name
		snippets[t.Name] = prompts[t.Name].Snippet
		guidelines[t.Name] = prompts[t.Name].Guidelines
	}
	if historyTool != nil {
		toolList = append(toolList, historyTool)
	}

	prompt := SystemPromptOptions{
		Preamble:             o.Preamble,
		CustomPrompt:         o.SystemPrompt,
		SelectedTools:        names,
		ToolSnippets:         snippets,
		ToolGuidelines:       guidelines,
		SessionMessageLookup: historyTool != nil,
		AppendSystemPrompt:   o.AppendSystemPrompt,
		ContextFiles:         o.ContextFiles,
		Skills:               o.Skills,
		Cwd:                  e.Cwd(),
	}

	a = agent.New(agent.Options{
		SystemPrompt:  BuildSystemPrompt(prompt),
		Model:         o.Model,
		ThinkingLevel: o.ThinkingLevel,
		Tools:         toolList,
		Messages:      o.Messages,
		Provider:      o.Provider,
		StreamOptions: ai.StreamOptions{MaxTokens: o.MaxTokens, SessionID: o.SessionID},
		ToolExecution: o.ToolExecution,
	})
	return a, prompt, nil
}

// Approval modes, as stored in settings and sent over RPC.
const (
	ApprovalDefault  = "default"
	ApprovalAutoEdit = "auto_edit"
	ApprovalTurbo    = "turbo"
)

// NeedsApproval reports whether the default mode asks before running a tool.
// Reading, searching, waiting on processes the agent started and asking the
// user never change anything on their own.
func NeedsApproval(toolName string) bool {
	switch toolName {
	case "read", "grep", "find", "ls", sessionMessageTool, tools.ProcessToolName, tools.AskUserToolName:
		return false
	}
	return true
}

// ApprovalPolicy returns which calls need approval in mode. auto_edit lets
// write and edit through only for files inside cwd; shell commands and paths
// outside the workspace still ask. Unknown modes behave like default.
func ApprovalPolicy(mode, cwd string) func(protocol.ApprovalRequest) bool {
	switch mode {
	case ApprovalTurbo:
		return func(protocol.ApprovalRequest) bool { return false }
	case ApprovalAutoEdit:
		return func(req protocol.ApprovalRequest) bool {
			if (req.ToolName == "write" || req.ToolName == "edit") && tools.EditsInsideWorkspace(cwd, req.Args) {
				return false
			}
			return NeedsApproval(req.ToolName)
		}
	}
	return func(req protocol.ApprovalRequest) bool { return NeedsApproval(req.ToolName) }
}
