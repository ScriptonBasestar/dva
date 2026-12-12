package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

var (
	ErrDirectWait  = fmt.Errorf("wait_timeout: %w", context.DeadlineExceeded)
	errDirectTotal = fmt.Errorf("total_timeout: %w", context.DeadlineExceeded)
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
	ctx     context.Context
	cancel  context.CancelFunc
	started time.Time
	elapsed time.Duration
	done    chan struct{}
	reason  atomic.Value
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
	w.phase("flight")
	w.done = make(chan struct{})
	go w.observe(queueWarnings(opts), opts.resourceDirectory)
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
			_, _ = fmt.Fprintf(out, "ci waiting reason=%s elapsed=%s remaining=%s\n", w.reason.Load(), time.Since(w.started).Round(time.Second), max(0, time.Until(end)).Round(time.Second))
			if next >= 30*time.Second {
				if dir == "" {
					dir, _ = resourceadmission.DefaultDirectory()
				}
				if _, digest, err := resourceadmission.ReadPolicy(os.Getenv("DVA_RESOURCE_POLICY")); err == nil && dir != "" {
					logAdmissionSnapshot(w.ctx, dir, digest, "profile", out)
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
