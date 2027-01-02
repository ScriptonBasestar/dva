//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"testing"
)

func TestCancelOwnSession(t *testing.T) {
	for _, tc := range []string{"own", "foreign", "legacy", "shared", "required", "user", "fresh", "claimed", "retry", "joined", "running", "ambiguous", "inherited", "covered"} {
		t.Run(tc, func(t *testing.T) {
			t.Setenv("CI", "")
			t.Setenv("CODEX_THREAD_ID", "one")
			t.Setenv("CLAUDE_SESSION_ID", "")
			t.Setenv("DVA_CI_SESSION_ID", "one")
			s := newTestStore(t)
			rec := testRecord("key")
			rec.QueuePurpose = "optional"
			switch tc {
			case "required", "user":
				rec.QueuePurpose = tc
			case "fresh":
				rec.Fresh = true
			case "legacy":
				t.Setenv("CODEX_THREAD_ID", "")
			case "shared":
				rec.QueueSeries = "series"
			}
			first, err := s.submit(rec, false)
			if err != nil {
				t.Fatal(err)
			}
			r := first.Record
			t.Setenv("CODEX_THREAD_ID", "one")
			switch tc {
			case "ambiguous":
				t.Setenv("CLAUDE_SESSION_ID", "one")
			case "foreign":
				t.Setenv("CODEX_THREAD_ID", "two")
			case "shared":
				t.Setenv("CODEX_THREAD_ID", "two")
				again, err := s.submit(rec, false)
				if err != nil || again.Record.ID != r.ID || *again.Record.LiveJoins != 0 {
					t.Fatalf("repeat: %v", err)
				}
				t.Setenv("CODEX_THREAD_ID", "one")
			case "claimed", "retry", "joined", "running", "inherited", "covered":
				_, err := s.update(r.ID, func(row *QueueRequestRecord) error {
					switch tc {
					case "claimed":
						row.LeaseClaim = "active"
					case "retry":
						row.Attempts = 1
						row.RetryQueuedAt = row.RequestedAt
					case "joined":
						*row.LiveJoins = 1
					case "running":
						row.State = RequestRunning
					case "inherited":
						row.FirstQueuedAt = row.RequestedAt
					case "covered":
						row.CoverageBaseBound = true
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.CancelOwnSession(r.ID, "")
			if tc == "own" || tc == "required" || tc == "user" || tc == "fresh" || tc == "retry" {
				if err != nil || got.State != RequestCancelled {
					t.Fatalf("cancel: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRequestNotCancellable) {
				t.Fatalf("expected refusal, got %v", err)
			}
			if tc == "running" || tc == "claimed" {
				if _, err := s.Cancel(r.ID, ""); !errors.Is(err, ErrRequestNotCancellable) {
					t.Fatalf("operator cancelled active request: %v", err)
				}
			} else if _, err := s.Cancel(r.ID, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}
