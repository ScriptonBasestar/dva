package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

var (
	ErrDirectWait  = fmt.Errorf("wait_timeout: %w", context.DeadlineExceeded)
	errDirectTotal = fmt.Errorf("total_timeout: %w", context.DeadlineExceeded)
	// A step's own timer and an ordinary caller deadline also return
	// DeadlineExceeded. Only the direct profile timer owns this cause.
	errDirectExecution = fmt.Errorf("%w", context.DeadlineExceeded)
)

func directTotal(wait, execution string) string {
	w, ew := time.ParseDuration(wait)
	e, ee := time.ParseDuration(execution)
	if ew != nil || ee != nil || w <= 0 || e <= 0 {
		return ""
	}
	const capDuration = 10 * time.Minute
	if w >= capDuration-e {
		return capDuration.String()
	}
	return (w + e).String()
}

// The flight owns one clock across lock retries, pressure and admission.
// Its context is never the parent of an executing step.
type directWait struct {
	attempts         int
	pressureHold     error // identity of a local pre-step refusal, never restored from receipts
	execution        error // exact terminal error after rechecking the keyed inputs
	cleanupUncertain bool
	expired          error
	external         *deadline.ExceededError
	root, head       string
	moved            error
	cancelMoved      context.CancelCauseFunc
	ctx              context.Context
	cancel           context.CancelFunc
	started          time.Time
	elapsed          time.Duration
	done             chan struct{}
	reason           atomic.Value
}

// Only the first admission can prove an uninterrupted wait. A later attempt
// may follow a busy result that also carried a lease release failure.
func (w *directWait) observeExpiry(ctx context.Context, cause error) {
	if w == nil || w.attempts != 1 {
		return
	}
	limit := context.Cause(ctx)
	external, ok := limit.(*deadline.ExceededError)
	if limit != ErrDirectWait && !ok {
		return
	}
	if cause == limit || errors.Unwrap(cause) == limit || resourceadmission.SlotWaitExpired(cause) {
		w.expired = cause
		w.external = external
	}
}

// The final error itself carries the proof. Wrapping it with another error,
// reloading a receipt or joining a flight cannot reproduce this observation.
type admissionExpiry struct {
	error
	external bool
}

func (e *admissionExpiry) Unwrap() error { return e.error }

type executionExpiry struct{ error }

func (e *executionExpiry) Unwrap() error { return e.error }

func (w *directWait) certify(err error) error {
	if w.attempts != 1 || w.cleanupUncertain {
		return err
	}
	if w.execution != nil && err == w.execution {
		return &executionExpiry{err}
	}
	if w.expired == nil {
		return err
	}
	// classify either retained the original error or added the direct wait
	// cause before the exact resource error observed at admission.
	limit := ErrDirectWait
	if w.external != nil {
		limit = w.external
	}
	if err == w.expired {
		return &admissionExpiry{err, w.external != nil}
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 2 && causes[0] == limit && causes[1] == w.expired {
			return &admissionExpiry{err, w.external != nil}
		}
	}
	return err
}

type directObserverKey struct{}

func (w *directWait) phase(reason string) {
	if w != nil {
		w.reason.Store(reason)
	}
}

func (w *directWait) start(parent context.Context, budget time.Duration, opts Options) {
	w.started = time.Now()
	w.ctx, w.cancel = context.WithTimeoutCause(context.WithValue(parent, directObserverKey{}, true), budget, ErrDirectWait)
	if w.head != "" {
		w.moved = changedCandidate(opts)
		w.ctx, w.cancelMoved = context.WithCancelCause(w.ctx)
	}
	w.phase("flight")
	w.done = make(chan struct{})
	go w.observe(queueWarnings(opts), opts.resourceDirectory)
}

// Only a confirmed commit change can end a wait early. Do not scan the index
// or run reuse probes here. The normal pre-execution check still owns the
// complete identity, including unreadable inputs and uncommitted changes.
func (w *directWait) checkHead() {
	if w.head == "" {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	head, err := gitStdout(ctx, w.root, "rev-parse", "--verify", "HEAD^{commit}")
	if err == nil && strings.TrimSpace(string(head)) != w.head {
		w.cancelMoved(w.moved)
	}
}

func (w *directWait) observe(out io.Writer, dir string) {
	defer close(w.done)
	end, _ := w.ctx.Deadline()
	next := 10 * time.Second
	timer := time.NewTimer(next)
	defer timer.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-timer.C:
			w.checkHead()
			if w.ctx.Err() != nil {
				return
			}
			_, _ = fmt.Fprintf(out, "ci waiting reason=%s elapsed=%s remaining=%s\n", w.reason.Load(), time.Since(w.started).Round(time.Second), max(0, time.Until(end)).Round(time.Second))
			if next >= 30*time.Second {
				if dir == "" {
					dir, _ = resourceadmission.DefaultDirectory()
				}
				if p, digest, err := resourceadmission.ReadPolicy(os.Getenv("DVA_RESOURCE_POLICY")); err == nil && dir != "" {
					logAdmissionSnapshot(w.ctx, dir, p, digest, "profile", out)
				}
			}
			next = (next/(30*time.Second) + 1) * 30 * time.Second
			timer.Reset(time.Until(w.started.Add(next)))
		}
	}
}

func (w *directWait) stop() {
	if w.cancel != nil {
		w.elapsed = time.Since(w.started)
		w.cancel()
		<-w.done
		w.cancel = nil
	}
}

func (w *directWait) classify(ctx context.Context, r *Report, err *error) {
	if w.moved != nil && context.Cause(w.ctx) == w.moved &&
		(errors.Is(*err, context.Canceled) || errors.Is(*err, w.moved)) {
		if !errors.Is(*err, w.moved) {
			*err = errors.Join(w.moved, *err)
		}
		if !errors.Is(*err, context.Canceled) {
			*err = errors.Join(*err, context.Canceled)
		}
		r.Status, r.Error = "canceled", (*err).Error()
		return
	}
	if w.ctx != nil && errors.Is(context.Cause(w.ctx), ErrDirectWait) {
		if !errors.Is(*err, ErrDirectWait) {
			*err = errors.Join(ErrDirectWait, *err)
		}
		if r.Admission != nil {
			r.Admission.Outcome = "wait_timeout"
		}
	} else if errors.Is(context.Cause(ctx), context.DeadlineExceeded) && errors.Is(*err, context.DeadlineExceeded) {
		if !errors.Is(*err, context.Cause(ctx)) {
			*err = errors.Join(context.Cause(ctx), *err)
		}
	} else {
		return
	}
	r.Status = "timed_out"
	r.Error = (*err).Error()
	r.ExternalDeadline = externalDeadlineReport(ctx, *err)
}
