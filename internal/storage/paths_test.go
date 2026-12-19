package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootAndOverrides(t *testing.T) {
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	if Portable {
		exe, _ := os.Executable()
		if root != filepath.Join(filepath.Dir(exe), "data") {
			t.Fatal(root)
		}
	} else {
		base, _ := os.UserConfigDir()
		if root != filepath.Join(base, "gopi") {
			t.Fatal(root)
		}
	}
	for _, s := range []string{"../settings.json", filepath.Join(filepath.Dir(root), "other", "settings.json")} {
		if _, err := Local(root, s); err == nil {
			t.Fatalf("accepted external path %s", s)
		}
	}
	for _, s := range []string{"settings.json", filepath.Join(root, "settings.json")} {
		if path, err := Local(root, s); err != nil || path != filepath.Join(root, "settings.json") {
			t.Fatalf("%q: %v", path, err)
		}
	}
}
