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

var DefaultToolNames = []string{"read", "bash", "edit", "write", AskUserToolName}

var AllToolNames = []string{"read", "bash", "edit", "write", "grep", "find", "ls", ProcessToolName, AskUserToolName}

func AllTools(e env.Env, sh shell.Shell, ro ReadOptions) map[string]*agent.Tool {
	return map[string]*agent.Tool{
		"read":  NewReadToolWith(e, ro),
		"bash":  NewShellTool(e, sh),
		"edit":  NewEditTool(e),
		"write": NewWriteTool(e),
		"grep":  NewGrepTool(e),
		"find":  NewFindTool(e),
		"ls":    NewLsTool(e),

		ProcessToolName: NewProcessTool(),
		AskUserToolName: NewAskUserTool(),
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
	// Background commands come from the shell tool, so the two go together.
	if seen["bash"] && !seen[ProcessToolName] {
		out = append(out, all[ProcessToolName])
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
		ProcessToolName:   ProcessPrompt,
		AskUserToolName:   AskUserPrompt,
	}
}
