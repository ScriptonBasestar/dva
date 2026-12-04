package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// queuePoll is how often a queued request re-tries a contended lock. Tests shorten it.
var queuePoll = 250 * time.Millisecond

// QueueObservation describes how `dva ci --queue` obtained a report. It is part of
// the command output only: receipts on disk stay exactly what Run wrote.
type QueueObservation struct {
	// Role is "leader" when this request executed the profile and "joined" when it
	// received the result of an identical run another request executed.
	Role string `json:"role"`
	// Waited is how long the request queued, as a Go duration string.
	Waited string `json:"waited"`
}

// ErrQueueWait means the queue wait budget ended before this request could run
// or join a run. Only this request detaches; runs already started continue.
var ErrQueueWait = errors.New("dva ci queue wait ended before the profile could run")

// RunQueued runs a profile as a queued request (`dva ci --queue`). Requests for
// the same root, receipt directory, profile definition, subproject, fresh mode and
// Git input digest share one execution: the first takes the flight lock and runs,
// the rest wait on it and receive that run's receipt. Other requests for the same
// root wait their turn on the root queue lock instead of returning busy. The
// profile must declare admission and the host resource policy must be configured,
// so every queued execution also waits for a host lease.
//
// wait bounds only the time spent queued here; the profile timeout and the
// admission wait_timeout apply unchanged once Run starts.
func RunQueued(ctx context.Context, opts Options, wait time.Duration) (report Report, retErr error) {
	started := time.Now()
	if wait <= 0 {
		return report, errors.New("--queue requires a positive wait duration")
	}
	if opts.Profile.Admission == nil {
		return report, fmt.Errorf("--queue requires profile %q to declare admission", opts.ProfileName)
	}
	if policy, present := lookupCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY"); !present || policy == "" {
		return report, errors.New("--queue requires DVA_RESOURCE_POLICY: queued runs always take a host resource lease")
	}
	if os.Getenv(parentRunEnv) != "" || environmentValue(opts.Env, parentRunEnv) != "" {
		return report, errors.New("--queue is unavailable inside another dva ci run: a nested run must not wait on its parent")
	}
	if _, composing := compositionGrantValue(opts.Env); composing {
		return report, errors.New("--queue is unavailable for composed child runs")
	}
	if opts.Root == "" {
		return report, errors.New("ci root is required")
	}
	root, err := canonicalPath(opts.Root)
	if err != nil {
		return report, fmt.Errorf("canonicalize ci root: %w", err)
	}
	receipts, err := stateDirectory(opts.StateDir)
	if err != nil {
		return report, err
	}
	if err := os.MkdirAll(receipts, 0o700); err != nil {
		return report, err
	}
	if receipts, err = canonicalPath(receipts); err != nil {
		return report, err
	}
	lockState := opts.lockDirectory
	if lockState == "" {
		if lockState, err = stateDirectory(""); err != nil {
			return report, err
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	attestation, err := fingerprint(ctx, root)
	if err != nil {
		return report, fmt.Errorf("measure ci inputs: %w", err)
	}
	role := "leader"
	var flight *os.File
	if attestation.Available {
		key, err := flightKey(root, receipts, opts, attestation.Before)
		if err != nil {
			return report, err
		}
		var contended bool
		flight, contended, err = waitLock(waitCtx, lockState, "flight", key)
		if err != nil {
			return report, queueWaitError(err)
		}
		defer releaseLock(flight)
		if contended {
			joined, ok, err := joinFlight(ctx, flight, receipts, root, opts)
			if err != nil {
				return report, err
			}
			if ok {
				joined.Queue = &QueueObservation{Role: "joined", Waited: time.Since(started).String()}
				return joined, joinedError(joined)
			}
		}
		if err := writeFlight(flight, "pending"); err != nil {
			return report, err
		}
	}
	queue, _, err := waitLock(waitCtx, lockState, "queue", root)
	if err != nil {
		return report, queueWaitError(err)
	}
	defer releaseLock(queue)
	waited := time.Since(started)
	for {
		report, retErr = Run(ctx, opts)
		busy, isBusy := errors.AsType[*BusyError](retErr)
		if !isBusy || (busy.Conflict.Kind != "root" && busy.Conflict.Kind != "resource") {
			break
		}
		// A caller outside the queue holds the root or a shared lock. Wait for it
		// within the queue budget; Run never waits on its own.
		select {
		case <-waitCtx.Done():
			return report, errors.Join(retErr, queueWaitError(waitCtx.Err()))
		case <-time.After(queuePoll):
		}
		waited = time.Since(started)
	}
	if flight != nil && report.ID != "" && joinableStatus(report.Status) {
		retErr = errors.Join(retErr, writeFlight(flight, "done "+report.ID))
	}
	report.Queue = &QueueObservation{Role: role, Waited: waited.String()}
	return report, retErr
}

func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// flightKey names one shared execution. The profile is hashed in its resolved
// form, so two roots that differ only in an ignored config file cannot share.
func flightKey(root, receipts string, opts Options, digest string) (string, error) {
	profile, err := json.Marshal(opts.Profile)
	if err != nil {
		return "", fmt.Errorf("encode ci profile: %w", err)
	}
	h := sha256.New()
	for _, field := range []string{root, receipts, opts.ProfileName, opts.Subproject, fmt.Sprint(opts.Fresh || opts.Profile.Fresh), string(profile), digest} {
		writeReuseField(h, "f", field)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// waitLock takes an exclusive lock, polling while another process holds it.
// contended reports whether this request had to wait for another holder.
func waitLock(ctx context.Context, state, kind, key string) (f *os.File, contended bool, err error) {
	p := lockPath(state, kind, key)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, false, err
	}
	f, err = os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open CI %s lock: %w", kind, err)
	}
	for {
		err = tryLock(f)
		if err == nil {
			return f, contended, nil
		}
		if !lockContended(err) {
			_ = f.Close()
			return nil, false, fmt.Errorf("acquire CI %s lock: %w", kind, err)
		}
		contended = true
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, false, ctx.Err()
		case <-time.After(queuePoll):
		}
	}
}

func releaseLock(f *os.File) {
	if f == nil {
		return
	}
	_ = unlock(f)
	_ = f.Close()
}

func writeFlight(f *os.File, record string) error {
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("record ci flight: %w", err)
	}
	if _, err := f.WriteAt([]byte(record+"\n"), 0); err != nil {
		return fmt.Errorf("record ci flight: %w", err)
	}
	return nil
}

func readFlight(f *os.File) (string, error) {
	b := make([]byte, 128)
	n, err := f.ReadAt(b, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read ci flight: %w", err)
	}
	return strings.TrimSpace(string(b[:n])), nil
}

// joinFlight decides, after waiting on a contended flight lock, whether the run
// that held it produced a result this request may take as its own. Anything short
// of a finished verdict on the inputs this request has now means run it again:
// a dead leader leaves "pending", and a timed-out, canceled or busy run is not a
// verdict on the inputs.
func joinFlight(ctx context.Context, flight *os.File, receipts, root string, opts Options) (Report, bool, error) {
	record, err := readFlight(flight)
	if err != nil {
		return Report{}, false, err
	}
	id, done := strings.CutPrefix(record, "done ")
	if !done || !safeID(id) {
		return Report{}, false, nil
	}
	b, err := os.ReadFile(filepath.Join(receipts, id+".json"))
	if os.IsNotExist(err) {
		return Report{}, false, nil
	}
	if err != nil {
		return Report{}, false, fmt.Errorf("read joined ci receipt %s: %w", id, err)
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return Report{}, false, fmt.Errorf("read joined ci receipt %s: %w", id, err)
	}
	if r.ID != id || r.Root != root || r.Profile != opts.ProfileName || r.Subproject != opts.Subproject || r.Fresh != (opts.Fresh || opts.Profile.Fresh) || !joinableStatus(r.Status) {
		return Report{}, false, nil
	}
	if !r.Attestation.Available || r.Attestation.Before == "" || r.Attestation.Before != r.Attestation.After {
		return Report{}, false, nil
	}
	now, err := fingerprint(ctx, root)
	if err != nil {
		return Report{}, false, fmt.Errorf("measure ci inputs: %w", err)
	}
	if !now.Available || now.Before != r.Attestation.Before {
		return Report{}, false, nil
	}
	return r, true, nil
}

// joinableStatus is a finished verdict on the measured inputs.
func joinableStatus(status string) bool { return status == "succeeded" || status == "failed" }

func joinedError(r Report) error {
	if r.Status == "succeeded" {
		return nil
	}
	if r.Error != "" {
		return fmt.Errorf("joined ci run %s %s: %s", r.ID, r.Status, r.Error)
	}
	return fmt.Errorf("joined ci run %s %s", r.ID, r.Status)
}

func queueWaitError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrQueueWait
	}
	return err
}
