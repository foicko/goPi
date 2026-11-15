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
//	compaction/      ← compaction/        上下文压缩
package coding

import (
	"fmt"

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

	// AppendSystemPrompt 追加在 system prompt 的 <addendum> 段。
	AppendSystemPrompt string
	// ContextFiles 是项目说明文件（AGENTS.md 等，由 LoadProjectContextFiles 加载），放进 system prompt。
	ContextFiles     []ContextFile
	LoadContextFiles func() []ContextFile
}

// New 创建一个带四个编码工具的 agent.Agent。
func New(o Options) (*agent.Agent, error) {
	a, _, err := newAgent(o)
	return a, err
}

func newAgent(o Options) (*agent.Agent, SystemPromptOptions, error) {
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

	toolList := tools.CodingTools(e, sh)
	prompts := tools.Prompts(sh)
	names := make([]string, len(toolList))
	snippets := map[string]string{}
	guidelines := map[string][]string{}
	for i, t := range toolList {
		names[i] = t.Name
		snippets[t.Name] = prompts[t.Name].Snippet
		guidelines[t.Name] = prompts[t.Name].Guidelines
	}

	prompt := SystemPromptOptions{
		SelectedTools:      names,
		ToolSnippets:       snippets,
		ToolGuidelines:     guidelines,
		AppendSystemPrompt: o.AppendSystemPrompt,
		ContextFiles:       o.ContextFiles,
		Cwd:                e.Cwd(),
	}

	return agent.New(agent.Options{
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
	}), prompt, nil
}

// NeedsApproval 报告一个工具调用执行前要不要问用户：read 只读，不问；其余的（write、edit、bash、powershell）
// 会改文件或执行任意命令，要问。pi 本身没有审批（靠扩展实现），这是 goPi 的默认策略，CLI 和 Web 共用。
func NeedsApproval(toolName string) bool {
	return toolName != "read"
}
