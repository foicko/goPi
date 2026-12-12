package tools

import (
	"fmt"
	"strings"

	"gopi/agent"
	"gopi/tools/env"
	"gopi/tools/shell"
)

type PromptContribution struct {
	Snippet    string
	Guidelines []string
}

func CodingTools(e env.Env, sh shell.Shell) []*agent.Tool {
	return []*agent.Tool{
		NewReadTool(e),
		NewShellTool(e, sh),
		NewEditTool(e),
		NewWriteTool(e),
	}
}

var DefaultToolNames = []string{"read", "bash", "edit", "write"}

var AllToolNames = []string{"read", "bash", "edit", "write", "grep", "find", "ls"}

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
