package cirun

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActiveForRoots(t *testing.T) {
	state, a, b := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(r Report) {
		t.Helper()
		if err := writeReport(state, r); err != nil {
			t.Fatal(err)
		}
	}
	read := func(root string, want ...string) {
		t.Helper()
		got, err := ActiveForRoots(state, []string{root})
		if err != nil || got == nil || len(got) != len(want) {
			t.Fatalf("reports: %v, error: %v", got, err)
		}
		ids := map[string]bool{}
		for _, r := range got {
			ids[r.ID] = true
		}
		for _, id := range want {
			if !ids[id] {
				t.Fatalf("missing %s: %v", id, ids)
			}
		}
	}
	write(Report{ID: "done", Root: a, Status: "succeeded"})
	write(Report{ID: "legacy", Root: b, Status: "waiting", Request: &RequestObservation{ID: "queued", Root: a}})
	write(Report{ID: "pending", Root: b, Status: "pending"})
	write(Report{ID: "unknown", Root: b, Status: "unexpected"})
	read(a, "legacy")
	read(b, "pending", "unknown")
	read(a, "legacy")
	// Replacing a terminal receipt must invalidate even if size and mtime match.
	file := filepath.Join(state, "done.json")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if receiptIdentity(info) != "" && len(readTerminalIndex(filepath.Join(state, ".terminal-status-v1"))) != 1 {
		t.Fatal("expected only done in index")
	}
	write(Report{ID: "done", Root: a, Status: "unlistedx"})
	if err = os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	read(a, "legacy", "done")
	write(Report{ID: "legacy", Root: a, Status: "failed"})
	write(Report{ID: "done", Root: a, Status: "canceled"})
	read(a)
	if err = os.WriteFile(filepath.Join(state, ".terminal-status-v1"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	read(a)
	if err = os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ActiveForRoots(state, []string{b}); err == nil {
		t.Fatal("malformed receipt silently ignored")
	}
}
