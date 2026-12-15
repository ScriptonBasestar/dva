//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Simulate two checkout masks without changing the process-wide umask.
// Git ignores 0600 vs 0644, but the consumer of the receipt must not.
func TestQueueJoinRequiresMatchingInputPermissions(t *testing.T) {
	f := newQueueFixture(t)
	other := f.worktree(t)
	ctx := context.Background()
	opts := f.options("true")
	leader, err := RunQueued(ctx, opts, f.request(f.root, 30*time.Second))
	if err != nil || leader.Status != "succeeded" {
		t.Fatalf("leader: %v %v", leader.Status, err)
	}
	held, _, err := waitLock(ctx, f.state, "flight", "permission")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	opts.Root = other
	profile, err := resolvedProfileDigest(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, flightRecord{State: "done", Receipt: filepath.Join(f.state, leader.ID+".json"), Profile: profile}); err != nil {
		t.Fatal(err)
	}
	req := f.request(other, 0)
	for _, mode := range []os.FileMode{0o600, 0o644, 0o600} {
		if err := os.Chmod(filepath.Join(other, "input"), mode); err != nil {
			t.Fatal(err)
		}
		_, ok, err := joinFlight(ctx, held, other, opts, profile, leader.StartedAt, syncRekey(other, opts, req.Key), leader.Queue.Key)
		if err != nil || ok != (mode == 0o600) {
			t.Fatalf("mode %o: joined=%t err=%v", mode, ok, err)
		}
	}
}
