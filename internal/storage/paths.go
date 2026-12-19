// Package storage resolves goPi-owned files without changing the environment
// inherited by shells, compilers and other workspace tools.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
)

func Root() (string, error) {
	if Portable {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.Join(filepath.Dir(exe), "data"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gopi"), nil
}

// Local resolves CLI overrides relative to the portable root, not the workspace.
func Local(root, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if filepath.IsAbs(name) {
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return "", err
		}
		name = rel
	}
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("便携版数据路径必须位于 %s 内", root)
	}
	return filepath.Join(root, name), nil
}

func LogDir() (string, error) {
	if !Portable {
		return os.TempDir(), nil
	}
	root, err := Root()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "logs")
	return dir, os.MkdirAll(dir, 0700)
}
