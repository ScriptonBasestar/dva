//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNoteUnclaimedPreservesConcurrentState(t *testing.T) {
	for _, state := range []string{RequestRunning, RequestPass, RequestFail, RequestCancelled} {
		t.Run(state, func(t *testing.T) {
			s := newTestStore(t)
			r := submitTestRecord(t, s, state)
			at := time.Now().UTC()
			switch state {
			case RequestRunning:
				if _, err := s.markRunning(r.ID, "0123456789abcdef0123456789abcdef", drainNote{}, at); err != nil {
					t.Fatal(err)
				}
			case RequestCancelled:
				if _, err := s.Cancel(r.ID, "test cancellation"); err != nil {
					t.Fatal(err)
				}
			default:
				if _, err := s.recordResult(r.ID, drainResult{State: state, Reason: "result", Receipt: "receipt"}, 1, at); err != nil {
					t.Fatal(err)
				}
			}
			before, err := s.Get(r.ID)
			if err != nil {
				t.Fatal(err)
			}
			err = s.noteUnclaimed(r.ID, ReasonContended, drainNote{}, at)
			if state == RequestCancelled {
				if !errors.Is(err, ErrRequestCancelled) {
					t.Fatalf("cancelled request: %v", err)
				}
			} else if !isStoreError(err) {
				t.Fatalf("changed request: %v", err)
			}
			after, err := s.Get(r.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("request changed: before=%+v after=%+v err=%v", before, after, err)
			}
		})
	}
}

func TestNoteUnclaimedRecordsPendingHold(t *testing.T) {
	s := newTestStore(t)
	r := submitTestRecord(t, s, "pending")
	if err := s.noteUnclaimed(r.ID, ReasonContended, drainNote{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(r.ID)
	if err != nil || got.State != RequestPending || len(got.DrainAttempts) != 1 || got.DrainAttempts[0].Reason != ReasonContended {
		t.Fatalf("pending request: %+v, %v", got, err)
	}
}
