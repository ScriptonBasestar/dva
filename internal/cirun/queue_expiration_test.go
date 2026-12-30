//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestQueueExpirationPreservesProtectedRequests(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"eligible", "default", "pinned", "joined", "fresh", "rerun", "claimed", "held", "focus", "mixed", "before", "boundary", "watchdog", "resources", "unknown-purpose"} {
		t.Run(mode, func(t *testing.T) {
			spec := intakeConfig
			if mode != "default" {
				spec = strings.Replace(spec, "    full:\n", "    full:\n      purpose: feedback\n      queue_expire_after: 1h\n", 1)
			}
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			in := IntakeRequest{CheckDirty: true, Rerun: mode == "rerun", Fresh: mode == "fresh"}
			if mode == "resources" || mode == "before" {
				in.QueuePurpose = "optional"
			}
			if mode == "pinned" {
				in.Head = headOf(t, f.root)
			}
			res := f.submit(t, in)
			if res.Intake != IntakeRecorded {
				t.Fatalf("initial intake: %+v", res)
			}
			switch mode {
			case "resources", "before", "unknown-purpose":
				for _, hold := range []string{holdFocus, holdCPULoad, holdSwap, holdPressure} {
					if err := f.store.noteUnclaimed(res.Record.ID, hold, drainNote{preclaimHold: hold}, res.Record.RequestedAt); err != nil {
						t.Fatal(err)
					}
				}
			case "joined":
				if got := f.submit(t, IntakeRequest{Head: res.Record.Head}); got.Intake != IntakeLive {
					t.Fatalf("join: %+v", got)
				}
			case "claimed":
				if _, err := f.store.markRunning(res.Record.ID, "lease", drainNote{}, res.Record.RequestedAt); err != nil {
					t.Fatal(err)
				}
			case "boundary", "watchdog":
				note := drainNote{}
				if mode == "boundary" {
					note.preclaimHold = holdFocusBoundary
				}
				if err := f.store.noteAttempt(res.Record.ID, ReasonWindowBoundary, note, res.Record.RequestedAt); err != nil {
					t.Fatal(err)
				}
			case "focus", "mixed":
				if mode == "mixed" {
					if err := f.store.noteAttempt(res.Record.ID, "held", drainNote{}, res.Record.RequestedAt); err != nil {
						t.Fatal(err)
					}
				}
				if err := f.store.noteAttempt(res.Record.ID, focusHoldReason, drainNote{}, res.Record.RequestedAt); err != nil {
					t.Fatal(err)
				}
			case "held":
				if err := f.store.noteAttempt(res.Record.ID, "held", drainNote{}, res.Record.RequestedAt); err != nil {
					t.Fatal(err)
				}
			}
			at := res.Record.RequestedAt.Add(time.Hour)
			if mode == "before" {
				at = at.Add(-time.Nanosecond)
			}
			records, err := f.store.drainSnapshot(at)
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.store.Get(res.Record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 1 || records[0].ID != got.ID || records[0].State != got.State ||
				records[0].Reason != got.Reason || !records[0].FinishedAt.Equal(got.FinishedAt) {
				t.Fatalf("drain snapshot differs from persisted decision: %+v vs %+v", records, got)
			}
			if mode == "eligible" || mode == "focus" || mode == "boundary" || mode == "resources" {
				if got.State != RequestCancelled || got.Reason != "expired" || !got.FinishedAt.Equal(at) {
					t.Fatalf("expiration not recorded: %+v", got)
				}
				if _, err := f.store.Result(got.ID); !errors.Is(err, ErrResultUnavailable) {
					t.Fatalf("expired request provided result: %v", err)
				}
			} else if got.State == RequestCancelled {
				t.Fatalf("protected request expired: %+v", got)
			}
		})
	}
}

func TestOptionalDefaultLifetime(t *testing.T) {
	f := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig})
	res := f.submit(t, IntakeRequest{Head: headOf(t, f.root), QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	if res.Record == nil {
		t.Fatal(res)
	}
	r := *res.Record
	at := r.RequestedAt.Add(48 * time.Hour)
	doc, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || !doc.ExpiresAt[r.ID].Equal(at) {
		t.Fatal(doc, err)
	}
	for name, change := range map[string]func(*QueueRequestRecord){
		"required":        func(q *QueueRequestRecord) { q.QueuePurpose = "required" },
		"user":            func(q *QueueRequestRecord) { q.QueuePurpose = "user" },
		"unknown":         func(q *QueueRequestRecord) { q.QueuePurpose = "" },
		"all":             func(q *QueueRequestRecord) { q.QueuePolicy = "all" },
		"series":          func(q *QueueRequestRecord) { q.QueueSeries = "keep" },
		"coverage":        func(q *QueueRequestRecord) { q.CoverageBaseBound = true },
		"successor":       func(q *QueueRequestRecord) { q.FirstQueuedAt = q.RequestedAt },
		"remote":          func(q *QueueRequestRecord) { q.Executor = "remote" },
		"join":            func(q *QueueRequestRecord) { n := uint64(1); q.LiveJoins = &n },
		"unknown-history": func(q *QueueRequestRecord) { q.LiveJoins = nil },
		"retry":           func(q *QueueRequestRecord) { q.Attempts = 1 },
		"fresh":           func(q *QueueRequestRecord) { q.Fresh = true },
	} {
		q := r
		change(&q)
		if d, err := q.expirationDeadline(); err != nil || !d.IsZero() {
			t.Errorf("%s: %v %v", name, d, err)
		}
	}
	if rows, err := f.store.drainSnapshot(at.Add(-time.Nanosecond)); err != nil || rows[0].State != RequestPending {
		t.Fatal(rows, err)
	}
	if rows, err := f.store.drainSnapshot(at); err != nil || rows[0].State != RequestCancelled || rows[0].Reason != "expired" {
		t.Fatal(rows, err)
	}
	if _, err := f.store.Result(r.ID); !errors.Is(err, ErrResultUnavailable) {
		t.Fatal(err)
	}
}
