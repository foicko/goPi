package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/index.ts：把编码工具组装在一起。
//
//	CodingTools        ← createCodingTools（pi 默认是 read、bash、edit、write 四个；grep / find / ls 是可选的，goPi 没有）
//	PromptContribution ← 各工具的 xxxToolSystemPromptContribution（promptSnippet + promptGuidelines）

import (
	"gopi/agent"
	"gopi/tools/env"
	"gopi/tools/shell"
)

// PromptContribution 是一个工具写进 system prompt 的内容：工具清单里的一行说明，以及使用准则。
// 准则放在 system prompt 的 Guidelines 部分，例如"用 read 看文件，不要用 cat"。
type PromptContribution struct {
	Snippet    string
	Guidelines []string
}

// CodingTools 返回四个编码工具：read、bash（或 powershell）、edit、write，顺序和 pi 相同。
// 所有文件和命令都通过 e；sh 是执行命令用的 shell（见 shell.Default）。
func CodingTools(e env.Env, sh shell.Shell) []*agent.Tool {
	return []*agent.Tool{
		NewReadTool(e),
		NewShellTool(e, sh),
		NewEditTool(e),
		NewWriteTool(e),
	}
}

// Prompts 返回 CodingTools 里每个工具的 PromptContribution，键是工具名。
func Prompts(sh shell.Shell) map[string]PromptContribution {
	shellPrompt := BashPrompt
	if sh.Kind == shell.PowerShell {
		shellPrompt = PowerShellPrompt
	}
	return map[string]PromptContribution{
		"read":            ReadPrompt,
		ShellToolName(sh): shellPrompt,
		"edit":            EditPrompt,
		"write":           WritePrompt,
	}
}
