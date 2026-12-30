package resourceadmission

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrPolicyMismatch reports that the host's resource state was written under
// a different policy. Admission and status refuse it; the queue drain treats
// it as contention (dva TASK-639) rather than as a configuration error.
var ErrPolicyMismatch = errors.New("resource policy differs from existing state")

type entry struct {
	Origin      Origin
	QueueSince  time.Time `json:",omitzero"`
	StartedAt   time.Time `json:",omitzero"`
	WorkerLimit int       `json:",omitempty"`
	// Set only by a queue drain for its independent light claim. The
	// sponsor must still be held when the waiter wins under state.lock.
	CompanionOf string `json:",omitempty"`
	// Observed under state.lock during this admission attempt only.
	leaseHeld bool
	// Absent on older claims. An empty object records an uncapped policy.
	WorkerLimits                       *map[string]int `json:",omitempty"`
	ID, Policy, Class, Priority, State string
	QueuedAt                           time.Time
	// Shared so all contenders choose the same winner when the host empties.
	// Older claims have no preference. This never grants extra capacity.
	PreferIdle bool `json:",omitempty"`
	// Unlike PreferIdle, this remains on the running lease. Older direct
	// claims have no evidence of a single-worker warning restriction.
	InteractiveWarning bool `json:",omitempty"`
	// Waiting-only restriction. Unlike InteractiveWarning this request
	// cannot share even with a confirmed single-worker light peer.
	IdleOnly bool `json:",omitempty"`
	// Process evidence recorded at admission and child start; absent on
	// claims written by older dva versions.
	SupervisorPID int    `json:",omitempty"`
	Boot          string `json:",omitempty"`
	PGIDs         []int  `json:",omitempty"`
	Launching     int    `json:",omitempty"`
	// Pool and Cores place the claim in the queue's CPU share (Share);
	// absent on ordinary claims and on claims written by older dva versions.
	Pool  string `json:",omitempty"`
	Cores int    `json:",omitempty"`
}
type Lease struct {
	observation leaseObservation
	dir, id     string
	lock        *os.File
}

func (l *Lease) ID() string {
	if l == nil {
		return ""
	}
	return l.id
}

func privateDirectory(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("resource state path must be absolute")
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode().Perm() != 0700 || !owned(i) {
		return errors.New("resource state must be a current-user-owned 0700 directory")
	}
	return nil
}

func locked(ctx context.Context, path string, fn func() error) (retErr error) {
	return lockFile(ctx, path, true, fn)
}

func lockFile(ctx context.Context, path string, create bool, fn func() error) (retErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	f, err := openPrivateRegular(path, flags)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !owned(info) || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return errors.New("resource lock is not a private regular file")
	}
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		err = tryLock(f)
		if err == nil {
			break
		}
		if !busy(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer func() { retErr = errors.Join(retErr, unlock(f)) }()
	return fn()
}

func writeEntry(dir string, e entry) (retErr error) {
	return writeData(dir, e.ID+".json", e)
}
func writeData(dir, name string, value any) (retErr error) {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".entry-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if removeErr := os.Remove(tmp); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			retErr = errors.Join(retErr, removeErr)
		}
	}()
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

func readEntries(dir string) ([]entry, error) {
	return readEntriesContext(context.Background(), dir)
}

func readEntriesContext(ctx context.Context, dir string) ([]entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		if len(entries) >= 1000 {
			return nil, errors.New("too many resource claims")
		}
		info, err := f.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !owned(info) || info.Size() > 8192 {
			return nil, fmt.Errorf("invalid resource entry %s", f.Name())
		}
		handle, err := openPrivateRegular(filepath.Join(dir, f.Name()), os.O_RDONLY)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(handle, 8193))
		closeErr := handle.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if len(b) > 8192 {
			return nil, errors.New("resource entry exceeds size limit")
		}
		var e entry
		if err = json.Unmarshal(b, &e); err != nil || e.ID+".json" != f.Name() {
			return nil, fmt.Errorf("invalid resource entry %s", f.Name())
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// Acquire registers a cooperative request. Interrupted active requests remain
// recorded and consume capacity until independently resolved by an operator.
func Acquire(ctx context.Context, dir string, p Policy, digest, class, priority string) (*Lease, error) {
	return AcquireShare(ctx, dir, p, digest, class, priority, Share{})
}

// AcquireShare is Acquire for a lease placed in a pool. A queue-pool lease is
// admitted only while the running queue-pool claims plus itself stay within
// QueueCoreShare cores and the queue point rules, on top of the policy's
// capacity, max_running and max_heavy. A queue job that can never fit is
// refused with *QueueShareError before anything is written.
func AcquireShare(ctx context.Context, dir string, p Policy, digest, class, priority string, share Share) (lease *Lease, retErr error) {
	weight := p.Weights[class]
	if weight < 1 {
		return nil, errors.New("unknown resource class")
	}
	if err := share.check(p, class); err != nil {
		return nil, err
	}
	if share.InteractiveWarning && (!share.RequireIdle || share.Pool != "" || class != "light" || priority != "interactive") {
		return nil, errors.New("light coexistence requires an idle-limited interactive light request outside the queue")
	}
	coreShare, pointShare := QueueCoreShare(), QueuePointShare(p)
	rank := map[string]int{"background": 0, "normal": 1, "interactive": 2}
	if _, ok := rank[priority]; !ok {
		return nil, errors.New("unknown resource priority")
	}
	age, err := time.ParseDuration(p.AgingInterval)
	if err != nil || age <= 0 {
		return nil, errors.New("invalid aging interval")
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("resource admission requires a finite wait deadline")
	}
	if err = privateDirectory(dir); err != nil {
		return nil, err
	}
	idbytes := make([]byte, 16)
	if _, err = rand.Read(idbytes); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(idbytes)
	lockPath := filepath.Join(dir, id+".lock")
	lf, err := openPrivateRegular(lockPath, os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err = tryLock(lf); err != nil {
		return nil, errors.Join(err, lf.Close(), os.Remove(lockPath))
	}
	entryPath := filepath.Join(dir, id+".json")
	created := false
	success := false
	defer func() {
		if !success {
			removed := !created
			if created {
				cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Second)
				cleanupErr := locked(cleanupCtx, filepath.Join(dir, "state.lock"), func() error { return os.Remove(entryPath) })
				cancel()
				retErr = errors.Join(retErr, cleanupErr)
				removed = cleanupErr == nil
			}
			retErr = errors.Join(retErr, unlock(lf), lf.Close())
			if removed {
				retErr = errors.Join(retErr, os.Remove(lockPath))
			}
		}
	}()
	limits := p.WorkerLimits
	if limits == nil {
		limits = map[string]int{}
	}
	request := entry{ID: id, Policy: digest, WorkerLimits: &limits, Class: class, Priority: priority, State: "waiting", QueuedAt: time.Now().UTC(), Pool: share.Pool, Cores: share.Cores}
	request.Origin = share.Origin.safe()
	request.WorkerLimit = p.WorkerLimit(class, priority, share.Cores)
	if share.WorkerCap > 0 && (request.WorkerLimit < 1 || share.WorkerCap < request.WorkerLimit) {
		request.WorkerLimit = share.WorkerCap
	}
	if (share.RequireIdle || share.CompanionOf != "") && class == "light" {
		request.WorkerLimit = 1
	}
	if class == "light" && share.Pool == QueuePool && priority == "background" && !share.QueueSince.IsZero() && !share.QueueSince.After(request.QueuedAt) {
		request.QueueSince = share.QueueSince.UTC()
		if !share.RequireIdle {
			request.QueuedAt = request.QueueSince
		}
	}
	if share.CompanionOf != "" {
		if priority != "background" {
			return nil, errors.New("queue companion requires background priority")
		}
		request.CompanionOf = share.CompanionOf
		request.SupervisorPID = os.Getpid()
	}
	request.PreferIdle = share.InteractiveWarning
	request.InteractiveWarning = share.InteractiveWarning
	request.IdleOnly = share.RequireIdle && !share.InteractiveWarning
	lastWaitReason := "resource state lock"
	for {
		admitted := false
		err = locked(ctx, filepath.Join(dir, "state.lock"), func() error {
			entries, err := readEntries(dir)
			if err != nil {
				return err
			}
			live := entries[:0]
			for _, e := range entries {
				if e.State == "waiting" && e.ID != id {
					path := filepath.Join(dir, e.ID+".lock")
					f, err := openPrivateRegular(path, os.O_RDWR)
					if err != nil {
						return fmt.Errorf("inspect waiting lease: %w", err)
					}
					err = tryLock(f)
					if err == nil {
						if removeErr := os.Remove(filepath.Join(dir, e.ID+".json")); removeErr != nil {
							_ = unlock(f)
							_ = f.Close()
							return removeErr
						}
						if unlockErr := unlock(f); unlockErr != nil {
							_ = f.Close()
							return unlockErr
						}
						if closeErr := f.Close(); closeErr != nil {
							return closeErr
						}
						if removeErr := os.Remove(path); removeErr != nil {
							return removeErr
						}
						continue
					}
					closeErr := f.Close()
					if !busy(err) {
						return err
					}
					if closeErr != nil {
						return closeErr
					}
				}
				live = append(live, e)
			}
			entries, quarantined, err := sweepUnheldClaims(dir, live)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if !e.compatible(&p, digest) {
					return ErrPolicyMismatch
				}
			}
			if !created {
				if err = writeEntry(dir, request); err != nil {
					return err
				}
				created = true
				entries = append(entries, request)
			}
			// A quarantine simulation must not replace the real wait diagnosis.
			limit := p.MaxRunning
			pick := func(excluded map[string]bool) (string, error) {
				var waiting []entry
				used, running, heavy := 0, 0, 0
				var lightPeer bool
				// The queue pool's running cores and points (Share).
				var queue queueUsage
				for _, e := range entries {
					if excluded[e.ID] {
						continue
					}
					if e.Pool == QueuePool && e.Cores < 1 {
						return "", errors.New("invalid queue resource cores")
					}
					switch e.State {
					case "running":
						w := p.Weights[e.Class]
						if w < 1 {
							return "", errors.New("invalid active resource class")
						}
						used += w
						running++
						if running == 1 {
							lightPeer = e.liveLightPeer()
						}
						if e.Class == "heavy" {
							heavy++
						}
						queue.add(e, w)
					case "waiting":
						if _, ok := rank[e.Priority]; !ok || e.QueuedAt.IsZero() {
							return "", errors.New("invalid waiting resource priority or timestamp")
						}
						waiting = append(waiting, e)
					default:
						return "", errors.New("invalid resource state")
					}
				}
				now := time.Now()
				// Inherit the queue age for an idle-only light only when it
				// can actually run. While busy, exclusive reservation aging
				// still uses this attempt's own start.
				if running == 0 {
					for i, e := range waiting {
						if e.IdleOnly && e.queuedLight() {
							waiting[i].QueuedAt = e.QueueSince
						}
					}
				}
				orderWaiters(waiting, rank, now, age, running == 0)
				if len(waiting) > 1 {
					lightOrder(waiting, now, age, lightTurns(dir), running == 0, func(e entry) bool {
						return (e.Class != "heavy" || heavy < p.MaxHeavy) && queue.fits(p, e, coreShare, pointShare)
					})
				}
				if excluded == nil {
					limit = request.runningLimit(p.MaxRunning, running, lightPeer)
				}
				selected := ""
				for _, candidate := range waiting {
					w := p.Weights[candidate.Class]
					if w < 1 {
						return "", errors.New("invalid waiting resource class")
					}
					// A queue claim the share cannot take now waits without
					// blocking others, and reserves nothing: the aged-heavy
					// reservation below is for global capacity only.
					if !queue.fits(p, candidate, coreShare, pointShare) {
						continue
					}
					// Reserve free capacity for an aged heavy request when only
					// other work's capacity prevents it from starting. A heavy
					// already occupying the heavy lane permits light backfill.
					if candidate.Class == "heavy" && now.Sub(candidate.QueuedAt) >= age && heavy < p.MaxHeavy && used+w > p.Capacity {
						break
					}
					// Use the candidate's restriction, not the polling caller's.
					// Once an exclusive waiter reaches the front after aging,
					// stop backfilling until the running leases finish.
					if candidate.IdleOnly && running > 0 && now.Sub(candidate.QueuedAt) >= age {
						break
					}
					maxRunning := candidate.runningLimit(p.MaxRunning, running, lightPeer)
					if used+w <= p.Capacity && running < maxRunning && (candidate.Class != "heavy" || heavy < p.MaxHeavy) {
						selected = candidate.ID
						break
					}
				}
				return selected, nil
			}
			selected, err := pick(nil)
			if err != nil {
				return err
			}
			if selected != id && len(quarantined) > 0 {
				excluded := map[string]bool{}
				for _, q := range quarantined {
					excluded[q] = true
				}
				if without, err := pick(excluded); err == nil && without == id {
					return &QuarantineBlockedError{ClaimIDs: quarantined}
				}
			}
			if selected == id {
				request.StartedAt = time.Now().UTC()
				request.State = "running"
				request.PreferIdle = false
				request.IdleOnly = false
				request.SupervisorPID = os.Getpid()
				request.Boot = bootID()
				if err = writeEntry(dir, request); err != nil {
					return err
				}
				recordTurn(dir, request)
				admitted = true
			} else {
				lastWaitReason = admissionWaitReason(entries, p, limit, request, coreShare, pointShare)
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, fmt.Errorf("resource admission timed out waiting for resource state lock: %w", err)
			}
			return nil, err
		}
		if admitted {
			success = true
			return &Lease{dir: dir, id: id, lock: lf, observation: leaseObservation{claim: request, start: time.Now()}}, nil
		}
		if err := waitForSlot(ctx, lastWaitReason); err != nil {
			return nil, err
		}
	}
}

func waitForSlot(ctx context.Context, reason string) error {
	// State access may have exhausted the deadline before capacity waiting began.
	before := ctx.Err()
	if before == nil {
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
			return nil
		}
	}
	err := ctx.Err()
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	timeout := fmt.Errorf("resource admission timed out waiting for %s: %w", reason, err)
	if before != nil {
		return timeout
	}
	return &slotDeadline{timeout, reason}
}

// A slot deadline comes only from the wait for capacity. Deadlines during
// state access or cleanup cannot establish that the request waited cleanly.
type slotDeadline struct {
	error
	reason string
}

func (e *slotDeadline) Unwrap() error { return e.error }

// SlotWaitExpired accepts only the original slot deadline and the singleton
// joins produced by successful cleanup in AcquireShare.
func SlotWaitExpired(err error) bool { return slotTimeout(err) != nil }

// SlotWaitReason reports the final scheduling constraint only for clean slot deadlines.
func SlotWaitReason(err error) string {
	if timeout := slotTimeout(err); timeout != nil {
		return timeout.reason
	}
	return ""
}

func slotTimeout(err error) *slotDeadline {
	for {
		if timeout, ok := err.(*slotDeadline); ok {
			return timeout
		}
		joined, ok := err.(interface{ Unwrap() []error })
		if !ok || len(joined.Unwrap()) != 1 {
			return nil
		}
		err = joined.Unwrap()[0]
	}
}

func (e entry) runningLimit(limit, running int, lightPeer bool) int {
	if e.IdleOnly || (e.InteractiveWarning && (running != 1 || !lightPeer)) {
		return 1
	}
	if e.InteractiveWarning {
		return min(2, limit)
	}
	return limit
}

func orderWaiters(waiting []entry, rank map[string]int, now time.Time, age time.Duration, idle bool) {
	score := func(e entry) int {
		v, ok := rank[e.Priority]
		if !ok {
			return -1
		}
		boost := now.Sub(e.QueuedAt) / age
		boost = max(0, boost)
		score := min(2, v+int(min(boost, 2)))
		// Preserve FIFO among top-ranked requests that have waited at
		// least one aging interval. A short check may pass only fresh peers.
		if idle && score == 2 && (boost > 0 || (e.PreferIdle && e.Class == "light" &&
			e.Priority == "interactive" && e.Pool == "")) {
			return 3
		}
		return score
	}
	sort.SliceStable(waiting, func(i, j int) bool {
		a, b := score(waiting[i]), score(waiting[j])
		if a != b {
			return a > b
		}
		if waiting[i].QueuedAt.Equal(waiting[j].QueuedAt) {
			return waiting[i].ID < waiting[j].ID
		}
		return waiting[i].QueuedAt.Before(waiting[j].QueuedAt)
	})
}

// admissionWaitReason describes the request's last observed obstacle. It does
// not select a winner or change admission, and reports no claim identities.
func admissionWaitReason(entries []entry, p Policy, limit int, request entry, coreShare, pointShare int) string {
	used, running, heavy := 0, 0, 0
	var queue queueUsage
	var backgroundHeavy bool
	for _, e := range entries {
		if e.State != "running" {
			continue
		}
		weight := p.Weights[e.Class]
		used += weight
		running++
		if e.Class == "heavy" {
			heavy++
			if e.Pool == QueuePool && e.Priority == "background" {
				backgroundHeavy = true
			}
		}
		queue.add(e, weight)
	}
	weight := p.Weights[request.Class]
	switch {
	case !queue.fits(p, request, coreShare, pointShare):
		return "queue resource share"
	case request.Pool == "" && request.Priority == "interactive" && request.Class == "heavy" && heavy >= p.MaxHeavy && backgroundHeavy:
		return "heavy task limit (background queue occupies a heavy slot)"
	case used+weight > p.Capacity:
		return "resource capacity"
	case running >= p.MaxRunning:
		return "running task limit"
	case running >= limit && request.InteractiveWarning:
		return "memory warning light task limit"
	case running >= limit:
		return "idle host required"
	case request.Class == "heavy" && heavy >= p.MaxHeavy:
		return "heavy task limit"
	default:
		return "another waiting task or reserved capacity"
	}
}

// Complete releases a lease only after the owning supervisor has observed child
// termination. It does not attempt to recover interrupted running leases.
func (l *Lease) Complete(ctx context.Context) error {
	if l == nil || l.lock == nil {
		return errors.New("resource lease already closed")
	}
	err := locked(ctx, filepath.Join(l.dir, "state.lock"), func() error {
		if err := os.Remove(filepath.Join(l.dir, l.id+".json")); err != nil {
			return err
		}
		l.archive()
		return nil
	})
	if err != nil {
		return err
	}
	err = unlock(l.lock)
	err = errors.Join(err, l.lock.Close())
	l.lock = nil
	return errors.Join(err, os.Remove(filepath.Join(l.dir, l.id+".lock")))
}

// Quarantine retains the active claim while relinquishing the supervisor lock.
func (l *Lease) Quarantine() error {
	if l == nil || l.lock == nil {
		return errors.New("resource lease already closed")
	}
	err := errors.Join(unlock(l.lock), l.lock.Close())
	l.lock = nil
	return err
}
