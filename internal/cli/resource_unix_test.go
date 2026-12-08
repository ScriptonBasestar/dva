//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestResourceTimeoutRecordedGrandchildGoneOrQuarantined(t *testing.T) {
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_CI_PARENT_RUN", "")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	old := resourceStateDirectory
	resourceStateDirectory = func() (string, error) { return state, nil }
	t.Cleanup(func() { resourceStateDirectory = old })
	policy := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policy, []byte(`{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m"}`), 0600); err != nil {
		t.Fatal(err)
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	pidPath := filepath.Join(dir, "pid")
	// Expire the execution limit only once the child has recorded the
	// grandchild PID, so the outcome never depends on how fast the child
	// starts. --execution-timeout stays a backstop for a child that never
	// writes it.
	oldExec := resourceExecutionContext
	resourceExecutionContext = func(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
		return newExpireWhenFileWritten(parent, pidPath, limit)
	}
	t.Cleanup(func() { resourceExecutionContext = oldExec })
	cmd := newResourceCommand()
	cmd.SetOut(null)
	cmd.SetErr(null)
	cmd.SetArgs([]string{"run", "--policy", policy, "--class", "light", "--execution-timeout", "1m", "--", "/bin/sh", "-c", `sleep 20 & printf '%s' "$!" > "$1"; wait`, "_", pidPath})
	err = cmd.Execute()
	var child *resourceChildExit
	if !errors.As(err, &child) || child.code != 124 {
		t.Fatalf("wrong timeout outcome: %v", err)
	}
	b, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid < 1 {
		t.Fatalf("invalid recorded PID: %q %v", b, err)
	}
	probe := syscall.Kill(pid, 0)
	if errors.Is(probe, syscall.ESRCH) {
		return
	}
	_, digest, err := resourceadmission.ReadPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	claims, err := resourceadmission.Status(ctx, state, digest)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].State != "quarantined" {
		t.Fatalf("recorded grandchild PID %d may remain (probe %v) without quarantine: %+v", pid, probe, claims)
	}
}

// expireWhenFileWritten is an execution context whose limit expires, with the
// same context.DeadlineExceeded error as context.WithTimeout, once path holds
// content. backstop still expires it if that never happens, and a done parent
// ends it with the parent's error.
type expireWhenFileWritten struct {
	context.Context
	done chan struct{}
	stop chan struct{}
	once sync.Once
	err  error
}

func newExpireWhenFileWritten(parent context.Context, path string, backstop time.Duration) (context.Context, context.CancelFunc) {
	c := &expireWhenFileWritten{Context: parent, done: make(chan struct{}), stop: make(chan struct{})}
	go func() {
		limit := time.NewTimer(backstop)
		defer limit.Stop()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-parent.Done():
				c.finish(parent.Err())
				return
			case <-c.stop:
				c.finish(context.Canceled)
				return
			case <-limit.C:
				c.finish(context.DeadlineExceeded)
				return
			case <-tick.C:
				if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
					c.finish(context.DeadlineExceeded)
					return
				}
			}
		}
	}()
	return c, func() { c.once.Do(func() { close(c.stop) }) }
}

func (c *expireWhenFileWritten) finish(err error) {
	c.err = err
	close(c.done)
}

func (c *expireWhenFileWritten) Done() <-chan struct{} { return c.done }

func (c *expireWhenFileWritten) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}
