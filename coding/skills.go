package coding

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopi/internal/storage"
)

const (
	maxSkillNameLength        = 64
	maxSkillDescriptionLength = 1024
)

type Skill struct {
	Name                   string `json:"name"`
	Description            string `json:"description"`
	FilePath               string `json:"filePath"`
	BaseDir                string `json:"baseDir"`
	DisableModelInvocation bool   `json:"disableModelInvocation,omitempty"`
}

type Diagnostic struct {
	Message string `json:"message"`
	Path    string `json:"path"`
}

func SkillDirs(cwd, agentDir string) []string {
	dirs := []string{filepath.Join(cwd, ".gopi", "skills")}
	dirs = append(dirs, ancestorAgentsSkillDirs(cwd)...)
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, "skills"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		if storage.Portable {
			user := filepath.Join(home, ".agents", "skills")
			filtered := dirs[:0]
			for _, dir := range dirs {
				if !strings.EqualFold(filepath.Clean(dir), user) {
					filtered = append(filtered, dir)
				}
			}
			return filtered
		}
		user := filepath.Join(home, ".agents", "skills")
		if !slicesContainsPath(dirs, user) {
			dirs = append(dirs, user)
		}
	}
	return dirs
}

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

func LoadSkills(dirs []string) ([]Skill, []Diagnostic) {
	var skills []Skill
	var diags []Diagnostic
	byName := map[string]Skill{}
	seenFiles := map[string]bool{}
	for _, dir := range dirs {
		found, d := loadSkillsFromDir(dir, true, map[string]bool{})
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

func loadSkillsFromDir(dir string, includeRootFiles bool, seen map[string]bool) ([]Skill, []Diagnostic) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || seen[real] {
		return nil, nil
	}
	seen[real] = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	ignore := loadIgnoreRules(dir)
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
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if ignore.ignored(p, st.IsDir()) {
			continue
		}
		if st.IsDir() {
			sub, d := loadSkillsFromDir(p, false, seen)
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

func loadSkillFromFile(path string) (*Skill, []Diagnostic) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, []Diagnostic{{Message: err.Error(), Path: path}}
	}
	declared := filepath.Base(path) == "SKILL.md"
	fm, _ := parseFrontmatter(string(raw))
	description := strings.TrimSpace(frontmatterString(fm, "description"))
	if !declared && description == "" {
		return nil, nil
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

var skillIgnoreFileNames = []string{".gitignore", ".ignore", ".fdignore"}

type skillIgnore struct {
	dir      string
	patterns []string
}

func loadIgnoreRules(dir string) skillIgnore {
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
