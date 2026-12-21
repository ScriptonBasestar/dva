//go:build darwin || linux

package cirun

import (
	"golang.org/x/sys/unix"
	"path/filepath"
	"testing"
)

func TestCheckoutRejectsExtendedAttributes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	writeTreeFile(t, path, "data")
	if err := unix.Setxattr(path, "user.drain-test", []byte("private"), 0); err != nil {
		t.Skip(err)
	}
	if plainCheckoutPath(path) {
		t.Fatal("unexpected xattr reused")
	}
}

func TestCheckoutRejectsImplicitLineEnding(t *testing.T) {
	root := t.TempDir()
	buildIntakeRepo(t, root, map[string]string{".gitattributes": "src/input text\n"})
	for key, value := range map[string]string{"core.autocrlf": "false", "core.eol": "crlf"} {
		if err := runGit(root, "config", key, value); err != nil {
			t.Fatal(err)
		}
	}
	if slot := newCheckoutSlot(t.Context(), filepath.Join(root, ".git"), headOf(t, root), t.TempDir()); slot != nil {
		t.Fatal("expected full checkout for line ending conversion")
	}
}
