package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// Drain work trees (dva TASK-639 «작업 트리»): one path per common directory
// under HostRoot()/drain/worktrees, with a pair file <h>.claim that names the
// lease claim guarding it. The pair file, not the request record, decides
// whether a tree a dead drain left may be removed.

var (
	drainTreeName = regexp.MustCompile(`^[0-9a-f]{16}$`)
	drainClaimID  = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

const (
	pairSuffix    = ".claim"
	pairTmpSuffix = ".claim.tmp"
	pairFileLimit = 16 << 10
)

// drainDirs are the drain's private directories and the resource claim
// directory its lease claims live in.
type drainDirs struct {
	Worktrees string
	Claims    string
}

// drainTreeHash is the first 16 hex digits of sha256(common directory).
func drainTreeHash(commonDir string) string {
	sum := sha256.Sum256([]byte(commonDir))
	return hex.EncodeToString(sum[:])[:16]
}

func (d drainDirs) treePath(h string) string { return filepath.Join(d.Worktrees, h) }
func (d drainDirs) pairPath(h string) string { return filepath.Join(d.Worktrees, h+pairSuffix) }

// pairFile is <h>.claim: the claim ID (empty until the lease is held), the
// common directory and the request.
type pairFile struct {
	Nested    bool   `json:"nested,omitempty"`
	ClaimID   string `json:"claim_id"`
	CommonDir string `json:"common_dir"`
	RequestID string `json:"request_id"`
}

// writePair replaces <h>.claim through <h>.claim.tmp, which is opened with
// O_TRUNC rather than O_EXCL so a temporary file a dead drain left between
// write and rename does not block the next write.
func (d drainDirs) writePair(h string, p pairFile) (retErr error) {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := filepath.Join(d.Worktrees, h+pairTmpSuffix)
	f, err := truncatePrivateFile(tmp)
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			_ = os.Remove(tmp)
		}
	}()
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.pairPath(h)); err != nil {
		return err
	}
	dir, err := os.Open(d.Worktrees)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// readPair reads <h>.claim; a missing file is fs.ErrNotExist.
func (d drainDirs) readPair(h string) (pairFile, error) {
	f, err := openPrivateFile(d.pairPath(h), os.O_RDONLY)
	if err != nil {
		return pairFile{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, pairFileLimit+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return pairFile{}, err
	}
	if len(data) > pairFileLimit {
		return pairFile{}, errors.New("pair file too large")
	}
	var p pairFile
	if err := json.Unmarshal(data, &p); err != nil {
		return pairFile{}, fmt.Errorf("pair file: %w", err)
	}
	return p, nil
}

// removable decides from a pair file whether its tree may be removed
// («drain 한 번» 3): no claim ID yet, a claim the machine says ended, or a
// claim that is gone and whose recovery receipt does not say the workload
// may still run. Otherwise the reason it stays.
func (d drainDirs) removable(p pairFile) (bool, string) {
	if p.ClaimID == "" {
		return true, ""
	}
	if !drainClaimID.MatchString(p.ClaimID) {
		return false, "invalid claim ID in pair file"
	}
	live, err := resourceadmission.Liveness(d.Claims, p.ClaimID)
	switch {
	case err == nil && live.Ended:
		return true, ""
	case err == nil:
		return false, "claim " + p.ClaimID + " has not ended: " + live.Reason
	case !errors.Is(err, fs.ErrNotExist):
		return false, "claim " + p.ClaimID + ": " + err.Error()
	}
	allowed, err := resourceadmission.RecoveryReceiptAllowsRemoval(d.Claims, p.ClaimID)
	if err != nil {
		return false, "recovery receipt of claim " + p.ClaimID + ": " + err.Error()
	}
	if !allowed {
		return false, "claim " + p.ClaimID + " was recovered with workload_state unknown"
	}
	return true, ""
}

// drainGit runs git with GIT_* stripped and LC_ALL=C (requestGit).
func drainGit(ctx context.Context, args ...string) error {
	_, err := requestGitOutput(ctx, "", args...)
	return err
}

// reachable is 4.1's pre-check: the common directory exists and the head
// commit is in it.
func reachable(ctx context.Context, commonDir, head string) bool {
	if info, err := os.Stat(commonDir); err != nil || !info.IsDir() {
		return false
	}
	return drainGit(ctx, "--git-dir="+commonDir, "cat-file", "-e", head+"^{commit}") == nil
}

// addTree checks the head out detached at path without the requester's hooks
// and with LFS content required («작업 트리» 만들기).
func addTree(ctx context.Context, commonDir, path, head string) error {
	return drainGit(ctx,
		"-c", "core.hooksPath=/dev/null",
		"-c", "filter.lfs.required=true",
		"-c", "filter.lfs.smudge=git-lfs smudge -- %f",
		"-c", "filter.lfs.process=git-lfs filter-process",
		"--git-dir="+commonDir, "worktree", "add", "--force", "--force", "--detach", path, head)
}

// sparseCheckout reports core.sparseCheckout in the new tree; git config
// exits 1 for an unset key, which is false.
func sparseCheckout(ctx context.Context, path string) (bool, error) {
	cmd := requestGit(ctx, path, "config", "--type=bool", "core.sparseCheckout")
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// removeTree removes the tree at <h> and then its pair file
// («작업 트리» 지우기). git removes a registered tree, locked included; when
// the common directory is gone or git cannot remove an existing path, a
// removable tree is removed directly and its registration is left for the
// next add's --force --force. A missing pair file means the tree was never
// registered, so it is removed directly. It returns the reason when the tree
// and its pair file stay.
func (d drainDirs) removeTree(ctx context.Context, h string) string {
	path := d.treePath(h)
	p, err := d.readPair(h)
	if errors.Is(err, fs.ErrNotExist) {
		if err := d.removeDirect(path); err != nil {
			return err.Error()
		}
		return ""
	}
	if err != nil {
		return err.Error()
	}
	ok, reason := d.removable(p)
	if !ok {
		return reason
	}
	gitErr := errors.New("no common directory")
	if info, err := os.Stat(p.CommonDir); p.CommonDir != "" && err == nil && info.IsDir() {
		checkout := path
		if p.Nested {
			info, err := os.Lstat(path)
			if err == nil && !info.IsDir() {
				return "invalid nested workspace"
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err.Error()
			}
			checkout = filepath.Join(path, ".source")
			if child, err := os.Lstat(checkout); err == nil && !child.IsDir() {
				return "invalid nested checkout"
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err.Error()
			}
		}
		gitErr = drainGit(ctx, "--git-dir="+p.CommonDir, "worktree", "remove", "--force", "--force", checkout)
	}
	if gitErr != nil || p.Nested {
		if err := d.removeDirect(path); err != nil {
			return fmt.Sprintf("git worktree remove: %v; direct remove: %v", gitErr, err)
		}
	}
	if err := os.Remove(d.pairPath(h)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "pair file: " + err.Error()
	}
	return ""
}

// removeDirect removes a tree without git: path must be a directory, not a
// symlink, directly under the drain work tree directory. Owner write is added
// to every directory below it first, symlinks not followed, so a read-only
// Go module cache does not stop it. A missing path is already removed.
func (d drainDirs) removeDirect(path string) error {
	if filepath.Dir(filepath.Clean(path)) != filepath.Clean(d.Worktrees) {
		return fmt.Errorf("%s is not directly under %s", path, d.Worktrees)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is not a directory", path)
	}
	_ = filepath.WalkDir(path, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if info, err := e.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
			_ = os.Chmod(p, info.Mode().Perm()|0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}
