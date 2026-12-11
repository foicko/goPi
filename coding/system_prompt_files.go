package coding

// 自定义 / 追加 system prompt 的来源。对应 pi 的 packages/coding-agent/src/core/resource-loader.ts：
//
//	ResolvePromptInput              ← resolvePromptInput（参数是文件路径就读文件，否则就是文字本身）
//	discoverSystemPromptFile        ← DefaultResourceLoader.discoverSystemPromptFile
//	discoverAppendSystemPromptFile  ← DefaultResourceLoader.discoverAppendSystemPromptFile
//	loadSystemPrompts               ← DefaultResourceLoader.reload 里算 systemPrompt / appendSystemPrompt 的那几行
//
// 两者都是 system prompt 本身的一部分（不是对话中途插进去的消息），从第一次请求起每次都在开头：
//   - 自定义（-system-prompt 或 SYSTEM.md）替换开场白，并且不再生成 <tools> / <rules> 段
//     （见 buildSystemPromptSections 的 CustomPrompt 分支）；
//   - 追加（-append-system-prompt，可以给多次；或 APPEND_SYSTEM.md）放进 <addendum> 段。
//
// 命令行给了就用命令行的，不再找文件（和 pi 一样）。文件先找 <cwd>/.gopi/，再找 <用户配置目录>/gopi/。
// 和 pi 的一处不同：pi 只在项目"受信任"时才读 <cwd>/.pi/ 里的文件（isProjectTrusted），goPi 没有信任机制
// （AGENTS.md 也是直接从工作目录读的），所以直接读。

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// projectConfigDir 是工作目录里放 goPi 配置的目录名（pi 的 CONFIG_DIR_NAME ".pi"）。技能、提示词模板也在这里。
const projectConfigDir = ".gopi"

// systemPromptsDirName 是存放多个系统提示词 MD 文件的独立文件夹名。
const systemPromptsDirName = "system-prompts"

// SystemPromptPreset 是 system-prompts/ 文件夹里的一个系统提示词 MD 文件。
type SystemPromptPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Mode 决定这个提示词如何参与拼装：
	//   - "preamble"（默认）：替换开场白，保留 <tools> 和 <rules>；
	//   - "replace"：完全替换开场白，不再生成 <tools> 和 <rules>（同 SYSTEM.md / -system-prompt）；
	//   - "append"：保留默认开场白与工具/规则，追加到 <addendum> 段。
	Mode     string `json:"mode"`
	Content  string `json:"content"`
	FilePath string `json:"filePath"`
	Source   string `json:"source"` // "project" 或 "global"
}

// SystemPromptPresetDirs 返回存放系统提示词 MD 文件的目录（优先级从高到低）：
//  1. <cwd>/system-prompts
//  2. <cwd>/.gopi/system-prompts
//  3. <用户配置目录>/gopi/system-prompts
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

// LoadSystemPromptPresets 从 system-prompts 目录加载所有顶层 .md 文件（不递归子目录）。
// 同 ID 以先找到的为准（项目目录优先于全局目录），返回结果把 default 排在最前，其余按 ID 排序。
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

// FindSystemPromptPreset 按 ID 查找系统提示词预设。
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

// ResolvePromptInput 对应 pi 的 resolvePromptInput：input 是一个存在的文件时返回文件内容（去掉 UTF-8 BOM），
// 否则 input 本身就是要用的文字。读文件失败时也当成文字（pi 打印警告后同样如此），并返回错误让调用方提示。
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

// discoverSystemPromptFile 找 SYSTEM.md（pi 的 discoverSystemPromptFile）：项目的优先，然后是全局的。
func discoverSystemPromptFile(cwd, agentDir string) string {
	return discoverPromptFile(cwd, agentDir, "SYSTEM.md")
}

// discoverAppendSystemPromptFile 找 APPEND_SYSTEM.md（pi 的 discoverAppendSystemPromptFile），顺序同上。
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

// loadSystemPrompts 算出自定义 prompt 和追加的几段（pi 的 reload 里对应的部分）：
// systemPrompt 为空时找 SYSTEM.md；appendPrompts 为空时找 APPEND_SYSTEM.md。
// 返回的 files 是读到的文件（启动时打印用；命令行上直接写的文字不算）。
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
