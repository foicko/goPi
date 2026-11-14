package coding

// 加载项目说明文件（AGENTS.md 等）。对应 pi 的 packages/coding-agent/src/core/resource-loader.ts：
//
//	loadContextFileFromDir   ← loadContextFileFromDir
//	LoadProjectContextFiles  ← loadProjectContextFiles
//
// pi 的 resource-loader 还加载技能（skills）、提示词模板、主题、扩展，goPi 只移植说明文件这一块。
// pi 还处理 git worktree 的情况（嵌套的 worktree 里有自己的 AGENTS.md 时，不再加载主仓库那份，免得重复），
// goPi 暂不处理。

import (
	"bytes"
	"os"
	"path/filepath"
)

// contextFileNames 是每个目录里依次找的文件名，找到第一个就停（pi 的 candidates）。
// AGENTS.override.md 让人在本地覆盖仓库里提交的 AGENTS.md；CLAUDE.md 兼容 Claude Code 的约定。
var contextFileNames = []string{"AGENTS.override.md", "AGENTS.md", "AGENTS.MD", "CLAUDE.md", "CLAUDE.MD"}

// utf8BOM 是 Windows 上的编辑器常在 UTF-8 文件开头加的三个字节，放进 prompt 里没有意义。
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// loadContextFileFromDir 在一个目录里找说明文件（pi 的 loadContextFileFromDir）。去掉 UTF-8 BOM。
func loadContextFileFromDir(dir string) (ContextFile, bool) {
	for _, name := range contextFileNames {
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue // pi 打印一条警告后继续找下一个
		}
		return ContextFile{Path: p, Content: string(bytes.TrimPrefix(data, utf8BOM))}, true
	}
	return ContextFile{}, false
}

// LoadProjectContextFiles 收集要放进 system prompt 的说明文件（pi 的 loadProjectContextFiles）：
//
//  1. 全局的一份：agentDir 里的（goPi 是 <用户配置目录>/gopi/AGENTS.md），对所有项目都有效；
//  2. 从工作目录一直往上走到根目录，每一层找一份。越靠近根的越先出现，越靠近工作目录的越靠后：
//     后面的说明更具体，模型读到后面的会以它为准。
//
// 同一个文件只出现一次（工作目录就在 agentDir 里时）。agentDir 为空时跳过第 1 步。
func LoadProjectContextFiles(cwd, agentDir string) []ContextFile {
	var files []ContextFile
	seen := map[string]bool{}
	if agentDir != "" {
		if f, ok := loadContextFileFromDir(agentDir); ok {
			files = append(files, f)
			seen[f.Path] = true
		}
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		dir = cwd
	}
	var ancestors []ContextFile
	for {
		if f, ok := loadContextFileFromDir(dir); ok && !seen[f.Path] {
			ancestors = append([]ContextFile{f}, ancestors...) // 往前插：根目录的在最前面
			seen[f.Path] = true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return append(files, ancestors...)
}
