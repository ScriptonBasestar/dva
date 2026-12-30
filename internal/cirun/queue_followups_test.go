//go:build darwin || linux

package cirun

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueueFollowupsBoundToLocalClone(t *testing.T) {
	common, head := gitRepo(t)
	root := filepath.Dir(common)
	clone, err := canonicalPath(common)
	if err != nil {
		t.Fatal(err)
	}
	s := newTestStore(t)
	receipts := filepath.Join(filepath.Dir(s.Dir), "ci")
	if err := os.Mkdir(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	// A removed submitter must still match the common directory. An identical
	// commit in a different clone must never appear.
	removed := filepath.Join(t.TempDir(), "removed")
	var want []QueueFollowup
	for i, tc := range []struct {
		state, outcome string
	}{
		{RequestPending, ""},
		{RequestRunning, ""},
		{RequestPass, "succeeded"},
		{RequestFail, "failed"},
		{RequestPass, "unavailable"},
		{RequestFail, "unavailable"},
		{RequestCancelled, "canceled"},
		{RequestCancelled, "superseded"},
		{RequestUnknown, "unavailable"},
		{RequestSkipped, "unavailable"},
		{RequestPending, "foreign"},
	} {
		r := testRecord(fmt.Sprintf("key-%d", i))
		r.Top, r.Root, r.CommonDir, r.Head = removed, removed, clone, head
		if tc.outcome == "foreign" {
			r.CommonDir = filepath.Join(t.TempDir(), ".git")
		}
		sub, err := s.submit(r, false)
		if err != nil {
			t.Fatal(err)
		}
		r = sub.Record
		r.RequestedAt = time.Unix(int64(i+1), 0).UTC()
		r.State = tc.state
		if tc.outcome == "superseded" {
			r.Reason, r.SupersededBy = "superseded", "20261205T010203Z-0123abcd"
		}
		if tc.state == RequestFail && tc.outcome == "unavailable" {
			r.Attempts, r.Receipt = 1, filepath.Join(receipts, strings.Repeat("f", 32)+".json")
		} else if tc.state == RequestPass || tc.state == RequestFail {
			id := fmt.Sprintf("%032x", i+1)
			r.Attempts, r.Receipt = 1, filepath.Join(receipts, id+".json")
			report := Report{
				ID: id, Status: "succeeded", Profile: r.Profile,
				Request: &RequestObservation{ID: r.ID, Root: r.Root, Head: r.Head, Attempt: 1},
			}
			if tc.state == RequestFail {
				report.Status = "failed"
				report.Steps = []StepReport{{Status: "failed"}}
			}
			if tc.outcome == "unavailable" {
				report.Request.Head = strings.Repeat("b", 40)
			}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.Receipt, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		lock, err := s.lock(true)
		if err != nil {
			t.Fatal(err)
		}
		err = s.writeRecord(r)
		releaseStoreLock(lock)
		if err != nil {
			t.Fatal(err)
		}
		if tc.outcome == "foreign" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, r.ID+".json"))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, QueueFollowup{
			RequestID: r.ID, Head: head, Profile: "full", State: tc.state, RequestedAt: r.RequestedAt.UTC(),
			Binding: fmt.Sprintf("%x", sha256.Sum256(data)), Outcome: tc.outcome,
		})
	}
	rows, err := s.Followups(t.Context(), root)
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("got %+v, err %v, want %+v", rows, err, want)
	}
}

func TestQueueFollowupsRejectUnownedRecord(t *testing.T) {
	common, head := gitRepo(t)
	s := newTestStore(t)
	r := testRecord("foreign-owner")
	r.Head = head
	var err error
	r.CommonDir, err = canonicalPath(common)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := s.submit(r, false)
	if err != nil {
		t.Fatal(err)
	}
	r = sub.Record
	r.UID++
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	err = s.writeRecord(r)
	releaseStoreLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Followups(t.Context(), filepath.Dir(common))
	if !errors.Is(err, ErrResultUnavailable) || rows != nil {
		t.Fatalf("unowned request: %+v, %v", rows, err)
	}
}

func TestQueueFollowupsMissingStoreAndOutsideRepository(t *testing.T) {
	common, _ := gitRepo(t)
	s := newTestStore(t)
	rows, err := s.Followups(t.Context(), filepath.Dir(common))
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty store: %+v, %v", rows, err)
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("read created store: %v", err)
	}
	if _, err := s.Followups(t.Context(), t.TempDir()); err == nil {
		t.Fatal("outside a Git clone must fail")
	}
}
