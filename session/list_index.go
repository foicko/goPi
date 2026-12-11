package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const listIndexVersion = 1

var listScanSlots = make(chan struct{}, 4)

type listIndexEntry struct {
	Version  int
	Size     int64
	Modified int64
	Info     Info
}

func listIndexPath(path string) string {
	return filepath.Join(filepath.Dir(path), ".gopi-index", filepath.Base(path)+".json")
}

// ListIndexed reads the index of persisted sessions. The caller supplies IDs
// it can summarize from memory. The JSONL directory remains the source of IDs.
func ListIndexed(ctx context.Context, dir, cwd string, resident map[string]struct{}) ([]Info, error) {
	files, err := sessionFiles(dir)
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	results := make([]Info, len(files))
	workers := min(cap(listScanSlots), len(files))
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(files) && ctx.Err() == nil; i += workers {
				path := files[i]
				name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
				if sep := strings.LastIndexByte(name, '_'); sep >= 0 {
					if _, exists := resident[name[sep+1:]]; exists {
						continue
					}
				}
				info, ok := indexedListInfo(ctx, path)
				if ok && (cwd == "" || samePath(info.Cwd, cwd)) {
					results[i] = info
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	results = slices.DeleteFunc(results, func(info Info) bool { return info.ID == "" })
	slices.SortFunc(results, func(a, b Info) int { return b.Modified.Compare(a.Modified) })
	return results, nil
}

func indexedListInfo(ctx context.Context, path string) (Info, bool) {
	before, err := os.Stat(path)
	if err != nil {
		return Info{}, false
	}
	target := listIndexPath(path)
	if data, err := os.ReadFile(target); err == nil {
		var entry listIndexEntry
		if json.Unmarshal(data, &entry) == nil && entry.Version == listIndexVersion &&
			entry.Size == before.Size() && entry.Modified == before.ModTime().UnixNano() && entry.Info.ID != "" {
			entry.Info.Path = path
			return entry.Info, true
		}
	}
	select {
	case listScanSlots <- struct{}{}:
		defer func() { <-listScanSlots }()
	case <-ctx.Done():
		return Info{}, false
	}
	info, ok := listInfo(path)
	after, err := os.Stat(path)
	if err != nil {
		return Info{}, false
	}
	if ok && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) {
		writeListIndex(target, listIndexEntry{
			Version: listIndexVersion, Size: after.Size(), Modified: after.ModTime().UnixNano(), Info: info,
		})
		// A delete after the fingerprint check may have removed the old index
		// just before we replaced it.
		if _, err := os.Stat(path); os.IsNotExist(err) {
			_ = os.Remove(target)
			return Info{}, false
		}
	}
	return info, ok
}

func writeListIndex(target string, entry listIndexEntry) {
	entry.Info.Path = ""
	if os.MkdirAll(filepath.Dir(target), 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".summary-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(entry)
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(f.Name(), target)
	}
}

// RemoveListIndex is best effort: the source file controls list visibility.
func RemoveListIndex(path string) {
	_ = os.Remove(listIndexPath(path))
}
