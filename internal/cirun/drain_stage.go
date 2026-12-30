package cirun

import (
	"context"
	"errors"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type stageKey struct{}
type stageTurn func(context.Context) error

// On a point-constrained host use one synchronous turn between waves of
// declared steps. Never suspend a process or extend a profile deadline.
func (d *drainer) stageContext(ctx, hostCtx context.Context, r QueueRequestRecord, dc drainConfig, lease *resourceadmission.Lease) context.Context {
	if companionCores(d.policy, dc.cores) > 0 || !d.localHeavy(r, dc) || len(dc.opts.Profile.Steps) < 2 || len(dc.opts.Profile.Locks) > 0 || dc.limits.Timeout < 30*time.Minute {
		return ctx
	}
	for _, s := range dc.opts.Profile.Steps {
		if s.ChildCI != "" || s.OCI != nil {
			return ctx
		}
	}
	used := false
	turn := stageTurn(func(step context.Context) error {
		if used || step.Err() != nil {
			return nil
		}
		tracker, _ := step.Value(resourceCleanupKey{}).(*resourceCleanupTracker)
		if tracker == nil || tracker.lease != lease || tracker.isUncertain() {
			return nil
		}
		deadline, ok := step.Deadline()
		budget := min(turnQuantum, dc.limits.Timeout/4)
		if !ok || time.Until(deadline) < 2*budget {
			return nil
		}
		child := d.lightWorker()
		child.stageLease = lease
		child.stageUntil = queueNow().Add(budget)
		// The child must not inherit the parent's step tracking, composition
		// runtime or checkpoint callback. Keep the outer watchdog and deadline.
		bounded, cancel := context.WithTimeout(hostCtx, min(budget, time.Until(deadline)))
		defer cancel()
		used = child.tryLight(bounded, r, min(2, dc.cores))
		if !used {
			return nil
		}
		d.collectLight(child)
		d.stageTree = child.stageTree
		if child.stageUncertain {
			tracker.mu.Lock()
			tracker.uncertain = true
			tracker.mu.Unlock()
			return errors.New("light stage did not confirm process cleanup")
		}
		return nil
	})
	return context.WithValue(ctx, stageKey{}, turn)
}

func (d *drainer) checkStage(ctx context.Context, dc drainConfig) error {
	if dc.class != "light" || dc.limitedLight || d.sched.ModeAt(queueNow()) == modeFocus || !d.sched.Gate(queueNow(), true, 0, d.liveSample(ctx)).Start {
		return errors.New("light stage unavailable")
	}
	if reason, critical := pressureProbe(ctx); reason != "" || critical {
		return errors.New("device pressure prevents light stage")
	}
	return d.stageLease.CheckLightStage(ctx, d.policy, d.digest, dc.cores)
}
