package coding

import (
	"runtime"
	"slices"
	"strings"
)

type ContextFile struct {
	Path    string
	Content string
}

type SystemPromptOptions struct {
	Preamble             string
	CustomPrompt         string
	SelectedTools        []string
	ToolSnippets         map[string]string
	ToolGuidelines       map[string][]string
	PromptGuidelines     []string
	SessionMessageLookup bool
	AppendSystemPrompt   string
	ContextFiles         []ContextFile
	Skills               []Skill
	Cwd                  string
}

const preamble = "You are a coding assistant running inside goPi, a coding agent harness. Help users inspect files, run commands, and modify code."

const sessionMessageLookupInstructions = `In a compaction summary, [msg:ID] points to an original message still stored in this session, including tool logs.
When the user asks to verify an exact value, quote, or error detail and the summary lacks sufficient evidence, call read_session_message with the relevant ID before answering. This read-only tool opens the saved record without rerunning commands or changing files.
If an earlier answer said a detail was unavailable or a log was truncated, check the cited original before repeating that claim. The original may still contain material left out of the summary. If the lookup fails or the original lacks the detail, say what you could not verify.`

const windowsShellInstructions = `On Windows, pass Windows paths (C:/... or C:\...) to native tools such as Edge, Node, and Python instead of Git Bash paths (/c/...) or <(...) process substitution. For headless browser --screenshot and --user-data-dir, always use absolute Windows paths. Use encoding="utf-8" for Python text files; if a module is missing or pip is blocked, prefer uv run --with <pkg>.`

type section struct {
	name    string
	content string
}

func BuildSystemPrompt(o SystemPromptOptions) string {
	var parts []string
	for _, s := range buildSystemPromptSections(o) {
		if s.name == "preamble" {
			parts = append(parts, s.content)
		} else {
			parts = append(parts, "<"+s.name+">\n"+s.content+"\n</"+s.name+">")
		}
	}
	return strings.Join(parts, "\n\n")
}

func buildSystemPromptSections(o SystemPromptOptions) []section {
	selected := o.SelectedTools
	if selected == nil {
		selected = []string{"read", "bash", "edit", "write"}
	}

	var sections []section
	if o.CustomPrompt != "" {
		sections = append(sections, section{"preamble", o.CustomPrompt})
	} else {
		intro := preamble
		if strings.TrimSpace(o.Preamble) != "" {
			intro = strings.TrimSpace(o.Preamble)
		}
		sections = append(sections, section{"preamble", intro})

		var lines []string
		for _, name := range selected {
			if snippet := o.ToolSnippets[name]; snippet != "" {
				lines = append(lines, "- "+name+": "+snippet)
			}
		}
		tools := "(none)"
		if len(lines) > 0 {
			tools = strings.Join(lines, "\n")
		}
		sections = append(sections,
			section{"tools", tools + "\n\nAdditional tools may be available."},
			section{"rules", buildRules(selected, o.ToolGuidelines, o.PromptGuidelines)},
		)
	}
	if o.AppendSystemPrompt != "" {
		sections = append(sections, section{"addendum", o.AppendSystemPrompt})
	}
	if len(o.ContextFiles) > 0 {
		sections = append(sections, section{"project_context", renderProjectContext(o.ContextFiles)})
	}
	if reader, ok := skillReadTool(selected); ok && len(o.Skills) > 0 {
		if text := FormatSkillsForPrompt(o.Skills, reader); text != "" {
			sections = append(sections, section{"skills", text})
		}
	}
	if o.SessionMessageLookup {
		sections = append(sections, section{"session_history", sessionMessageLookupInstructions})
	}
	if runtime.GOOS == "windows" && (slices.Contains(selected, "bash") || slices.Contains(selected, "powershell")) {
		sections = append(sections, section{"shell_env", windowsShellInstructions})
	}
	sections = append(sections, section{"cwd", strings.ReplaceAll(o.Cwd, `\`, "/")})
	return sections
}

func buildRules(selected []string, toolGuidelines map[string][]string, promptGuidelines []string) string {
	var rules []string
	seen := map[string]bool{}
	add := func(rule string) {
		r := strings.TrimSpace(rule)
		if r == "" || seen[r] {
			return
		}
		seen[r] = true
		rules = append(rules, r)
	}

	has := func(name string) bool { return slices.Contains(selected, name) }
	hasBash, hasPowerShell := has("bash"), has("powershell")
	if (hasBash || hasPowerShell) && !has("grep") && !has("find") && !has("ls") {
		switch {
		case hasBash && hasPowerShell:
			add("Use bash or PowerShell for file operations like listing, searching, and finding files")
		case hasPowerShell:
			add("Use PowerShell for file operations like listing, searching, and finding files")
		default:
			add("Use bash for file operations like ls, rg, find")
		}
	}
	for _, name := range selected {
		for _, r := range toolGuidelines[name] {
			add(r)
		}
	}
	for _, r := range promptGuidelines {
		add(r)
	}
	add("Be concise in your responses")
	add("Show file paths clearly when working with files")

	for i, r := range rules {
		rules[i] = "- " + r
	}
	return strings.Join(rules, "\n")
}

func skillReadTool(selected []string) (string, bool) {
	switch {
	case slices.Contains(selected, "read"):
		return "read", true
	case slices.Contains(selected, "bash"):
		return "bash", true
	case slices.Contains(selected, "powershell"):
		return "", true
	}
	return "", false
}

func renderProjectContext(files []ContextFile) string {
	parts := []string{"Project-specific instructions and guidelines:"}
	for _, f := range files {
		parts = append(parts, `<project_instructions path="`+f.Path+`">`+"\n"+f.Content+"\n</project_instructions>")
	}
	return strings.Join(parts, "\n\n")
}
