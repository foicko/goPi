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
	"os"
	"path/filepath"
	"strings"
)

// projectConfigDir 是工作目录里放 goPi 配置的目录名（pi 的 CONFIG_DIR_NAME ".pi"）。技能、提示词模板也在这里。
const projectConfigDir = ".gopi"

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
