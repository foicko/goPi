package coding

// 对应 pi 的 packages/coding-agent/src/core/system-prompt.ts：
//
//	SystemPromptOptions        ← BuildSystemPromptOptions（goPi 用到的字段）
//	BuildSystemPrompt          ← buildSystemPrompt
//	buildSystemPromptSections  ← buildSystemPromptSections
//	buildRules                 ← buildRules
//	renderProjectContext       ← renderProjectContext（AGENTS.md，阶段 5 用）
//	skillReadTool              ← buildSystemPromptSections 里选 skillFileReadTool 的那几行
//
// pi 的 system prompt 由几个"段"组成，除了开头的 preamble，每段都包在同名的标签里：
//
//	You are a coding assistant ...            ← preamble
//	<tools>  - read: Read file contents ...   ← 每个工具一行（工具自己提供的 snippet）
//	<rules>  - Use bash for file operations…  ← 通用规则 + 每个工具的使用准则
//	<project_context> AGENTS.md 的内容 …       ← 阶段 5
//	<skills> 可用技能的名字、说明、位置          ← skills.go 的 FormatSkillsForPrompt
//	<cwd>    C:/Users/.../project             ← 工作目录（统一成正斜杠）
//
// 分段加标签的好处：之后某一段变了（例如换了工作目录），可以只发这一段的更新，模型也知道它替换的是哪一段。
// pi 还有一个 <docs> 段指向 pi 自己的文档，goPi 没有对应的文档，所以没有移植。

import (
	"slices"
	"strings"
)

// ContextFile 是一个项目说明文件（AGENTS.md 之类）的路径和内容。
type ContextFile struct {
	Path    string
	Content string
}

// SystemPromptOptions 是 BuildSystemPrompt 的输入。
type SystemPromptOptions struct {
	// Preamble 不为空时替换默认的开场白，但仍保留 <tools> 和 <rules> 段（用于 system-prompts/*.md 的 preamble 模式）。
	Preamble string
	// CustomPrompt 不为空时替换默认的 preamble，并且不再生成 tools / rules 段（和 pi 相同）。
	CustomPrompt string
	// SelectedTools 是启用的工具名，按这个顺序列出。nil 时默认 read、bash、edit、write。
	SelectedTools []string
	// ToolSnippets 是每个工具在 <tools> 里的一行说明；没有 snippet 的工具不列出。
	ToolSnippets map[string]string
	// ToolGuidelines 是每个工具贡献的规则。
	ToolGuidelines map[string][]string
	// PromptGuidelines 是额外的规则，放在工具规则之后。
	PromptGuidelines []string
	// SessionMessageLookup 在会话原文读取工具可用时启用内置回查规则。
	SessionMessageLookup bool
	// AppendSystemPrompt 是用户配置里追加的文字，放在 <addendum> 里。
	AppendSystemPrompt string
	// ContextFiles 是加载到的 AGENTS.md 等文件。
	ContextFiles []ContextFile
	// Skills 是加载到的技能，列在 <skills> 段里。
	Skills []Skill
	// Cwd 是工作目录。
	Cwd string
}

// preamble 是默认的开场白。pi 原文是 "running inside pi"，这里换成 goPi。
const preamble = "You are a coding assistant running inside goPi, a coding agent harness. Help users inspect files, run commands, and modify code."

const sessionMessageLookupInstructions = `In a compaction summary, [msg:ID] points to an original message still stored in this session, including tool logs.
When the user asks to verify an exact value, quote, or error detail and the summary lacks sufficient evidence, call read_session_message with the relevant ID before answering. This read-only tool opens the saved record without rerunning commands or changing files.
If an earlier answer said a detail was unavailable or a log was truncated, check the cited original before repeating that claim. The original may still contain material left out of the summary. If the lookup fails or the original lacks the detail, say what you could not verify.`

// section 是 system prompt 的一段。用切片而不是 map 保存，因为段的顺序有意义（Go 的 map 没有顺序）。
type section struct {
	name    string
	content string
}

// BuildSystemPrompt 生成完整的 system prompt：preamble 在前，其余各段包上标签，段与段之间空一行。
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
	sections = append(sections, section{"cwd", strings.ReplaceAll(o.Cwd, `\`, "/")})
	return sections
}

// buildRules 生成 <rules> 段：先是和 shell 有关的规则，然后是每个工具的准则、额外准则，最后两条通用规则。
// 重复的规则只保留第一次出现的。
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
	// 没有专门的 grep / find / ls 工具时，告诉模型用 shell 做这些事。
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

// skillReadTool 选读技能文件用的工具（pi 的 skillFileReadTool）：有 read 用 read，否则 bash。都没有时不列技能，
// 模型读不了文件，列了也没用。和 pi 的一处不同：只有 PowerShell 时 pi 不列技能（它只认 read 和 bash），
// goPi 照样列出，提示语不点名工具（""）。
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

// renderProjectContext 把 AGENTS.md 等文件包进 <project_instructions> 标签。
func renderProjectContext(files []ContextFile) string {
	parts := []string{"Project-specific instructions and guidelines:"}
	for _, f := range files {
		parts = append(parts, `<project_instructions path="`+f.Path+`">`+"\n"+f.Content+"\n</project_instructions>")
	}
	return strings.Join(parts, "\n\n")
}
