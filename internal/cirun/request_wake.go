package cirun

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// The scheduler opts in by provisioning a private directory. Publish a
// coalesced hint only after intake has settled and released the store lock.
// The marker carries no request data and grants no permission to run.
func (s RequestStore) notifyScheduler() error {
	path := filepath.Join(s.Dir, "wake")
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := checkPrivateDir(info); err != nil {
		return err
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	opened, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errors.New("scheduler directory changed")
	}
	f, err := dir.OpenFile("pending", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		prior, statErr := dir.Lstat("pending")
		// The consumer may already have removed the marker before this check.
		if errors.Is(statErr, fs.ErrNotExist) || (statErr == nil && prior.Mode().IsRegular() && prior.Size() == 0 && fileOwned(prior)) {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	return f.Close()
}
