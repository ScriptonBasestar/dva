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

// Snapshot only a committed repository, never its request store. No temporary
// path or hard link survives the first test. Publish only a complete snapshot.
var repoTemplates = struct {
	sync.Mutex
	trees map[string]fstest.MapFS
}{trees: map[string]fstest.MapFS{}}

// copyRepoTemplate fills the empty root with the repository build makes, and
// runs build only for the first root of each key. File modes become 0666 under
// the umask.
func copyRepoTemplate(t *testing.T, root, key string, build func()) {
	t.Helper()
	repoTemplates.Lock()
	defer repoTemplates.Unlock()
	if repoTemplates.trees[key] == nil {
		build()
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
		repoTemplates.trees[key] = tree
		return
	}
	if err := os.CopyFS(root, repoTemplates.trees[key]); err != nil {
		t.Fatal(err)
	}
}

func TestIntakeTemplatesFollowTheirFiles(t *testing.T) {
	files := func(input string) map[string]string { return map[string]string{"src/input": input} }
	first, second := newIntakeFixture(t, files("a\n")), newIntakeFixture(t, files("a\n"))
	other := newIntakeFixture(t, files("b\n"))
	if headOf(t, first.root) != headOf(t, second.root) || headOf(t, first.root) == headOf(t, other.root) {
		t.Fatal("a template does not match its files")
	}
	data, err := os.ReadFile(filepath.Join(other.root, "src/input"))
	if err != nil || string(data) != "b\n" {
		t.Fatalf("copied input %q, %v", data, err)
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
