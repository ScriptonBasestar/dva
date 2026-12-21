package cirun

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestStatusBatchScopeAndErrors(t *testing.T) {
	t.Parallel()
	state, root, other := t.TempDir(), t.TempDir(), t.TempDir()
	const total = 2*statusBatchSize + 1
	for i := range total {
		r := Report{ID: fmt.Sprintf("%03d", i), Root: other, Status: "succeeded", StartedAt: time.Unix(int64(i), 0)}
		if i%statusBatchSize == 0 {
			r.Request = &RequestObservation{ID: "queued", Root: root}
		}
		if err := writeReport(state, r); err != nil {
			t.Fatal(err)
		}
	}
	first, err := StatusForRoots(state, []string{root}, map[string]string{})
	if err != nil || len(first.Reports) != 3 || len(first.Versions) != total {
		t.Fatalf("reports=%d versions=%d err=%v", len(first.Reports), len(first.Versions), err)
	}
	for i, r := range first.Reports {
		if r.ID != fmt.Sprintf("%03d", (2-i)*statusBatchSize) {
			t.Fatalf("unexpected order at %d: %s", i, r.ID)
		}
	}
	delta, err := StatusForRoots(state, []string{root}, first.Versions)
	if err != nil || len(delta.Reports)+len(delta.Removed)+len(delta.Versions) != 0 {
		t.Fatalf("unexpected delta: %+v, %v", delta, err)
	}
	for _, invalid := range []string{
		"{",
		`{"root":"/other","duration":{}}`,
		`{"root":"/other","duration":"1s"} {}`,
	} {
		if err := os.WriteFile(filepath.Join(state, "zzz.json"), []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if result, err := StatusForRoots(state, []string{root}, nil); err == nil || len(result.Reports) != 0 {
			t.Fatal("corrupt receipt must fail the entire read", invalid)
		}
	}
}
