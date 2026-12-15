//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCIWorktreeUseBlocksReclaimAndAllowsSharedRuns(t *testing.T) {
	primary := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "ci@example.invalid"}, {"config", "user.name", "CI Test"}, {"commit", "--allow-empty", "-m", "fixture"}} {
		if err := concurrentGit(primary, args...); err != nil {
			t.Fatalf("git fixture %v: %v", args, err)
		}
	}
	linked := filepath.Join(t.TempDir(), "linked")
	if err := concurrentGit(primary, "worktree", "add", "--detach", linked, "HEAD"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = concurrentGit(primary, "worktree", "remove", "--force", linked) })
	nested := filepath.Join(linked, "child")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	releaseA, err := acquireCIWorktree(linked)
	if err != nil {
		t.Fatal(err)
	}
	releaseB, err := acquireCIWorktree(nested)
	if err != nil {
		releaseA()
		t.Fatal(err)
	}
	reclaimer, err := os.Open(linked)
	if err != nil {
		t.Fatal(err)
	}
	defer reclaimer.Close()
	if err := tryLock(reclaimer); err == nil {
		_ = unlock(reclaimer)
		t.Fatal("exclusive reclaim succeeded during shared use")
	}
	releaseA()
	if err := tryLock(reclaimer); err == nil {
		_ = unlock(reclaimer)
		t.Fatal("exclusive reclaim succeeded while nested use remained")
	}
	releaseB()
	if err := tryLock(reclaimer); err != nil {
		t.Fatalf("reclaim after release: %v", err)
	}
	defer unlock(reclaimer)
	if _, err := acquireCIWorktree(linked); err == nil || !strings.Contains(err.Error(), "reclaimed") {
		t.Fatalf("CI admitted during reclaim: %v", err)
	}
	if _, err := Run(context.Background(), Options{Root: linked, ProfileName: "dev", Profile: config.CIProfile{}}); err == nil || !strings.Contains(err.Error(), "reclaimed") {
		t.Fatalf("Run admitted during reclaim: %v", err)
	}
	if _, err := RunQueued(context.Background(), Options{Root: linked}, QueueRequest{}); err == nil || !strings.Contains(err.Error(), "reclaimed") {
		t.Fatalf("queue admitted during reclaim: %v", err)
	}
	t.Setenv("DVA_RESOURCE_POLICY", "/unused")
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv(parentRunEnv, "")
	if _, err := RunDirect(context.Background(), Options{Root: linked, ProfileName: "dev", Profile: config.CIProfile{Timeout: "1m"}, Env: []string{}}, KeySource{}); err == nil || !strings.Contains(err.Error(), "reclaimed") {
		t.Fatalf("direct CI admitted during reclaim: %v", err)
	}
	marker := filepath.Join(linked, ".git")
	saved := filepath.Join(linked, ".git.saved")
	if err := os.Rename(marker, saved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(saved, marker) })
	if _, err := acquireCIWorktree(linked); err == nil || !strings.Contains(err.Error(), "reclaimed") {
		t.Fatalf("CI admitted after marker removal: %v", err)
	}
}

func TestCIWorktreeUseIgnoresOrdinaryDirectories(t *testing.T) {
	root := t.TempDir()
	release, err := acquireCIWorktree(root)
	if err != nil {
		t.Fatalf("ordinary root should not use a worktree lock: %v", err)
	}
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := tryLock(dir); err != nil {
		t.Fatalf("ordinary root retained a lock: %v", err)
	}
	defer unlock(dir)
	release()
}
