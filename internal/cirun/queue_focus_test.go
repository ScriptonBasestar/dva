//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"testing"
	"time"
)

const legacyBoundaryExample = "now + effective limit 7m40s reaches the focus window at 2026-12-16 09:00 KST"

func TestPreclaimFocusDecisions(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	zero := uint64(0)
	for _, tc := range []struct{ at, code string }{
		{"10:00", holdFocus}, {"08:59", holdFocusBoundary}, {"08:58", holdFocusBoundary},
	} {
		now := kst(t, tc.at)
		pick, err := drainPick(s, now, true, heavyLimits(time.Minute), idleHost)
		if err != nil || pick.Start || pick.preclaimHold != tc.code {
			t.Fatalf("%s: pick=%+v err=%v", tc.at, pick, err)
		}
		r := QueueRequestRecord{ID: "first", State: RequestPending, UID: os.Getuid(), LiveJoins: &zero, RequestedAt: now,
			QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "feedback"}}
		note := drainNote{preclaimHold: pick.preclaimHold, Detail: pick.Detail}
		note.apply(&r, now, pick.Reason)
		got := ReviewQueue(t.Context(), []QueueRequestRecord{r})[r.ID]
		if got.PruneBlocker != "" || got.ReplacementRetentionReason != "requires_pair_verification" || !r.replaceableHistory() {
			t.Fatalf("preclaim hold blocked: %+v", got)
		}
		// The same prose without the scheduler's marker must not overwrite
		// or coalesce with the previous, typed decision.
		if pick.Reason == ReasonWindowBoundary {
			(drainNote{}).apply(&r, now, ReasonWindowBoundary)
			if len(r.DrainAttempts) != 2 || r.unjoinedBeforeClaim() {
				t.Fatalf("ambiguous boundary became eligible: %+v", r.DrainAttempts)
			}
		}
	}
}

func TestLegacyPreclaimEvidence(t *testing.T) {
	for _, a := range []DrainAttempt{
		{Reason: ReasonWindowBoundary}, {Reason: legacyBoundaryExample + " extra"},
		{Reason: legacyBoundaryExample, PreclaimHold: "unknown"},
		{Reason: focusHoldReason, Worker: &QueueWorker{}},
		{Reason: ReasonWindowBoundary, PreclaimHold: holdFocusBoundary, Mode: modeFocus},
	} {
		if a.beforeFocusClaim() {
			t.Errorf("accepted uncertain history: %+v", a)
		}
	}
}
