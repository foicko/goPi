package coding

// 技能（Agent Skills）。对应 pi 的 packages/coding-agent/src/core/skills.ts：
//
//	Skill                  ← Skill
//	LoadSkills             ← loadSkills（加上 package-manager.ts 里决定去哪些目录找的部分）
//	loadSkillsFromDir      ← loadSkillsFromDirInternal
//	loadSkillFromFile      ← loadSkillFromFile
//	validateSkillName      ← validateName
//	FormatSkillsForPrompt  ← formatSkillsForPrompt
//	expandSkillCommand     ← agent-session.ts 的 _expandSkillCommand（/skill:名字 参数）
//
// 技能是一个目录，里面的 SKILL.md 用 frontmatter 写名字和说明，正文是具体做法。system prompt 里只列出
// 名字、说明和文件位置（<available_skills>），模型觉得用得上时自己用 read 读那个文件——这叫"渐进披露"：
// 几十个技能也只占几行上下文。用户也可以在消息开头写 /skill:名字，把整个技能直接塞进这条消息。
//
// goPi 找技能的目录（pi 的对应目录在括号里）：
//
//	<工作目录>/.gopi/skills                      （<cwd>/.pi/skills）
//	<工作目录及其上层，直到 git 仓库根>/.agents/skills （同 pi）
//	<用户配置目录>/gopi/skills                    （~/.pi/agent/skills）
//	~/.agents/skills                             （同 pi）
//
// 同名的技能先找到的算数（pi 记一条 collision 诊断）。pi 还有"项目是否可信"的设置（不可信的项目不加载
// 项目里的技能）、settings 里额外的技能路径和 --skill 参数，goPi 没有。

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	maxSkillNameLength        = 64
	maxSkillDescriptionLength = 1024
)

// Skill 是一个技能（pi 的 Skill）。
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	FilePath    string `json:"filePath"`
	BaseDir     string `json:"baseDir"`
	// DisableModelInvocation：不列进 system prompt，只能用 /skill:名字 调用（frontmatter 的 disable-model-invocation）。
	DisableModelInvocation bool `json:"disableModelInvocation,omitempty"`
}

// Diagnostic 是加载技能、模板时的一条警告（pi 的 ResourceDiagnostic）。
type Diagnostic struct {
	Message string `json:"message"`
	Path    string `json:"path"`
}

// SkillDirs 返回要找技能的目录，按优先级排列（见文件开头）。agentDir 为空时跳过用户配置目录那一项。
func SkillDirs(cwd, agentDir string) []string {
	dirs := []string{filepath.Join(cwd, ".gopi", "skills")}
	dirs = append(dirs, ancestorAgentsSkillDirs(cwd)...)
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, "skills"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		user := filepath.Join(home, ".agents", "skills")
		if !slicesContainsPath(dirs, user) {
			dirs = append(dirs, user)
		}
	}
	return dirs
}

// ancestorAgentsSkillDirs 对应 pi 的 collectAncestorAgentsSkillDirs：从工作目录往上每一层的 .agents/skills，
// 到 git 仓库根目录为止（不在仓库里时一直到根目录）。
func ancestorAgentsSkillDirs(cwd string) []string {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		dir = cwd
	}
	repoRoot := ""
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			repoRoot = d
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	var out []string
	for {
		out = append(out, filepath.Join(dir, ".agents", "skills"))
		if repoRoot != "" && dir == repoRoot {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return out
}

func slicesContainsPath(list []string, p string) bool {
	for _, x := range list {
		if strings.EqualFold(filepath.Clean(x), filepath.Clean(p)) {
			return true
		}
	}
	return false
}

// LoadSkills 从 dirs 里加载技能（pi 的 loadSkills）。同名的只留第一个，同一个文件（经过符号链接）只加载一次。
func LoadSkills(dirs []string) ([]Skill, []Diagnostic) {
	var skills []Skill
	var diags []Diagnostic
	byName := map[string]Skill{}
	seenFiles := map[string]bool{}
	for _, dir := range dirs {
		found, d := loadSkillsFromDir(dir, dir, true)
		diags = append(diags, d...)
		for _, s := range found {
			real, err := filepath.EvalSymlinks(s.FilePath)
			if err != nil {
				real = s.FilePath
			}
			if seenFiles[real] {
				continue
			}
			if existing, ok := byName[s.Name]; ok {
				diags = append(diags, Diagnostic{Message: fmt.Sprintf("name %q collision (using %s)", s.Name, existing.FilePath), Path: s.FilePath})
				continue
			}
			byName[s.Name] = s
			seenFiles[real] = true
			skills = append(skills, s)
		}
	}
	return skills, diags
}

// loadSkillsFromDir 对应 pi 的 loadSkillsFromDirInternal，规则：
//   - 目录里有 SKILL.md：它就是一个技能，不再往下找；
//   - 否则根目录下直接放的 .md 文件也算技能（includeRootFiles，只对最上层的目录）；
//   - 往子目录里继续找 SKILL.md，跳过以 . 开头的和 node_modules，遵守 .gitignore / .ignore / .fdignore。
func loadSkillsFromDir(dir, root string, includeRootFiles bool) ([]Skill, []Diagnostic) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	ignore := loadIgnoreRules(dir, root)
	for _, e := range entries {
		if e.Name() == "SKILL.md" {
			p := filepath.Join(dir, e.Name())
			if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() || ignore.ignored(p, false) {
				continue
			}
			s, diags := loadSkillFromFile(p)
			if s != nil {
				return []Skill{*s}, diags
			}
			return nil, diags
		}
	}
	var skills []Skill
	var diags []Diagnostic
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "node_modules" {
			continue
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p) // 跟随符号链接
		if err != nil {
			continue
		}
		if ignore.ignored(p, st.IsDir()) {
			continue
		}
		if st.IsDir() {
			sub, d := loadSkillsFromDir(p, root, false)
			skills = append(skills, sub...)
			diags = append(diags, d...)
			continue
		}
		if !includeRootFiles || !st.Mode().IsRegular() || !strings.HasSuffix(name, ".md") {
			continue
		}
		s, d := loadSkillFromFile(p)
		diags = append(diags, d...)
		if s != nil {
			skills = append(skills, *s)
		}
	}
	return skills, diags
}

// loadSkillFromFile 对应 pi 的 loadSkillFromFile：名字取 frontmatter 的 name，没有时用所在目录的名字；
// 说明必须有（没有说明的不算技能）。名字不合规只记警告，照样加载。
func loadSkillFromFile(path string) (*Skill, []Diagnostic) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, []Diagnostic{{Message: err.Error(), Path: path}}
	}
	declared := filepath.Base(path) == "SKILL.md"
	fm, _ := parseFrontmatter(string(raw))
	description := strings.TrimSpace(frontmatterString(fm, "description"))
	if !declared && description == "" {
		return nil, nil // 根目录下普通的 .md 文件，不是技能
	}
	var diags []Diagnostic
	if description == "" {
		diags = append(diags, Diagnostic{Message: "description is required", Path: path})
	} else if len(description) > maxSkillDescriptionLength {
		diags = append(diags, Diagnostic{Message: fmt.Sprintf("description exceeds %d characters (%d)", maxSkillDescriptionLength, len(description)), Path: path})
	}
	dir := filepath.Dir(path)
	name := frontmatterString(fm, "name")
	if name == "" {
		name = filepath.Base(dir)
	}
	for _, msg := range validateSkillName(name) {
		diags = append(diags, Diagnostic{Message: msg, Path: path})
	}
	if description == "" {
		return nil, diags
	}
	disable, _ := fm["disable-model-invocation"].(bool)
	return &Skill{Name: name, Description: description, FilePath: path, BaseDir: dir, DisableModelInvocation: disable}, diags
}

var skillNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// validateSkillName 对应 pi 的 validateName（Agent Skills 规范）。
func validateSkillName(name string) []string {
	var errs []string
	if len(name) > maxSkillNameLength {
		errs = append(errs, fmt.Sprintf("name exceeds %d characters (%d)", maxSkillNameLength, len(name)))
	}
	if !skillNamePattern.MatchString(name) {
		errs = append(errs, "name contains invalid characters (must be lowercase a-z, 0-9, hyphens only)")
	}
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		errs = append(errs, "name must not start or end with a hyphen")
	}
	if strings.Contains(name, "--") {
		errs = append(errs, "name must not contain consecutive hyphens")
	}
	return errs
}

// FormatSkillsForPrompt 对应 pi 的 formatSkillsForPrompt：system prompt 里 <skills> 段的内容（pi 原文）。
// readTool 是读技能文件用的工具："read"、"bash"，或者 ""（只能间接读到）。
// DisableModelInvocation 的技能不列出。没有可列的技能时返回空。
func FormatSkillsForPrompt(skills []Skill, readTool string) string {
	var visible []Skill
	for _, s := range skills {
		if !s.DisableModelInvocation {
			visible = append(visible, s)
		}
	}
	if len(visible) == 0 {
		return ""
	}
	hint := "Load a skill's file when the task matches its description."
	switch readTool {
	case "read":
		hint = "Use the read tool to load a skill's file when the task matches its description."
	case "bash":
		hint = "Use bash to load a skill's file when the task matches its description."
	}
	lines := []string{
		"The following skills provide specialized instructions for specific tasks.",
		hint,
		"Resolve relative paths against the skill's directory (parent of SKILL.md). Use absolute paths in tool calls.",
		"",
		"<available_skills>",
	}
	for _, s := range visible {
		lines = append(lines,
			"  <skill>",
			"    <name>"+escapeXML(s.Name)+"</name>",
			"    <description>"+escapeXML(s.Description)+"</description>",
			"    <location>"+escapeXML(s.FilePath)+"</location>",
			"  </skill>")
	}
	lines = append(lines, "</available_skills>")
	return strings.Join(lines, "\n")
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func escapeXML(s string) string { return xmlEscaper.Replace(s) }

// expandSkillCommand 对应 pi 的 _expandSkillCommand：消息以 /skill:名字 开头时，换成整个技能的内容
// （包在 <skill> 标签里），后面的参数接在下面。不认识的技能、读不了文件时原样返回。
func expandSkillCommand(text string, skills []Skill) string {
	if !strings.HasPrefix(text, "/skill:") {
		return text
	}
	name, args, _ := strings.Cut(text[len("/skill:"):], " ")
	args = strings.TrimSpace(args)
	for _, s := range skills {
		if s.Name != name {
			continue
		}
		raw, err := os.ReadFile(s.FilePath)
		if err != nil {
			return text
		}
		body := strings.TrimSpace(stripFrontmatter(string(raw)))
		block := fmt.Sprintf("<skill name=\"%s\" location=\"%s\">\nReferences are relative to %s.\n\n%s\n</skill>", s.Name, s.FilePath, s.BaseDir, body)
		if args != "" {
			return block + "\n\n" + args
		}
		return block
	}
	return text
}

// skillIgnoreFileNames 是技能目录里要遵守的忽略文件（pi 的 IGNORE_FILE_NAMES）。
var skillIgnoreFileNames = []string{".gitignore", ".ignore", ".fdignore"}

// skillIgnore 是一个目录里忽略文件的规则。pi 用 ignore 库，规则从技能根目录一路累积下来；goPi 简化成只看
// 当前目录自己的忽略文件，模式按名字或相对这个目录的路径用 filepath.Match 匹配，不支持 ! 和 **。
// 技能目录里很少有复杂的忽略规则，这足够把 node_modules、构建产物之类的挡在外面。
type skillIgnore struct {
	dir      string
	patterns []string
}

func loadIgnoreRules(dir, _ string) skillIgnore {
	ig := skillIgnore{dir: dir}
	for _, name := range skillIgnoreFileNames {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
				continue
			}
			ig.patterns = append(ig.patterns, strings.Trim(line, "/"))
		}
	}
	return ig
}

func (ig skillIgnore) ignored(p string, _ bool) bool {
	rel, err := filepath.Rel(ig.dir, p)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, pat := range ig.patterns {
		if ok, _ := filepath.Match(pat, rel); ok {
			return true
		}
		if ok, _ := filepath.Match(pat, filepath.Base(p)); ok {
			return true
		}
	}
	return false
}
