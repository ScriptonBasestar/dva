//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// retainRequestTree leaves a tree at the request's own path whose pair file
// names a gone claim with a receipt of another schema: cleanup cannot prove
// the workload ended, so the tree stays.
func (d *drainFixture) retainRequestTree(t *testing.T) string {
	t.Helper()
	if err := makeDrainDirs(d.paths); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(d.paths.Claims, 0o700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	receipt := filepath.Join(d.paths.Claims, id+".recovery-receipt")
	writeIntakeFile(t, receipt, `{"schema":"other/1","evidence_base64":"e30="}`)
	if err := os.Chmod(receipt, 0o400); err != nil {
		t.Fatal(err)
	}
	dirs := d.paths.dirs()
	h := drainTreeHash(d.rec.CommonDir)
	if err := os.Mkdir(dirs.treePath(h), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := dirs.writePair(h, pairFile{ClaimID: id, CommonDir: d.rec.CommonDir, RequestID: d.rec.ID}); err != nil {
		t.Fatal(err)
	}
	return dirs.treePath(h)
}

// retainOtherTree leaves a tree of another repository whose pair file has an
// invalid claim ID.
func (d *drainFixture) retainOtherTree(t *testing.T) string {
	t.Helper()
	if err := makeDrainDirs(d.paths); err != nil {
		t.Fatal(err)
	}
	dirs := d.paths.dirs()
	h := "ffffffffffffffff"
	if h == drainTreeHash(d.rec.CommonDir) {
		t.Fatal("the other tree collides with the request's tree")
	}
	if err := os.Mkdir(dirs.treePath(h), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := dirs.writePair(h, pairFile{ClaimID: "not-hex", CommonDir: d.rec.CommonDir}); err != nil {
		t.Fatal(err)
	}
	return dirs.treePath(h)
}

func drainPathExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// A tree at the request's path that cleanup kept holds the request
// («drain 한 번» 4.0): the 0 stop becomes worktree_retained (3) with the
// original state as stop_reason, and the attempt line carries why the tree
// stayed. --dry-run shows the same stop and changes nothing.
func TestDrainRetainedRequestTreeStopsWorktreeRetained(t *testing.T) {
	t.Run("drain", func(t *testing.T) {
		d := newDrainFixture(t)
		d.stubRun(t, "succeeded", false)
		tree := d.retainRequestTree(t)
		doc := d.drain(t, context.Background())
		if doc.State != DrainWorktreeRetained || doc.StopReason != DrainDeferred || doc.ExitCode != 3 || d.runCalls != 0 {
			t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
		}
		if len(doc.Retained) != 1 || doc.Retained[0].Path != tree || !strings.Contains(doc.Retained[0].Reason, "unknown schema") {
			t.Fatalf("retained = %+v", doc.Retained)
		}
		rec := d.record(t)
		if len(rec.DrainAttempts) == 0 {
			t.Fatalf("no drain attempt recorded: %+v", rec)
		}
		last := rec.DrainAttempts[len(rec.DrainAttempts)-1]
		if rec.State != RequestPending || rec.Attempts != 0 || last.Reason != ReasonWorktreeRetained || !strings.Contains(last.Detail, "unknown schema") {
			t.Fatalf("record = %+v", rec)
		}
		if !drainPathExists(t, tree) {
			t.Fatal("the retained tree was removed")
		}
	})
	t.Run("dry run", func(t *testing.T) {
		d := newDrainFixture(t)
		d.stubRun(t, "succeeded", false)
		tree := d.retainRequestTree(t)
		d.opts.DryRun = true
		doc := d.drain(t, context.Background())
		if doc.State != DrainWorktreeRetained || doc.StopReason != DrainDeferred || doc.ExitCode != 3 || len(doc.Candidates) != 1 || doc.Candidates[0].Decision != ReasonWorktreeRetained {
			t.Fatalf("document = %+v", doc)
		}
		if rec := d.record(t); rec.State != RequestPending || len(rec.DrainAttempts) != 0 {
			t.Fatalf("record after a dry run = %+v", rec)
		}
		if !drainPathExists(t, tree) || drainPathExists(t, d.paths.State) {
			t.Fatalf("dry run: tree kept %v, CI state directory made %v", drainPathExists(t, tree), drainPathExists(t, d.paths.State))
		}
	})
}

// A tree cleanup keeps turns the drain's 0 stop into worktree_retained even
// when the requests themselves ran: idle in a drain, ready in --dry-run.
func TestDrainCleanupRetainedTreeTurnsTheStop(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dryRun bool
		reason string
		ran    int
	}{
		{"drain", false, DrainIdle, 1},
		{"dry run", true, DrainReady, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDrainFixture(t)
			d.stubRun(t, "succeeded", false)
			tree := d.retainOtherTree(t)
			d.opts.DryRun = tc.dryRun
			doc := d.drain(t, context.Background())
			if doc.State != DrainWorktreeRetained || doc.StopReason != tc.reason || doc.ExitCode != 3 || doc.Processed.Ran != tc.ran || d.runCalls != tc.ran {
				t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
			}
			if len(doc.Retained) != 1 || doc.Retained[0].Path != tree || doc.Retained[0].Reason != "invalid claim ID in pair file" {
				t.Fatalf("retained = %+v", doc.Retained)
			}
			if !drainPathExists(t, tree) {
				t.Fatal("the retained tree was removed")
			}
		})
	}
}

// A work tree git cannot check out because the LFS filter fails is
// worktree_add_failed: unknown, counted, pending again below max_attempts (3
// in the fixture schedule) and unknown at it. No tree is left.
func TestDrainLFSFailureIsWorktreeAddFailed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := newDrainFixtureWith(t, map[string]string{
		".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n",
		"a.bin":          "payload\n",
	})
	d.stubRun(t, "succeeded", false)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for attempt := 1; attempt <= 3; attempt++ {
		doc := d.drain(t, context.Background())
		rec := d.record(t)
		want, wantDoc := RequestPending, DrainDeferred
		if attempt == 3 {
			want, wantDoc = RequestUnknown, DrainIdle
		}
		if doc.State != wantDoc || d.runCalls != 0 {
			t.Fatalf("drain %d: document = %+v, runs %d", attempt, doc, d.runCalls)
		}
		if rec.State != want || rec.Attempts != attempt || rec.Reason != ReasonWorktreeAddFailed || rec.LastDrainReason() != ReasonWorktreeAddFailed {
			t.Fatalf("drain %d: record = %+v", attempt, rec)
		}
		if entries := d.treeEntries(t); len(entries) != 0 {
			t.Fatalf("drain %d left %v", attempt, entries)
		}
	}
}

// A repository with core.sparseCheckout set is skipped sparse_checkout and
// leaves no tree.
func TestDrainSparseCheckoutIsSkipped(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	if err := runGit(d.root, "config", "core.sparseCheckout", "true"); err != nil {
		t.Fatal(err)
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainIdle || doc.Processed.Skipped != 1 || d.runCalls != 0 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	if rec := d.record(t); rec.State != RequestSkipped || rec.Reason != ReasonSparseCheckout {
		t.Fatalf("record = %+v", rec)
	}
	if entries := d.treeEntries(t); len(entries) != 0 {
		t.Fatalf("sparse checkout left %v", entries)
	}
}

// requireStoreErrorUntouched checks a store_error stop that ran nothing and
// left the request pending with no attempt, no claim and no tree.
func (d *drainFixture) requireStoreErrorUntouched(t *testing.T, doc DrainDocument, detail string) {
	t.Helper()
	if doc.State != DrainStoreError || doc.ExitCode != 5 || !strings.Contains(doc.Detail, detail) || d.runCalls != 0 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" {
		t.Fatalf("record = %+v", rec)
	}
	for _, e := range d.treeEntries(t) {
		if e.IsDir() {
			t.Fatalf("tree %s left after the store error", e.Name())
		}
	}
}

// A run root the drain cannot resolve is its own work tree gone: drain state
// on disk, store_error (5), not config_error. The host sample 4.3 takes after
// the head config was read removes the tree under the drain.
func TestDrainUnresolvableRunRootIsStoreError(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	tree := d.paths.dirs().treePath(drainTreeHash(d.rec.CommonDir))
	sampleHost = func() HostSample {
		if _, err := os.Lstat(tree); err == nil {
			if err := os.RemoveAll(tree); err != nil {
				t.Error(err)
			}
		}
		return idleHost
	}
	doc := d.drain(t, context.Background())
	d.requireStoreErrorUntouched(t, doc, "canonicalize ci root")
}

// A pending flight record the drain cannot write is store_error (5).
func TestDrainFlightRecordWriteFailureIsStoreError(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	drainWriteFlight = func(*os.File, flightRecord) error { return errors.New("record ci flight: disk full") }
	doc := d.drain(t, context.Background())
	d.requireStoreErrorUntouched(t, doc, "record ci flight")
}

// A flight lock that cannot be opened is CI state the drain cannot write:
// store_error (5), not join_check_error, with the request untouched.
func TestDrainFlightLockOpenFailureIsStoreError(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	if err := os.MkdirAll(lockPath(d.paths.State, "flight", d.rec.Key), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainStoreError || doc.ExitCode != 5 || !strings.Contains(doc.Detail, "flight lock") || d.runCalls != 0 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" {
		t.Fatalf("record = %+v", rec)
	}
	for _, e := range d.treeEntries(t) {
		if e.IsDir() {
			t.Fatalf("tree %s left after the store error", e.Name())
		}
	}
}
