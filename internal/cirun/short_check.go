package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

const (
	shortLane     = "short"
	shortCheckMax = 10 * time.Second
	// shortLaneWait bounds the wait for a place and for host pressure to clear.
	// Installed pre-push readers accept a total of 10s, 15s, 25s or 30s only.
	shortLaneWait = "5s"
)

// Tests replace it to fix the number of places.
var hostShortSlots = resourceadmission.HostShortSlots

// shortCheck reports whether a profile declares itself small enough to start
// beside heavy work: light, interactive and bounded to seconds. The name of
// the profile is not evidence, and release evidence never qualifies.
func shortCheck(p config.CIProfile, purpose string) bool {
	if p.Admission == nil || p.Admission.Class != "light" || p.Admission.Priority != "interactive" || purpose == "release" {
		return false
	}
	limit, err := time.ParseDuration(p.Timeout)
	return err == nil && limit > 0 && limit <= shortCheckMax
}

// shortAdmission waits for one of this machine's short check places. It takes
// no ordinary claim, so ClaimID stays empty and heavy work never delays it.
func shortAdmission(ctx context.Context, dir, digest, class, priority string, out io.Writer) (*resourceadmission.ShortSlot, *AdmissionObservation, error) {
	obs := &AdmissionObservation{Class: class, Priority: priority, PolicyFingerprint: digest, Outcome: "waiting"}
	slots, start := hostShortSlots(), time.Now()
	_, _ = fmt.Fprintf(out, "ci admission profile waiting class=%s priority=%s lane=%s slots=%d\n", class, priority, shortLane, slots)
	slot, err := resourceadmission.AcquireShort(ctx, dir, slots)
	duration := time.Since(start).String()
	obs.WaitDuration = &duration
	if err != nil {
		obs.WaitReason = resourceadmission.SlotWaitReason(err)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			obs.Outcome = "timed_out"
		case errors.Is(err, context.Canceled):
			obs.Outcome = "canceled"
		default:
			obs.Outcome = "failed"
		}
		_, _ = fmt.Fprintf(out, "ci admission profile %s waited=%s\n", obs.Outcome, duration)
		return nil, obs, err
	}
	obs.Outcome = "acquired"
	_, _ = fmt.Fprintf(out, "ci admission profile acquired waited=%s\n", duration)
	return slot, obs, nil
}

// finishShort gives the place back. There is no claim to quarantine, so an
// unconfirmed process cleanup fails the run instead.
func finishShort(slot *resourceadmission.ShortSlot, tracker *resourceCleanupTracker, obs *AdmissionObservation) error {
	err := slot.Release()
	if tracker.isUncertain() {
		err = errors.Join(errors.New("short check: process group cleanup unconfirmed"), err)
	}
	obs.Outcome = "completed"
	if err != nil {
		obs.Outcome = "failed"
	}
	return err
}
