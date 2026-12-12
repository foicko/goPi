package coding

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const projectConfigDir = ".gopi"

const systemPromptsDirName = "system-prompts"

type SystemPromptPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	Content     string `json:"content"`
	FilePath    string `json:"filePath"`
	Source      string `json:"source"`
}

func SystemPromptPresetDirs(cwd, agentDir string) []string {
	dirs := []string{
		filepath.Join(cwd, systemPromptsDirName),
		filepath.Join(cwd, projectConfigDir, systemPromptsDirName),
	}
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, systemPromptsDirName))
	}
	return dirs
}

func LoadSystemPromptPresets(cwd, agentDir string) ([]SystemPromptPreset, []Diagnostic) {
	type dirSpec struct {
		path   string
		source string
	}
	specs := []dirSpec{
		{filepath.Join(cwd, systemPromptsDirName), "project"},
		{filepath.Join(cwd, projectConfigDir, systemPromptsDirName), "project"},
	}
	if agentDir != "" {
		specs = append(specs, dirSpec{filepath.Join(agentDir, systemPromptsDirName), "global"})
	}

	var out []SystemPromptPreset
	var diags []Diagnostic
	seen := map[string]string{}
	for _, spec := range specs {
		entries, err := os.ReadDir(spec.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			p := filepath.Join(spec.path, e.Name())
			st, err := os.Stat(p)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			preset, err := loadSystemPromptPresetFile(p, spec.source)
			if err != nil {
				diags = append(diags, Diagnostic{Message: err.Error(), Path: p})
				continue
			}
			if first, ok := seen[preset.ID]; ok {
				diags = append(diags, Diagnostic{Message: "system prompt \"" + preset.ID + "\" collision (using " + first + ")", Path: p})
				continue
			}
			seen[preset.ID] = preset.FilePath
			out = append(out, preset)
		}
	}
	slices.SortFunc(out, func(a, b SystemPromptPreset) int {
		if a.ID == "default" && b.ID != "default" {
			return -1
		}
		if b.ID == "default" && a.ID != "default" {
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, diags
}

func FindSystemPromptPreset(presets []SystemPromptPreset, id string) (SystemPromptPreset, bool) {
	for _, p := range presets {
		if p.ID == id {
			return p, true
		}
	}
	return SystemPromptPreset{}, false
}

func loadSystemPromptPresetFile(path, source string) (SystemPromptPreset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return SystemPromptPreset{}, err
	}
	abs := path
	if a, err := filepath.Abs(path); err == nil {
		abs = a
	}
	text := string(bytes.TrimPrefix(raw, utf8BOM))
	fm, body := parseFrontmatter(text)
	id := strings.TrimSuffix(filepath.Base(path), ".md")
	name := strings.TrimSpace(frontmatterString(fm, "name"))
	if name == "" {
		name = id
	}
	desc := strings.TrimSpace(frontmatterString(fm, "description"))
	if desc == "" {
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			r := []rune(line)
			if len(r) > 80 {
				desc = string(r[:80]) + "..."
			} else {
				desc = line
			}
			break
		}
	}
	mode := strings.ToLower(strings.TrimSpace(frontmatterString(fm, "mode")))
	switch mode {
	case "replace", "append":
	default:
		mode = "preamble"
	}
	return SystemPromptPreset{
		ID:          id,
		Name:        name,
		Description: desc,
		Mode:        mode,
		Content:     strings.TrimSpace(body),
		FilePath:    abs,
		Source:      source,
	}, nil
}

func ResolvePromptInput(input string) (string, error) {
	if input == "" {
		return "", nil
	}
	st, err := os.Stat(input)
	if err != nil || st.IsDir() {
		return input, nil
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return input, err
	}
	return string(bytes.TrimPrefix(data, utf8BOM)), nil
}

func discoverSystemPromptFile(cwd, agentDir string) string {
	return discoverPromptFile(cwd, agentDir, "SYSTEM.md")
}

func discoverAppendSystemPromptFile(cwd, agentDir string) string {
	return discoverPromptFile(cwd, agentDir, "APPEND_SYSTEM.md")
}

func discoverPromptFile(cwd, agentDir, name string) string {
	dirs := []string{filepath.Join(cwd, projectConfigDir)}
	if agentDir != "" {
		dirs = append(dirs, agentDir)
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	return ""
}

func loadSystemPrompts(cwd, agentDir, systemPrompt string, appendPrompts []string) (custom string, appends []string, files []string, diags []Diagnostic) {
	resolve := func(input string) string {
		text, err := ResolvePromptInput(input)
		if err != nil {
			diags = append(diags, Diagnostic{Message: err.Error(), Path: input})
		} else if text != input {
			files = append(files, input)
		}
		return text
	}

	if systemPrompt == "" {
		systemPrompt = discoverSystemPromptFile(cwd, agentDir)
	}
	custom = resolve(systemPrompt)

	if len(appendPrompts) == 0 {
		if p := discoverAppendSystemPromptFile(cwd, agentDir); p != "" {
			appendPrompts = []string{p}
		}
	}
	for _, input := range appendPrompts {
		if text := resolve(input); strings.TrimSpace(text) != "" {
			appends = append(appends, text)
		}
	}
	return custom, appends, files, diags
}
