package cirun

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type shadowParent struct {
	id, key, common string
	spare           int
}

// Never wait behind a store writer or take a resource lock while reading
// requests. Only an estimate: no checkout, claim, or scheduler mutation.
func (o *drainObserver) shadowCount(ctx context.Context, at time.Time, h HostSample, s *Schedule, dir string) *int {
	parent := o.parent.Load()
	rows, ok := shadowRows(o.store)
	if !ok {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	claims, err := resourceadmission.StatusForPolicy(probe, dir, o.policy, o.digest)
	if err != nil || o.parent.Load() != parent || time.Since(at) > 2*time.Second {
		return nil
	}
	return shadowEligible(at, h, s, rows, claims, o.policy, parent)
}

func shadowRows(store RequestStore) ([]QueueRequestRecord, bool) {
	info, err := os.Lstat(store.Dir)
	if err != nil || checkPrivateDir(info) != nil {
		return nil, false
	}
	f, err := openPrivateFile(filepath.Join(store.Dir, "lock"), os.O_RDONLY)
	if err != nil {
		return nil, false
	}
	if flockTry(f, false) != nil {
		_ = f.Close()
		return nil, false
	}
	defer releaseStoreLock(f)
	rows, err := store.readAll()
	return rows, err == nil
}

// Each candidate is compared independently to one snapshot. A paired
// allowance requires the actual live companion selector and its sponsor.
func shadowEligible(at time.Time, h HostSample, s *Schedule, rows []QueueRequestRecord, claims []resourceadmission.StatusEntry, p resourceadmission.Policy, parent *shadowParent) *int {
	count := 0
	weight := p.Weights["light"]
	available := resourceadmission.QueueCoreShare()
	used, running, points, queued := 0, 0, 0, 0
	sponsor := false
	for _, c := range claims {
		if c.Liveness != "held" {
			return nil
		}
		if c.State == "waiting" {
			continue
		}
		if c.State != "running" || p.Weights[c.Class] < 1 {
			return nil
		}
		used += p.Weights[c.Class]
		running++
		if c.Pool == resourceadmission.QueuePool {
			if c.Cores < 1 {
				return nil
			}
			queued++
			points += p.Weights[c.Class]
			available -= c.Cores
			if c.Class == "heavy" {
				if parent == nil || c.ID != parent.id || c.Priority != "background" {
					return &count
				}
				sponsor = true
			}
		}
	}
	if parent != nil && !sponsor {
		return nil
	}
	if running >= p.MaxRunning || used+weight > p.Capacity || available < 1 {
		return &count
	}
	paired := sponsor && queued == 1 && p.Capacity == 4 && p.MaxHeavy == 1 && weight == 1 && points == 2 && resourceadmission.QueuePairFits(p)
	if points+weight > resourceadmission.QueuePointShare(p) && !paired {
		return &count
	}
	if sponsor {
		available = min(available, parent.spare)
	}
	// Shadow comparison removes only the load hold on a copy.
	h.Load5 = 0
	for _, r := range rows {
		if r.State != RequestPending || r.CommonDir == "" || r.Executor != "" || r.FederationScope != "" || r.RequestedAt.After(at) || queueDebounceUntil(r).After(at) || r.timeoutRetryAt(at).After(at) {
			continue
		}
		if parent != nil && (r.CommonDir == parent.common || r.Key == parent.key) {
			continue
		}
		if expiry, err := r.expirationDeadline(); err != nil || !expiry.IsZero() && !expiry.After(at) {
			continue
		}
		e := r.EffectiveEstimate()
		if e.Class != "light" || e.Cores < 0 || max(1, e.Cores) > available || resourceadmission.QueueWorkerLimit(p, "light", max(1, e.Cores)) != 1 {
			continue
		}
		limits, err := estimateLimits(e)
		if err != nil || limits.Timeout <= 0 || limits.Timeout > time.Minute || limits.WaitTimeout <= 0 {
			continue
		}
		if pick, err := drainPick(s, at, false, limits, h); err == nil && pick.Start {
			count++
		}
	}
	return &count
}
