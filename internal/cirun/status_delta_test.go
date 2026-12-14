package cirun

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReceiptDeltaScopeAndLiveness(t *testing.T) {
	state, a, b := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(r Report) {
		t.Helper()
		if err := writeReport(state, r); err != nil {
			t.Fatal(err)
		}
	}
	write(Report{ID: "one", Root: b, Status: "failed", Request: &RequestObservation{ID: "queue", Root: a}})
	write(Report{ID: "two", Root: b, Status: "succeeded"})
	write(Report{ID: "live", Root: a, Status: "waiting"})
	read := func(root string, known map[string]string, want int) StatusResult {
		t.Helper()
		result, err := StatusForRoots(state, []string{root}, known)
		if err != nil || len(result.Reports) != want {
			t.Fatalf("wanted %d reports, got %d: %v", want, len(result.Reports), err)
		}
		return result
	}
	first := read(a, map[string]string{}, 2)
	delta := read(a, first.Versions, 1)
	if len(delta.Versions) != 0 || len(delta.Removed) != 0 || delta.Reports[0].ID != "live" {
		t.Fatal("waiting receipt reused")
	}
	if other := read(b, first.Versions, 1); other.Reports[0].ID != "two" {
		t.Fatal("scope leaked")
	}
	write(Report{ID: "one", Root: a, Status: "succeeded"})
	updated := read(a, first.Versions, 2)
	if err := os.Remove(filepath.Join(state, "one.json")); err != nil {
		t.Fatal(err)
	}
	removed := read(a, updated.Versions, 1)
	if len(removed.Removed) != 1 || updated.Versions[removed.Removed[0]] != "one" {
		t.Fatal("removed receipt retained")
	}
	if _, err := StatusForRoots(state, []string{"."}, nil); err == nil {
		t.Fatal("relative root accepted")
	}
}
