// Package statedir resolves DVA's per-user state root under the ScriptonBasestar
// group directory (<state>/sb/dva). A user who still has the earlier <state>/dva
// directory keeps using it. Resolving a path never creates, moves or links
// anything, so a command that only reads state changes nothing.
package statedir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
)

const (
	// Group is the shared ScriptonBasestar tool group directory name.
	Group = "sb"
	// Tool is DVA's directory name inside the group.
	Tool = "dva"
)

// XDGRoot returns the state root under $XDG_STATE_HOME, or under ~/.local/state
// when XDG_STATE_HOME is unset.
func XDGRoot() (string, error) {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return RootUnder(base)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return RootUnderHome(home)
}

// RootUnderHome is XDGRoot with an explicit home directory used when
// XDG_STATE_HOME is unset, for callers that accept a home override.
func RootUnderHome(home string) (string, error) {
	return RootUnder(BaseUnderHome(home))
}

// BaseUnderHome returns the state directory shared by every tool:
// $XDG_STATE_HOME, or <home>/.local/state when it is unset. Use it for state
// that is not DVA's own. The depth of a resolved root below this directory
// depends on the layout in use, so the base cannot be derived from the root.
func BaseUnderHome(home string) string {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return base
	}
	return filepath.Join(home, ".local", "state")
}

// HostRoot returns the state root under <uid home>/.local/state. It ignores HOME
// and XDG_STATE_HOME so every session of one UID shares the same host-wide locks.
func HostRoot() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return RootUnder(filepath.Join(u.HomeDir, ".local", "state"))
}

// RootUnder is GroupDir for DVA's own state directory.
func RootUnder(base string) (string, error) {
	return GroupDir(base, Tool)
}

// GroupDir returns <base>/sb/<name>, or the earlier <base>/<name> while that is
// the only directory that exists. A symlink at the earlier path is the alias of
// a completed move and is ignored. When both directories exist the state is
// split, and choosing either would hide the other, so that is an error.
func GroupDir(base, name string) (string, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	legacy := filepath.Join(base, name)
	target := filepath.Join(base, Group, name)
	info, err := os.Lstat(legacy)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.Mode()&fs.ModeSymlink != 0) {
		return target, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect earlier state %s: %w", legacy, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("earlier state %s is not a directory", legacy)
	}
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("both %s and %s exist; merge them manually", legacy, target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("inspect state %s: %w", target, err)
	}
	return legacy, nil
}
