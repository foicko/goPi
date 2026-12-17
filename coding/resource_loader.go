package coding

import (
	"bytes"
	"os"
	"path/filepath"
)

var contextFileNames = []string{"AGENTS.override.md", "AGENTS.md", "AGENTS.MD", "CLAUDE.md", "CLAUDE.MD"}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

func loadContextFileFromDir(dir string) (ContextFile, bool) {
	for _, name := range contextFileNames {
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		return ContextFile{Path: p, Content: string(bytes.TrimPrefix(data, utf8BOM))}, true
	}
	return ContextFile{}, false
}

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
			ancestors = append([]ContextFile{f}, ancestors...)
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
