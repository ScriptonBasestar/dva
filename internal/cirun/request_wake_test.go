//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSchedulerWakeOnNewRequestOnly(t *testing.T) {
	f := newIntakeFixture(t, nil)
	dir := filepath.Join(f.store.Dir, "wake")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := f.recorded(t, IntakeRequest{}).ID
	path := filepath.Join(dir, "pending")
	first, err := os.Lstat(path)
	if err != nil || !first.Mode().IsRegular() || first.Size() != 0 || first.Mode().Perm() != 0600 {
		t.Fatalf("marker %v: %v", first, err)
	}
	if err := f.store.notifyScheduler(); err != nil {
		t.Fatal(err)
	}
	if again, err := os.Lstat(path); err != nil || !os.SameFile(first, again) {
		t.Fatalf("did not coalesce: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := f.submit(t, IntakeRequest{CheckDirty: true}); got.Intake != IntakeLive || got.Record == nil || got.Record.ID != id {
		t.Fatalf("join: %+v", got)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected wake on join: %v", err)
	}
}

func TestSchedulerWakeIsOptional(t *testing.T) {
	f := newIntakeFixture(t, nil)
	dir := filepath.Join(f.store.Dir, "wake")
	if err := f.store.notifyScheduler(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.store.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	got := f.submit(t, IntakeRequest{CheckDirty: true})
	if got.Intake != IntakeRecorded || !slices.Contains(got.Warnings, IntakeWarningWakeFailed) {
		t.Fatalf("expected accepted request with warning: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(target, "pending")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unsafe wake: %v", err)
	}
}
