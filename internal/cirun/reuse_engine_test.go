package cirun

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReuseEngineSurvivesAtomicInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dva")
	next := filepath.Join(dir, "next")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "running")
	write(next, "replacement")
	before, err := hashPath(path)
	if err != nil {
		t.Fatal(err)
	}
	running := pinEngine(path)
	waiting := pinEngine(path)
	if got, err := running(); err != nil || got != before {
		t.Fatalf("first measurement = %q, %v", got, err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	for name, engine := range map[string]func() (string, error){"running": running, "waiting": waiting} {
		if got, err := engine(); err != nil || got != before {
			t.Fatalf("%s engine after install = %q, %v", name, got, err)
		}
	}
	after, err := hashPath(path)
	if err != nil || after == before {
		t.Fatalf("installed tool did not change: %q, %v", after, err)
	}
	if got, err := pinEngine(path)(); err != nil || got != after {
		t.Fatalf("new engine = %q, %v", got, err)
	}
}

func TestReuseEngineDoesNotSubstituteLaterInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dva")
	missing := pinEngine(path)
	if err := os.WriteFile(path, []byte("later"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := missing(); !errors.Is(err, os.ErrNotExist) || got != "" {
		t.Fatalf("unavailable engine = %q, %v", got, err)
	}
}
