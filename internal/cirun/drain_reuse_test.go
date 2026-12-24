//go:build darwin || linux

package cirun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDrainReuseChangesOnlyPinnedPaths(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	buildIntakeRepo(t, root, map[string]string{"src/keep": "kept", "src/delete": "old", "src/other": "old"})
	d := newTestDrainDirs(t)
	rec := QueueRequestRecord{CommonDir: filepath.Join(root, ".git"), Head: headOf(t, root)}
	h := drainTreeHash(rec.CommonDir)
	tree := d.treePath(h)
	checkout := func() {
		t.Helper()
		if err := d.writePair(h, pairFile{CommonDir: rec.CommonDir}); err != nil {
			t.Fatal(err)
		}
		if err := d.checkout(ctx, rec, tree, false); err != nil {
			t.Fatal(err)
		}
	}
	checkout()
	file := filepath.Join(tree, "src/keep")
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	slot := d.slot(ctx, rec)
	if slot == nil {
		t.Skip("Git cannot evaluate attributes for a pinned source")
	}
	slot.snapshot(tree)
	if err := os.Chtimes(file, time.Unix(123, 0), time.Unix(123, 0)); err != nil {
		t.Fatal(err)
	}
	slot.park(tree)
	if _, err := os.Stat(file); err != nil {
		t.Fatal("parked timestamp mutation")
	}
	if err := os.Chtimes(file, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	slot.park(tree)
	if err := runGit(root, "config", "core.symlinks", "false"); err != nil {
		t.Fatal(err)
	}
	if d.slot(ctx, rec) != nil {
		t.Fatal("reused disabled symlinks")
	}
	if err := runGit(root, "config", "core.symlinks", "true"); err != nil {
		t.Fatal(err)
	}
	if why := d.removeTree(ctx, h); why != "" {
		t.Fatal(why)
	}
	writeTreeFile(t, filepath.Join(root, "src/other"), "new")
	if err := os.Remove(filepath.Join(root, "src/delete")); err != nil {
		t.Fatal(err)
	}
	commitIntakeFixture(t, root, "change")
	rec.Head = headOf(t, root)
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "post-index-change"), []byte("#!/bin/sh\ntouch hook-ran\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "config", "core.hooksPath", hooks); err != nil {
		t.Fatal(err)
	}
	checkout()
	if _, err := os.Lstat(filepath.Join(tree, "hook-ran")); !os.IsNotExist(err) {
		t.Fatalf("checkout ran hook: %v", err)
	}
	if err := runGit(root, "config", "core.hooksPath", os.DevNull); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged path not reused: %v", err)
	}
	if out, err := requestGitOutput(ctx, tree, "status", "--porcelain", "--ignored"); err != nil || out != "" || headOf(t, tree) != rec.Head {
		t.Fatalf("wrong checkout: %q %v", out, err)
	}
	if out, err := requestGitOutput(ctx, tree, "rev-parse", "--abbrev-ref", "HEAD"); err != nil || strings.TrimSpace(out) != "HEAD" {
		t.Fatalf("not detached: %s %v", out, err)
	}
}

func TestDrainSlotRejectsContaminationAndQuarantine(t *testing.T) {
	for _, kind := range []string{"ignored", "replacement", "hardlink", "quarantine", "valid"} {
		t.Run(kind, func(t *testing.T) {
			d := newDrainFixtureWith(t, map[string]string{".gitignore": "secret\n"})
			d.stubRun(t, "succeeded", kind == "quarantine")
			doc := d.drain(t, t.Context())
			slot := d.paths.dirs().slot(t.Context(), d.rec)
			if slot == nil {
				t.Skip("Git cannot evaluate pinned attributes")
			}
			root := filepath.Join(slot.dir, d.rec.Head)
			file := filepath.Join(root, "src/input")
			if kind == "quarantine" {
				if _, err := os.Stat(file); !os.IsNotExist(err) || len(doc.Retained) == 0 && doc.State != DrainSelfQuarantined {
					t.Fatalf("quarantine: %+v %v", doc, err)
				}
				return
			}
			if !slot.matches("src", root) {
				t.Fatalf("missing reusable directory: %+v", doc)
			}
			switch kind {
			case "ignored":
				writeTreeFile(t, filepath.Join(root, "src/secret"), "private")
			case "replacement":
				writeTreeFile(t, file, "bad\n")
			case "hardlink":
				if err := os.Link(file, filepath.Join(t.TempDir(), "alias")); err != nil {
					t.Fatal(err)
				}
			}
			if slot.matches("src", root) != (kind == "valid") {
				t.Fatal("incorrect reuse decision")
			}
		})
	}
}
