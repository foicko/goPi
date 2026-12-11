package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListIndexTracksSourceChanges(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	m := must(Create(cwd, dir))
	must(m.AppendMessage(user("original title", 1000)))
	testList := func() []Info {
		t.Helper()
		indexed := must(ListIndexed(context.Background(), dir, cwd, nil))
		parsed := must(List(dir, cwd))
		for _, infos := range [][]Info{indexed, parsed} {
			for i := range infos {
				infos[i].Created = infos[i].Created.UTC()
				infos[i].Modified = infos[i].Modified.UTC()
			}
		}
		if !reflect.DeepEqual(indexed, parsed) && (len(indexed) != 0 || len(parsed) != 0) {
			t.Fatalf("index=%+v, parsed=%+v", indexed, parsed)
		}
		return indexed
	}
	path := m.File()
	index := listIndexPath(path)
	testList()
	data := must(os.ReadFile(index))
	var entry listIndexEntry
	if err := json.Unmarshal(data, &entry); err != nil || entry.Info.Title() != "original title" {
		t.Fatalf("invalid index: %v %+v", err, entry)
	}

	must(m.AppendSessionInfo("named"))
	must(m.AppendArchived(true))
	must(m.AppendMessage(assistant("latest", 2000)))
	info := testList()[0]
	if info.Title() != "named" || !info.Archived || info.Modified.UnixMilli() != 2000 {
		t.Fatalf("index did not reflect updates: %+v", info)
	}
	otherWriter := must(Open(path))
	leaf := must(otherWriter.AppendSessionInfo(""))
	if got := testList()[0].Title(); got != "original title" {
		t.Fatalf("cleared name left indexed title %q", got)
	}
	if err := os.WriteFile(index, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	testList()

	fork := must(otherWriter.CreateBranchedSession(leaf))
	if len(testList()) != 2 {
		t.Fatal("fork is missing from the index")
	}
	if err := os.Remove(fork.File()); err != nil {
		t.Fatal(err)
	}
	if len(testList()) != 1 {
		t.Fatal("orphaned metadata kept the externally removed fork visible")
	}
	resident := map[string]struct{}{m.ID(): {}}
	if got := must(ListIndexed(context.Background(), dir, cwd, resident)); len(got) != 0 {
		t.Fatalf("resident file was listed again: %+v", got)
	}
	if got := must(ListIndexed(context.Background(), dir, filepath.Join(cwd, "other"), nil)); len(got) != 0 {
		t.Fatalf("working directory filter returned %+v", got)
	}
}

func TestListIndexHitDoesNotReadSessionBody(t *testing.T) {
	dir := t.TempDir()
	m := must(Create(t.TempDir(), dir))
	// This is deliberately unreadable as a session. A matching index can
	// still answer the list request without attempting to parse the source.
	if err := os.WriteFile(m.File(), []byte("not JSONL"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := must(os.Stat(m.File()))
	writeListIndex(listIndexPath(m.File()), listIndexEntry{
		Version: listIndexVersion, Size: st.Size(), Modified: st.ModTime().UnixNano(),
		Info: Info{ID: m.ID(), Name: "cached title"},
	})
	got := must(ListIndexed(context.Background(), dir, "", nil))
	if len(got) != 1 || got[0].Title() != "cached title" {
		t.Fatalf("did not use persisted index: %+v", got)
	}
	if err := os.Remove(listIndexPath(m.File())); err != nil {
		t.Fatal(err)
	}
	if got := must(ListIndexed(context.Background(), dir, "", nil)); len(got) != 0 {
		t.Fatalf("missing index did not fall back to parsing: %+v", got)
	}
}
