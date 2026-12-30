package resourceadmission

import (
	"errors"
	"fmt"
	"runtime"
	"time"
)

// QueuePool is the pool of leases the queue and the host's scheduled runner
// take (dva TASK-638, ADR-0013 section 3). Their running total keeps within
// QueueCoreShare cores and the point rules below; a lease without a pool
// (a person's run) is held to neither.
const QueuePool = "queue"

// ReasonExceedsQueueShare names a queue job that can never fit the share.
const ReasonExceedsQueueShare = "exceeds_queue_share"

// The two limits a queue job can exceed, named in QueueShareError.Limit.
const (
	QueueLimitCores  = "cores"
	QueueLimitPoints = "points"
)

// numCPU is runtime.NumCPU; a variable so tests can fix the host size.
var numCPU = runtime.NumCPU

// QueueCoreShare is the queue's core share: max(1, NumCPU/2). dva computes it
// on the host; it is not a policy field, because the policy decodes with
// DisallowUnknownFields and every admission on the host reads it.
func QueueCoreShare() int {
	return max(1, numCPU()/2)
}

// QueuePointShare is the queue's ordinary point share: floor(capacity/2), from the
// policy so the policy schema does not grow. With an odd capacity the share
// rounds down, so a heavy weight above it never fits the queue.
func QueuePointShare(p Policy) int {
	return p.Capacity / 2
}

// QueueCores is the cores a queue lease declares: declared when positive,
// otherwise 1 for light and the whole core share for heavy (ADR-0013 section
// 3).
func QueueCores(class string, declared int) int {
	if declared > 0 {
		return declared
	}
	if class == "heavy" {
		return QueueCoreShare()
	}
	return 1
}

// QueueShareError is a queue job larger than a share: it would never be
// admitted, so it is refused before it waits.
type QueueShareError struct {
	// Limit is QueueLimitCores or QueueLimitPoints.
	Limit string
	Want  int
	Share int
}

func (e *QueueShareError) Error() string {
	return fmt.Sprintf("%s: the job declares %d %s but the queue share is %d", ReasonExceedsQueueShare, e.Want, e.Limit, e.Share)
}

// CheckQueueShare reports a *QueueShareError when a queue job of this class
// and core count can never fit the queue share, cores checked first.
func CheckQueueShare(p Policy, class string, cores int) error {
	if cores < 1 {
		return errors.New("queue lease cores must be a positive integer")
	}
	weight := p.Weights[class]
	if weight < 1 {
		return errors.New("unknown resource class")
	}
	if share := QueueCoreShare(); cores > share {
		return &QueueShareError{Limit: QueueLimitCores, Want: cores, Share: share}
	}
	if share := QueuePointShare(p); weight > share {
		return &QueueShareError{Limit: QueueLimitPoints, Want: weight, Share: share}
	}
	return nil
}

// QueueWorkerLimit is a queue lease's worker total: min(worker_limits[class]
// when set, cores).
func QueueWorkerLimit(p Policy, class string, cores int) int {
	if limit := p.WorkerLimits[class]; limit > 0 && limit < cores {
		return limit
	}
	return cores
}

// Share places a lease in a pool. The zero value is an ordinary lease that
// only the policy's capacity, max_running and max_heavy admit.
type Share struct {
	// WorkerCap records stricter execution limits for observations only.
	WorkerCap  int
	QueueSince time.Time
	Origin     Origin
	// CompanionOf binds a short background light to the heavy lease owned
	// by its drain. It never changes the per-job or host-wide limits.
	CompanionOf string
	// Pool is QueuePool or empty.
	Pool string
	// Cores is the declared core count; positive in the queue pool, zero
	// otherwise.
	Cores int
	// RequireIdle restricts this acquisition to an idle host. It does not
	// change the host policy or the fingerprint shared with other processes.
	RequireIdle bool
	// InteractiveWarning marks a direct dev/commit restricted to one worker
	// by the caller. It may run alongside one confirmed light peer.
	InteractiveWarning bool
}

func (s Share) check(p Policy, class string) error {
	if s.CompanionOf != "" && (s.Pool != QueuePool || class != "light" || s.Cores > 2 || s.RequireIdle) {
		return errors.New("only a short queue light may accompany a heavy lease")
	}
	switch s.Pool {
	case "":
		if s.Cores != 0 {
			return errors.New("resource lease cores apply only to the queue pool")
		}
		return nil
	case QueuePool:
		return CheckQueueShare(p, class, s.Cores)
	default:
		return fmt.Errorf("unknown resource pool %q", s.Pool)
	}
}

// QueuePairFits reports point eligibility for the drainer. The locked
// admission decision separately verifies the live lease and all core limits.
func QueuePairFits(p Policy) bool {
	h, l := p.Weights["heavy"], p.Weights["light"]
	if h < 1 || l < 1 || p.MaxRunning < 2 || p.MaxHeavy < 1 {
		return false
	}
	return h+l <= QueuePointShare(p) || pairedAllowance(p)
}

func pairedAllowance(p Policy) bool {
	return p.Capacity == 4 && p.MaxHeavy == 1 && p.MaxRunning >= 2 && p.Weights["heavy"] == 2 && p.Weights["light"] == 1
}

// queueUsage is rebuilt from the same state-locked snapshot as the global
// counters. A waiting, missing or unheld lease cannot sponsor another claim.
type queueUsage struct {
	cores, points, count int
	heavyID              string
	supervisor           int
	uncertain            bool
}

func (q *queueUsage) add(e entry, weight int) {
	if !e.leaseHeld {
		q.uncertain = true
	}
	if e.Pool != QueuePool {
		return
	}
	q.count++
	q.cores += e.Cores
	q.points += weight
	if e.Class == "heavy" && e.Priority == "background" && e.leaseHeld && e.SupervisorPID > 0 && e.Launching == 0 {
		q.heavyID = e.ID
		q.supervisor = e.SupervisorPID
	}
}

func (q queueUsage) fits(p Policy, r entry, cores, points int) bool {
	if r.Pool != QueuePool {
		return true
	}
	if r.Cores < 1 || r.Cores > cores-q.cores {
		return false
	}
	if q.points+p.Weights[r.Class] <= points {
		return true
	}
	return pairedAllowance(p) && points == 2 && q.count == 1 && q.points == 2 &&
		r.Class == "light" && r.Priority == "background" && r.Cores <= 2 && !r.IdleOnly &&
		!q.uncertain && r.CompanionOf != "" && r.CompanionOf == q.heavyID && r.SupervisorPID == q.supervisor
}
