package cirun

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// acquireCIWorktree holds the linked worktree root while CI waits and runs.
// CE reclaims the same directory under an exclusive flock. Primary checkouts,
// ordinary directories and submodule gitfiles do not declare that contract.
func acquireCIWorktree(root string) (func(), error) {
	noop := func() {}
	if root == "" {
		return noop, nil
	}
	path, err := filepath.EvalSymlinks(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return noop, nil // Existing CI root validation reports the missing root.
		}
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	for {
		// Keep this short shared probe through the marker lookup. A reclaimer
		// may have removed .git after obtaining its exclusive directory lock.
		releaseProbe, probeErr := probeCIWorktreeDirectory(path)
		if probeErr != nil {
			return nil, probeErr
		}
		marker := filepath.Join(path, ".git")
		info, statErr := os.Lstat(marker)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			releaseProbe()
			return nil, fmt.Errorf("inspect CI worktree marker: %w", statErr)
		}
		if statErr == nil {
			if info.IsDir() { // Primary checkout, which CE never reclaims.
				releaseProbe()
				return noop, nil
			}
			if info.Mode().IsRegular() {
				linked, checkErr := linkedWorktreeMarker(path, marker)
				if checkErr != nil {
					releaseProbe()
					return nil, checkErr
				}
				if linked {
					lockedRelease, lockErr := lockCIWorktree(path, marker, info)
					releaseProbe()
					return lockedRelease, lockErr
				}
			}
		}
		releaseProbe()
		parent := filepath.Dir(path)
		if parent == path {
			return noop, nil
		}
		path = parent
	}
}

// Ordinary directories do not retain a lock. Ignore unsupported probes so
// non-worktree runs continue on unsupported systems. Contention is different:
// the absent marker might already be removed by an active reclaimer.
func probeCIWorktreeDirectory(path string) (func(), error) {
	noop := func() {}
	f, err := os.Open(path)
	if err != nil {
		return noop, nil
	}
	if err := flockTry(f, false); err != nil {
		_ = f.Close()
		if lockContended(err) {
			return nil, fmt.Errorf("CI worktree directory is being reclaimed: %w", err)
		}
		return noop, nil
	}
	return func() { _ = unlock(f); _ = f.Close() }, nil
}

func linkedWorktreeMarker(root, marker string) (bool, error) {
	f, err := os.Open(marker)
	if err != nil {
		return false, fmt.Errorf("open CI worktree marker: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(f, 4097))
	closeErr := f.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return false, fmt.Errorf("read CI worktree marker: %w", err)
	}
	line := strings.TrimSpace(string(data))
	if len(data) > 4096 || !strings.HasPrefix(line, "gitdir: ") {
		return false, nil
	}
	dir := strings.TrimSpace(strings.TrimPrefix(line, "gitdir: "))
	if dir == "" {
		return false, nil
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return false, fmt.Errorf("inspect CI worktree metadata: %w", err)
	}
	if !info.IsDir() {
		return false, errors.New("CI worktree metadata is not a directory")
	}
	// A linked checkout has a commondir pointer. A submodule gitfile does not.
	common, err := os.Stat(filepath.Join(dir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect CI worktree common directory: %w", err)
	}
	return common.Mode().IsRegular(), nil
}

func lockCIWorktree(root, marker string, markerInfo os.FileInfo) (func(), error) {
	f, err := os.Open(root)
	if err != nil {
		return nil, fmt.Errorf("open CI worktree root: %w", err)
	}
	if err := flockTry(f, false); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("CI worktree is being reclaimed or cannot be locked: %w", err)
	}
	closeLock := func() { _ = unlock(f); _ = f.Close() }
	opened, openedErr := f.Stat()
	current, currentErr := os.Stat(root)
	currentMarker, markerErr := os.Lstat(marker)
	if openedErr != nil || currentErr != nil || markerErr != nil || !os.SameFile(opened, current) || !os.SameFile(markerInfo, currentMarker) {
		closeLock()
		return nil, errors.New("CI worktree changed while acquiring its use lock")
	}
	return closeLock, nil
}
