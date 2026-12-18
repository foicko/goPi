package tools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EditsInsideWorkspace reports whether a write or edit call targets a file
// inside root. It resolves the path like the tools do and follows symlinks
// of the longest existing prefix, so a link that leaves root fails closed.
// Paths inside a .git directory are never treated as inside.
func EditsInsideWorkspace(root string, args json.RawMessage) bool {
	var p struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &p) != nil || strings.TrimSpace(p.Path) == "" || root == "" {
		return false
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	target := normalizePath(p.Path)
	if runtime.GOOS == "windows" {
		tail := strings.TrimPrefix(target, filepath.VolumeName(target))
		for _, part := range strings.Split(filepath.ToSlash(tail), "/") {
			if part != "." && part != ".." && (strings.TrimRight(part, " .") != part || strings.Contains(part, ":")) {
				return false
			}
		}
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	base, err := realPath(filepath.Clean(root))
	if err != nil {
		return false
	}
	real, err := realPath(filepath.Clean(target))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// realPath resolves symlinks in the longest existing prefix of p and keeps
// the missing tail, so new files can be checked before they exist.
func realPath(p string) (string, error) {
	var tail []string
	cur := p
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}
