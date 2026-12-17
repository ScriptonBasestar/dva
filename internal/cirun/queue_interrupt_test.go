//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSupersedeRunningAndLostRecovery(t *testing.T) {
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: feedback\n      queue_supersede_pending: true\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	if err := runGit(f.root, "branch", "-M", "develop"); err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, f.root+"/src/input", "first")
	commitIntakeFixture(t, f.root, "first")
	old := f.submit(t, IntakeRequest{CheckDirty: true, QueueIntent: QueueIntent{QueuePurpose: "optional"}}).Record
	if _, err := f.store.markRunning(old.ID, "lease", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, f.root+"/src/input", "second")
	commitIntakeFixture(t, f.root, "second")
	next := f.submit(t, IntakeRequest{CheckDirty: true, QueueIntent: QueueIntent{QueuePurpose: "optional"}}).Record
	n, err := f.store.SupersedeRunning(context.Background(), next.ID)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	updated, err := f.store.Get(old.ID)
	if err != nil || updated.State != RequestRunning || updated.InterruptBy != next.ID {
		t.Fatalf("old=%+v err=%v", updated, err)
	}
	lost, err := f.store.recoverLost(3, time.Now(), true)
	if err != nil || len(lost) != 1 || lost[0].State != RequestUnknown {
		t.Fatalf("lost=%+v err=%v", lost, err)
	}
}
