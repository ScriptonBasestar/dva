//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
)

// Snapshot only the default repository, never its request store. No temporary
// path or hard link survives the first test. Publish only a complete snapshot.
var defaultIntake struct {
	sync.Mutex
	tree fstest.MapFS
}

func copyDefaultIntake(t *testing.T, root string) {
	t.Helper()
	defaultIntake.Lock()
	defer defaultIntake.Unlock()
	if defaultIntake.tree == nil {
		buildIntakeRepo(t, root, map[string]string{})
		tree := fstest.MapFS{}
		source := os.DirFS(root)
		err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || name == "." {
				return err
			}
			file := &fstest.MapFile{Mode: entry.Type()}
			if !entry.IsDir() {
				if !entry.Type().IsRegular() {
					return &fs.PathError{Op: "snapshot", Path: name, Err: fs.ErrInvalid}
				}
				file.Data, err = fs.ReadFile(source, name)
				if err != nil {
					return err
				}
			}
			tree[name] = file
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defaultIntake.tree = tree
		return
	}
	if err := os.CopyFS(root, defaultIntake.tree); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultIntakeCopiesAreIndependent(t *testing.T) {
	first := newIntakeFixture(t, nil)
	head := headOf(t, first.root)
	writeTreeFile(t, filepath.Join(first.root, "src/input"), "changed\n")
	commitIntakeFixture(t, first.root, "change")
	second := newIntakeFixture(t, nil)
	if first.store.Dir == second.store.Dir || headOf(t, second.root) != head || headOf(t, first.root) == head {
		t.Fatal("default fixtures share mutable state")
	}
	status, err := requestGitOutput(context.Background(), second.root, "status", "--porcelain")
	if err != nil || status != "" {
		t.Fatalf("copied repository is not clean: %q, %v", status, err)
	}
}
