//go:build darwin || linux

package cirun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueInputPreparationUnderLease(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		t.Run(fmt.Sprintf("uncertain=%t", uncertain), func(t *testing.T) {
			f := newHeldFixture(t)
			opts := f.options(f.lease(t))
			opts.Profile.Steps[0].Run = `test "$DVA_CI_FRESH" = 1`
			called := false
			opts.prepareSiblings = func(ctx context.Context) error {
				called = true
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("missing profile deadline")
				}
				tracker, ok := ctx.Value(resourceCleanupKey{}).(*resourceCleanupTracker)
				if !ok || tracker.lease != opts.HeldLease.Lease {
					t.Fatal("missing lease tracker")
				}
				return runInputCheckout(ctx, requestGit(context.WithoutCancel(ctx), "", "--version"))
			}
			ctx := context.WithValue(t.Context(), resourceCleanupProbeKey{}, func(int) bool { return !uncertain })
			r, err := Run(ctx, opts)
			if !called || !r.Fresh || r.CleanupUncertain != uncertain || (err != nil) != uncertain || stepStarted(r) == uncertain {
				t.Fatalf("called=%t fresh=%t cleanup=%t steps=%v err=%v", called, r.Fresh, r.CleanupUncertain, r.Steps, err)
			}
		})
	}
}

func TestQueueInputContract(t *testing.T) {
	oid := strings.Repeat("a", 40)
	for _, raw := range []string{
		`{"schema":"ci-inputs/1","siblings":{}}`,
		`{"schema":"ci-inputs/1","siblings":{"../bad":"` + oid + `"}}`,
		`{"schema":"ci-inputs/1","siblings":{"lib":"main"}}`,
		`{"schema":"ci-inputs/1","siblings":{"lib":"bad","lib":"` + oid + `"}}`,
		`{"schema":"ci-inputs/1","siblings":{"lib":"` + oid + `"},"extra":true}`,
	} {
		if _, err := parseInputs([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestQueueInputsUsePinnedFiles(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	rawCommon, _ := gitRepo(t)
	source := filepath.Dir(rawCommon)
	// Exercise an aliased checkout even on hosts where TMPDIR is canonical.
	// Intake records the resolved common directory, not the caller's spelling.
	alias := filepath.Join(t.TempDir(), "source")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	common, top, rel, err := KeyLocation(ctx, alias)
	if err != nil || rel != "." || top != filepath.Dir(common) || top == alias {
		t.Fatalf("queue location: %q %q %q %v", common, top, rel, err)
	}
	if got := InspectQueueInputs(ctx, alias); got != nil {
		t.Fatal(got)
	}
	libCommon, oid := gitRepo(t)
	lib := filepath.Join(filepath.Dir(source), "demo-shared")
	if err := os.Rename(filepath.Dir(libCommon), lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(lib, filepath.Dir(libCommon)); err != nil {
			t.Error(err)
		}
	})
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(lib, "a.txt"), "dirty")
	lock := filepath.Join(source, inputLock)
	write(lock, fmt.Sprintf(`{"schema":"ci-inputs/1","siblings":{"demo-shared":"%s"}}`, oid))
	if got := InspectQueueInputs(ctx, alias); got == nil || !got.Ready {
		t.Fatalf("plan: %+v", got)
	}
	if err := runGit(source, "add", inputLock); err != nil {
		t.Fatal(err)
	}
	if err := runGit(source, "-c", "user.name=test", "-c", "user.email=t@example.invalid", "commit", "-qm", "lock"); err != nil {
		t.Fatal(err)
	}
	head, err := requestGitOutput(ctx, source, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(lock, "{}")
	if got := InspectQueueInputs(ctx, alias); got == nil || got.Ready {
		t.Fatal(got)
	}
	rec := QueueRequestRecord{CommonDir: common, RelPath: rel, Head: strings.TrimSpace(head)}
	q, err := queuedInputs(ctx, rec)
	if err != nil || q == nil {
		t.Fatalf("lock: %+v %v", q, err)
	}
	d := newTestDrainDirs(t)
	h := drainTreeHash(common)
	workspace := d.treePath(h)
	if err := d.writePair(h, pairFile{CommonDir: common, Nested: true}); err != nil {
		t.Fatal(err)
	}
	if err := addTree(ctx, common, filepath.Join(workspace, ".source"), rec.Head); err != nil {
		t.Fatal(err)
	}
	if err := q.materialize(ctx, common, workspace); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "demo-shared", "a.txt"))
	if err != nil || string(data) != "a\n" {
		t.Fatalf("sibling: %q %v", data, err)
	}
	if why := d.removeTree(ctx, h); why != "" {
		t.Fatal(why)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Fatalf("workspace still present: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(lib, "a.txt"))
	if err != nil || string(data) != "dirty" {
		t.Fatalf("changed original: %q %v", data, err)
	}
}
