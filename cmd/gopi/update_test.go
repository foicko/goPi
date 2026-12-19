package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestUpdateSemver(t *testing.T) {
	for tag, want := range map[string]bool{"v0.10.0": true, "v0.9.1": true, "v0.9.0": false, "v0.8.9": false, "v1.0.0-beta": false, "latest": false, "v01.2.3": false} {
		if newer(tag, "0.9.0") != want {
			t.Errorf("unexpected comparison %s", tag)
		}
	}
}
func TestUpdatePayload(t *testing.T) {
	data := "test installation"
	a := releaseAsset{Name: "goPi-Setup-1.0.0-x64.exe", Size: int64(len(data)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(data)))}
	r := releaseInfo{Tag: "v1.0.0", Assets: []releaseAsset{a}}
	if _, err := r.installer(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{data, "", data + "!", "best installation"} {
		if err := copyInstaller(io.Discard, strings.NewReader(s), a); (err == nil) != (s == data) {
			t.Errorf("digest verification %q: %v", s, err)
		}
	}
	r.Tag = "v1.0.1"
	if _, err := r.installer(); err == nil {
		t.Fatal("accepted wrong installer")
	}
	r.Tag = "v1.0.0"
	r.Assets[0].Digest = ""
	if _, err := r.installer(); err == nil {
		t.Fatal("accepted missing digest")
	}
}
