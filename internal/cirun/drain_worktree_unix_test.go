//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func newTestDrainDirs(t *testing.T) drainDirs {
	t.Helper()
	root := t.TempDir()
	d := drainDirs{Worktrees: filepath.Join(root, "worktrees"), Claims: filepath.Join(root, "claims")}
	for _, dir := range []string{d.Worktrees, d.Claims} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

const testHash = "0123456789abcdef"

func TestDrainTreeHash(t *testing.T) {
	h := drainTreeHash("/repo/.git")
	if !drainTreeName.MatchString(h) || h == drainTreeHash("/other/.git") {
		t.Fatalf("drainTreeHash = %q", h)
	}
}

func TestPairFileSurvivesLeftoverTmp(t *testing.T) {
	d := newTestDrainDirs(t)
	if err := os.WriteFile(filepath.Join(d.Worktrees, testHash+pairTmpSuffix), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := pairFile{ClaimID: strings.Repeat("a", 32), CommonDir: "/r/.git", RequestID: "20261205T010203Z-0123abcd"}
	if err := d.writePair(testHash, want); err != nil {
		t.Fatalf("a leftover tmp blocked the write: %v", err)
	}
	got, err := d.readPair(testHash)
	if err != nil || got != want {
		t.Fatalf("readPair = %+v, %v", got, err)
	}
	info, err := os.Lstat(d.pairPath(testHash))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("pair file mode = %v, %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(d.Worktrees, testHash+pairTmpSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the tmp file must be renamed away: %v", err)
	}
}

func TestDrainRemovable(t *testing.T) {
	d := newTestDrainDirs(t)
	if ok, _ := d.removable(pairFile{}); !ok {
		t.Fatal("an empty claim ID (died before admission) is removable")
	}
	if ok, reason := d.removable(pairFile{ClaimID: "../x"}); ok || reason == "" {
		t.Fatal("a malformed claim ID must be retained")
	}
	// A claim gone without a recovery receipt (Complete) is removable.
	if ok, reason := d.removable(pairFile{ClaimID: strings.Repeat("b", 32)}); !ok {
		t.Fatalf("a gone claim without a receipt must be removable: %s", reason)
	}
}

func TestPlanCleanupLooksOnlyAtDrainNames(t *testing.T) {
	d := newTestDrainDirs(t)
	other := filepath.Join(d.Worktrees, "notes")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	noPair := "1111111111111111"
	badClaim := "2222222222222222"
	for _, h := range []string{noPair, badClaim} {
		if err := os.Mkdir(d.treePath(h), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.writePair(badClaim, pairFile{ClaimID: "not-hex"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Worktrees, testHash+pairTmpSuffix), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := d.planCleanup()
	if err != nil {
		t.Fatal(err)
	}
	if retained := d.plannedRetained(items); len(retained) != 1 || retained[0].Path != d.treePath(badClaim) {
		t.Fatalf("plannedRetained = %+v", retained)
	}
	if _, err := os.Lstat(d.treePath(noPair)); err != nil {
		t.Fatal("planning must not remove anything")
	}
	retained := d.applyCleanup(context.Background(), items)
	if len(retained) != 1 || retained[0].Path != d.treePath(badClaim) {
		t.Fatalf("applyCleanup retained %+v", retained)
	}
	for path, gone := range map[string]bool{d.treePath(noPair): true, filepath.Join(d.Worktrees, testHash+pairTmpSuffix): true, other: false, d.treePath(badClaim): false, d.pairPath(badClaim): false} {
		_, err := os.Lstat(path)
		if gone != errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: gone = %v, want %v", path, !gone, gone)
		}
	}
}

func TestRemoveDirectHandlesReadOnlyAndRefusesOthers(t *testing.T) {
	d := newTestDrainDirs(t)
	tree := d.treePath(testHash)
	ro := filepath.Join(tree, "pkg", "mod")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ro, "f"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{ro, filepath.Dir(ro)} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.removeDirect(tree); err != nil {
		t.Fatalf("removeDirect of a read-only tree: %v", err)
	}
	if _, err := os.Lstat(tree); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the tree must be gone")
	}
	target := t.TempDir()
	link := d.treePath("3333333333333333")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := d.removeDirect(link); err == nil {
		t.Fatal("a symlink must not be removed")
	}
	if err := d.removeDirect(target); err == nil {
		t.Fatal("a path outside the drain work trees must not be removed")
	}
}

// gitRepo makes a repository with one commit and returns its common
// directory and head.
func gitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := requestGitOutput(context.Background(), dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "a")
	return filepath.Join(dir, ".git"), run("rev-parse", "HEAD")
}

func TestDrainTreeAddSparseAndRemove(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	d := newTestDrainDirs(t)
	common, head := gitRepo(t)
	h := drainTreeHash(common)
	if !reachable(ctx, common, head) || reachable(ctx, common, strings.Repeat("0", 40)) || reachable(ctx, filepath.Join(common, "gone"), head) {
		t.Fatal("reachable must see the head only in an existing common directory")
	}
	if err := d.writePair(h, pairFile{CommonDir: common}); err != nil {
		t.Fatal(err)
	}
	if err := addTree(ctx, common, d.treePath(h), head); err != nil {
		t.Fatal(err)
	}
	if sparse, err := sparseCheckout(ctx, d.treePath(h)); err != nil || sparse {
		t.Fatalf("sparseCheckout = %v, %v", sparse, err)
	}
	if reason := d.removeTree(ctx, h); reason != "" {
		t.Fatalf("removeTree: %s", reason)
	}
	for _, path := range []string{d.treePath(h), d.pairPath(h)} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s must be gone", path)
		}
	}
	// A dead drain's registration is overwritten by the next add.
	if err := addTree(ctx, common, d.treePath(h), head); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(d.treePath(h)); err != nil {
		t.Fatal(err)
	}
	if err := addTree(ctx, common, d.treePath(h), head); err != nil {
		t.Fatalf("a stale registration blocked add: %v", err)
	}
}
