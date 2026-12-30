//go:build darwin || linux

package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHistorySummaryAcrossDirectoryBatches(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Use real directory entries. Neither logs nor other scopes should consume
	// the selection budget, regardless of directory enumeration order.
	for i := range 10001 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%032x.log", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const request = "20260101T000000Z-0123abcd"
	write := func(n int, root, profile, repo string) string {
		t.Helper()
		id := fmt.Sprintf("%032x", n)
		r := Report{ID: id, Root: root, Profile: profile, Status: "succeeded",
			StartedAt: time.Unix(int64(n), 0), FinishedAt: time.Unix(int64(n+1), 0),
			Request: &RequestObservation{ID: request, Attempt: n}}
		if repo != "" {
			r.Observability = &Observability{RepositoryLocalID: repo}
		}
		if err := writeReport(dir, r); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := write(1, "/a", "commit", "clone")
	last := write(2, "/a", "commit", "clone")
	write(3, "/b", "commit", "other")
	write(4, "/b", "commit", "")
	write(5, "/a", "dev", "")
	if err := os.WriteFile(filepath.Join(dir, strings.Repeat("b", 32)+".json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root, repo string
		missing    int
	}{{"/a", "", 0}, {"", "clone", 1}} {
		s, err := ReadHistorySummary(t.Context(), dir, tc.root, tc.repo, "commit")
		if err != nil {
			t.Fatal(err)
		}
		runs := s.RequestRuns[request]
		if s.SelectionCount != 2 || len(runs) != 2 || runs[0] != last || runs[1] != first ||
			s.ReadExclusions["invalid_receipt"] != 1 || s.ExcludedByReason["repository_id_missing"] != tc.missing {
			t.Fatalf("wrong scope, order or exclusions: %+v", s)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadHistorySummary(ctx, dir, "/a", "", "commit"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestReadSummaryReceiptsBoundsAndRejectsUnsafeInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	data, err := json.Marshal(Report{ID: id, Root: "/a", Profile: "full", Status: "succeeded", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strings.Repeat("b", 32)+".json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strings.Repeat("c", 32)+".json"), make([]byte, (4<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, id+".json"), filepath.Join(dir, strings.Repeat("d", 32)+".json")); err != nil {
		t.Fatal(err)
	}
	reports, excluded, err := ReadSummaryReceipts(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || excluded["invalid_receipt"] != 1 || excluded["oversized"] != 1 || excluded["non_regular"] != 1 {
		t.Fatalf("reports %v excluded %v", reports, excluded)
	}
}

func TestSummaryRejectsFIFOAndUntrustedModes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, strings.Repeat("a", 32)+".json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strings.Repeat("b", 32)+".json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, excluded, err := ReadSummaryReceipts(dir)
	if err != nil || excluded["non_regular"] != 1 || excluded["untrusted_owner_or_mode"] != 1 || time.Since(started) > time.Second {
		t.Fatalf("exclusions=%v err=%v elapsed=%v", excluded, err, time.Since(started))
	}
}

func TestSummaryRejectsNonprivateState(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	_, excluded, err := ReadSummaryReceipts(dir)
	if err != nil || excluded["state_directory_unavailable"] != 1 {
		t.Fatalf("state: %v %v", excluded, err)
	}
}

func TestSummaryRejectsSymlinkStateAndPinsDirectoryAcrossSwap(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	data, err := json.Marshal(Report{ID: id, Root: "/a", Profile: "full", Status: "succeeded", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	opened, err := openSummaryState(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := opened.Close(); err != nil {
			t.Errorf("close directory: %v", err)
		}
	})
	if err := os.Rename(dir, filepath.Join(base, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "original"), dir); err != nil {
		t.Fatal(err)
	}
	_, excluded, err := ReadSummaryReceipts(dir)
	if err != nil || excluded["state_directory_unavailable"] != 1 {
		t.Fatalf("symlink: %v %v", excluded, err)
	}
	reports, excluded, err := readSummaryFromOpenedDir(t.Context(), opened, nil)
	if err != nil || len(reports) != 1 || len(excluded) != 0 {
		t.Fatalf("pinned: %v %v %v", reports, excluded, err)
	}
}

func TestHistoryQueryBatchParity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 263 {
		id := fmt.Sprintf("%032x", i)
		if i%17 == 0 {
			if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		r := Report{ID: id, Profile: "commit", StartedAt: time.Unix(int64(i/5), 0), Root: strings.Repeat("x", i%23+1)}
		if i%3 != 0 {
			r.Observability = &Observability{RepositoryLocalID: "repo"}
		}
		if err := writeReport(dir, r); err != nil {
			t.Fatal(err)
		}
	}
	all, excluded, err := ReadSummaryReceipts(dir)
	if err != nil {
		t.Fatal(err)
	}
	q := HistoryQuery{RepositoryID: "repo", Profile: "commit", Limit: 11}
	got, err := q.Read(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unassigned() != 82 || excluded["invalid_receipt"] != 16 ||
		!reflect.DeepEqual(got.Excluded, excluded) || !reflect.DeepEqual(got.Runs, q.Filter(all)) {
		t.Fatalf("batch mismatch: unassigned=%d exclusions=%v runs=%d", got.Unassigned(), got.Excluded, len(got.Runs))
	}
}
