// Package outrelay forwards output to a writer that may stop reading, without
// letting it hold up the work that produces the output.
package outrelay

import (
	"io"
	"sync"
)

// Relay queues output and writes it on its own goroutine. Write never waits for
// the destination and never fails, so a stalled or broken console cannot change
// the result of the work writing to it. Finish reports the write error.
//
// The queue is in memory and drops nothing: while the destination is stalled it
// holds at most what the command writes in that time.
type Relay struct {
	out  io.Writer
	done chan struct{}

	mu      sync.Mutex
	queued  *sync.Cond
	pending []byte
	closing bool
	err     error
}

// New starts a relay to out. The caller must call Finish.
func New(out io.Writer) *Relay {
	r := &Relay{out: out, done: make(chan struct{})}
	r.queued = sync.NewCond(&r.mu)
	go r.run()
	return r
}

// Write queues a copy of p. After Finish or a destination error it discards p.
func (r *Relay) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closing && r.err == nil {
		r.pending = append(r.pending, p...)
		r.queued.Signal()
	}
	return len(p), nil
}

func (r *Relay) run() {
	defer close(r.done)
	for {
		r.mu.Lock()
		for len(r.pending) == 0 && !r.closing {
			r.queued.Wait()
		}
		batch := r.pending
		r.pending = nil
		r.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		n, err := r.out.Write(batch)
		if err == nil && n < len(batch) {
			err = io.ErrShortWrite
		}
		if err != nil {
			r.mu.Lock()
			r.err, r.pending = err, nil
			r.mu.Unlock()
			return
		}
	}
}

// Finish waits until the destination has everything queued, or has failed, and
// returns its error. It may be called more than once.
func (r *Relay) Finish() error {
	r.mu.Lock()
	r.closing = true
	r.mu.Unlock()
	r.queued.Signal()
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}
