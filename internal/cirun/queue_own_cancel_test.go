//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"testing"
)

func TestCancelOwnSession(t *testing.T) {
	for _, tc := range []string{"own", "foreign", "legacy", "shared", "required", "user", "claimed", "retry", "joined", "running", "ambiguous"} {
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
			case "claimed", "retry", "joined", "running":
				switch tc {
				case "claimed":
					r.FirstClaimedAt = r.RequestedAt
				case "retry":
					r.Attempts = 1
				case "joined":
					*r.LiveJoins = 1
				case "running":
					r.State = RequestRunning
				}
				if r.ownedPending() {
					t.Fatal("ineligible history allowed")
				}
				return
			}
			got, err := s.CancelOwnSession(r.ID, "")
			if tc == "own" {
				if err != nil || got.State != RequestCancelled {
					t.Fatalf("cancel: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRequestNotCancellable) {
				t.Fatalf("expected refusal, got %v", err)
			}
			if _, err := s.Cancel(r.ID, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}
