package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/index.ts：把编码工具组装在一起。
//
//	CodingTools        ← createCodingTools（pi 默认是 read、bash、edit、write 四个）
//	AllTools / Select  ← createAllTools 和 --tools 的选择：另外三个只读工具 grep、find、ls 默认不启用
//	PromptContribution ← 各工具的 xxxToolSystemPromptContribution（promptSnippet + promptGuidelines）

import (
	"fmt"
	"strings"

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

// DefaultToolNames 是不指定 -tools 时启用的工具（pi 的默认）。"bash" 指 shell 工具，PowerShell 时名字是 powershell。
var DefaultToolNames = []string{"read", "bash", "edit", "write"}

// AllToolNames 是全部可选的工具，按 pi 的 ToolName 顺序。
var AllToolNames = []string{"read", "bash", "edit", "write", "grep", "find", "ls"}

// AllTools 创建全部七个工具，键是 AllToolNames 里的名字（shell 工具的键总是 "bash"，工具自己的名字可能是 powershell）。
// read 用 ro 知道当前模型能不能看图。
func AllTools(e env.Env, sh shell.Shell, ro ReadOptions) map[string]*agent.Tool {
	return map[string]*agent.Tool{
		"read":  NewReadToolWith(e, ro),
		"bash":  NewShellTool(e, sh),
		"edit":  NewEditTool(e),
		"write": NewWriteTool(e),
		"grep":  NewGrepTool(e),
		"find":  NewFindTool(e),
		"ls":    NewLsTool(e),
	}
}

// Select 按名字挑工具（pi 的 --tools read,grep,...），保持 names 的顺序；names 为空时用 DefaultToolNames。
// "powershell" 和 "bash" 是同一个工具。不认识的名字报错，免得拼错了却悄悄少一个工具。
func Select(all map[string]*agent.Tool, names []string) ([]*agent.Tool, error) {
	if len(names) == 0 {
		names = DefaultToolNames
	}
	var out []*agent.Tool
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "powershell" {
			n = "bash"
		}
		if n == "" || seen[n] {
			continue
		}
		t, ok := all[n]
		if !ok {
			return nil, fmt.Errorf("unknown tool %q (available: %s)", n, strings.Join(AllToolNames, ", "))
		}
		seen[n] = true
		out = append(out, t)
	}
	return out, nil
}

// Prompts 返回每个工具的 PromptContribution，键是工具自己的名字（shell 工具是 bash 或 powershell）。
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
		"grep":            GrepPrompt,
		"find":            FindPrompt,
		"ls":              LsPrompt,
	}
}
