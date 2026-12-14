//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestQueueExpirationPreservesProtectedRequests(t *testing.T) {
	for _, mode := range []string{"eligible", "default", "pinned", "joined", "fresh", "rerun", "claimed", "held", "focus", "mixed", "before"} {
		t.Run(mode, func(t *testing.T) {
			spec := intakeConfig
			if mode != "default" {
				spec = strings.Replace(spec, "    full:\n", "    full:\n      purpose: feedback\n      queue_expire_after: 1h\n", 1)
			}
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			in := IntakeRequest{CheckDirty: true, Rerun: mode == "rerun", Fresh: mode == "fresh"}
			if mode == "pinned" {
				in.Head = headOf(t, f.root)
			}
			res := f.submit(t, in)
			if res.Intake != IntakeRecorded {
				t.Fatalf("initial intake: %+v", res)
			}
			switch mode {
			case "joined":
				if got := f.submit(t, IntakeRequest{Head: res.Record.Head}); got.Intake != IntakeLive {
					t.Fatalf("join: %+v", got)
				}
			case "claimed":
				if _, err := f.store.markRunning(res.Record.ID, "lease", drainNote{}, res.Record.RequestedAt); err != nil {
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
			if err := f.store.expirePending(at); err != nil {
				t.Fatal(err)
			}
			got, err := f.store.Get(res.Record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "eligible" || mode == "focus" {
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
