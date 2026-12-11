// Package coding 把 agent、工具和 system prompt 组装成一个编码 agent。
// 对应 pi 的 packages/coding-agent/src/core 里组装的部分（sdk.ts 的 createAgentSession、agent-session.ts 的一小部分）
// 和 system-prompt.ts。
//
//	system_prompt.go ← system-prompt.ts  BuildSystemPrompt
//	coding.go        ← sdk.ts            New：选工具、拼 system prompt、创建 agent.Agent
//	agent_session.go ← agent-session.ts  AgentSession：消息写进会话文件、临时性错误自动重试
//
// CLI（cmd/gopi）和 Web 服务（server）都通过 NewSession 创建 agent，所以两边的行为完全一样。
//
//	resource_loader.go ← resource-loader.ts LoadProjectContextFiles：AGENTS.md 等说明文件
//	skills.go / prompt_templates.go / frontmatter.go ← skills.ts / prompt-templates.ts / utils/frontmatter.ts
//	agent_session_input.go  ← agent-session.ts 里处理用户输入的部分：展开 /skill: 和 /模板，缩放图片
//	agent_session_manage.go ← agent-session.ts 和 agent-session-runtime.ts 里管理会话的部分：名字、统计、fork、开关
//	compaction/      ← compaction/        上下文压缩
package coding

import (
	"fmt"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// Options 是创建编码 agent 的参数。
type Options struct {
	Model    ai.Model
	Provider ai.Provider // 一般是 ai.Registry（按 Model.API 分派到具体协议）
	// Env 是工具运行的环境；nil 时用 Cwd 创建 env.Local。
	Env env.Env
	// Cwd 是工作目录，只在 Env 为 nil 时使用；空表示当前目录。
	Cwd string
	// Shell 是 bash 工具用的 shell；nil 时用 shell.Default()（Git Bash 优先，找不到用 PowerShell）。
	Shell *shell.Shell

	ThinkingLevel   ai.ThinkingLevel
	MaxTokens       int
	EmitRequestSent bool
	EmitResponseRaw bool
	ToolExecution   agent.ToolExecutionMode
	Messages        []ai.Message // 已有的历史
	// Tools 是启用的工具名（pi 的 --tools），空表示默认的 read、bash、edit、write。见 tools.Select。
	Tools []string

	// Preamble 是从 system-prompts/*.md（mode: preamble）加载的开场白：替换默认开场白，但仍保留 <tools> 和 <rules>。
	Preamble string
	// SystemPrompt 是自定义的开场白（pi 的 --system-prompt / SYSTEM.md）：替换默认的开场白，
	// 并且不再生成 <tools> 和 <rules> 段。空表示用默认的。
	SystemPrompt string
	// AppendSystemPrompt 追加在 system prompt 的 <addendum> 段（pi 的 --append-system-prompt / APPEND_SYSTEM.md）。
	AppendSystemPrompt string
	// ContextFiles 是项目说明文件（AGENTS.md 等，由 LoadProjectContextFiles 加载），放进 system prompt。
	ContextFiles []ContextFile
	// Skills 是技能（LoadSkills），列在 system prompt 的 <skills> 段，也能用 /skill:名字 调用。
	Skills []Skill
	// PromptTemplates 是提示词模板（LoadPromptTemplates），消息以 /名字 开头时展开。
	PromptTemplates []PromptTemplate
	// LoadResources 重新读取上面这些（说明文件、技能、模板、自定义 / 追加 prompt）（pi 的 resourceLoader.reload），AgentSession.ReloadContextFiles 调用它；nil 表示不支持重新读取。
	LoadResources func() Resources
}

// Resources 是从磁盘读到的、和项目有关的资源（pi 的 ResourceLoader 管的那几样里 goPi 移植了的）。
type Resources struct {
	ContextFiles    []ContextFile
	Skills          []Skill
	PromptTemplates []PromptTemplate
	// Preamble / SystemPrompt / AppendSystemPrompt 是开场白、自定义和追加的 system prompt（见 system_prompt_files.go），
	// 追加的几段已经用空行连起来（pi 的 agent-session.ts 也是用空行 join）。
	Preamble           string
	SystemPrompt       string
	AppendSystemPrompt string
	// SystemPromptFiles 是读到的 SYSTEM.md / APPEND_SYSTEM.md 等文件（启动时打印）。
	SystemPromptFiles []string
	Diagnostics       []Diagnostic
}

// ResourceOptions 是 LoadResources 的选项。
type ResourceOptions struct {
	// ContextFiles 为 false 时不读说明文件（-no-context-files）。
	ContextFiles bool
	// SystemPrompt 是 -system-prompt 的值（文字或文件路径）；空时找 SYSTEM.md。
	SystemPrompt string
	// AppendSystemPrompt 是每个 -append-system-prompt 的值；空时找 APPEND_SYSTEM.md。
	AppendSystemPrompt []string
	// SystemPromptPreset 是设置里选中的 system-prompts/<id>.md 预设 ID；空时自动尝试 default.md。
	SystemPromptPreset string
}

// LoadResources 读取 cwd 的说明文件、技能、提示词模板和自定义 / 追加的 system prompt（pi 的 DefaultResourceLoader.reload）。
// agentDir 是 <用户配置目录>/gopi（空表示不读全局的）。每次调用都重新读文件，所以重载时改过的文件会生效。
func LoadResources(cwd, agentDir string, o ResourceOptions) Resources {
	var r Resources
	if o.ContextFiles {
		r.ContextFiles = LoadProjectContextFiles(cwd, agentDir)
	}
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
	r.Skills, d = LoadSkills(SkillDirs(cwd, agentDir))
	r.Diagnostics = append(r.Diagnostics, d...)
	r.PromptTemplates, d = LoadPromptTemplates(PromptTemplateDirs(cwd, agentDir))
	r.Diagnostics = append(r.Diagnostics, d...)
	return r
}

// New 创建一个编码 agent.Agent（默认四个编码工具，o.Tools 可以另选）。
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

	// read 要知道当前模型能不能看图。agent 在工具之后才创建，模型还会在运行前被换掉（settingsRunner），
	// 所以给它一个闭包，每次读图片时问 agent 现在的模型。
	var a *agent.Agent
	currentModel := func() ai.Model {
		if a == nil {
			return o.Model
		}
		return a.State().Model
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
		SystemPrompt:    BuildSystemPrompt(prompt),
		Model:           o.Model,
		ThinkingLevel:   o.ThinkingLevel,
		Tools:           toolList,
		Messages:        o.Messages,
		Provider:        o.Provider,
		StreamOptions:   ai.StreamOptions{MaxTokens: o.MaxTokens},
		EmitRequestSent: o.EmitRequestSent,
		EmitResponseRaw: o.EmitResponseRaw,
		ToolExecution:   o.ToolExecution,
	})
	return a, prompt, nil
}

// NeedsApproval 报告一个工具调用执行前要不要问用户：文件读取和会话原文读取不问；其余的（write、edit、
// bash、powershell）会改文件或执行任意命令，要问。pi 本身没有审批（靠扩展实现），这是 goPi 的默认策略，CLI 和 Web 共用。
func NeedsApproval(toolName string) bool {
	switch toolName {
	case "read", "grep", "find", "ls", sessionMessageTool:
		return false
	}
	return true
}
