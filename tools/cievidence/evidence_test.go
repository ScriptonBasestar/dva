package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The default TMPDIR can sit under a symlink (macOS /var), and CE refuses a
// path with a symlink ancestor.
func TestPrivateTempDirResolvesSymlinks(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}
	t.Setenv("TMPDIR", link)

	dir, cleanup, err := privateTempDir("cievidence-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != resolved || !strings.HasPrefix(filepath.Base(dir), "cievidence-test-") {
		t.Fatalf("privateTempDir = %s, want a cievidence-test- directory in %s", dir, resolved)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %o, want 700", info.Mode().Perm())
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("cleanup left %s behind: %v", dir, err)
	}
}

func TestPrivateTempDirReportsAMissingTMPDIR(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if dir, _, err := privateTempDir("cievidence-test-"); err == nil {
		t.Fatalf("privateTempDir = %s, want an error", dir)
	}
}
