package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFormatPlanCountsActualTraversal(t *testing.T) {
	changed := make([]string, 129)
	for i := range changed {
		changed[i] = "source.go"
	}
	if paths, checked := formatPlan(".", changed[:128], 200); len(paths) != 128 || checked != 128 {
		t.Fatalf("partial traversal: %d paths, %d checked", len(paths), checked)
	}
	if paths, checked := formatPlan(".", changed, 200); !slices.Equal(paths, []string{"."}) || checked != 200 {
		t.Fatalf("full traversal: %q, %d checked", paths, checked)
	}
}

func TestFormatReuse(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "receipt")
	binary := filepath.Join(t.TempDir(), "formatter")
	now := time.Unix(1000, 0)
	a, b := filepath.Join(root, "a.go"), filepath.Join(root, "b.go")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, "package a")
	write(b, "package b")
	write(filepath.Join(root, ".hidden.go"), "ignored")
	verify := func(tool string, want ...string) {
		t.Helper()
		var got []string
		write(binary, tool)
		err := check(root, cache, binary, now, func(paths []string) error { got = append(got, paths...); return nil })
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("checked %q, want %q: %v", got, want, err)
		}
	}
	verify("one", a, b)
	verify("one")
	now = now.Add(time.Hour)
	write(b, "changed")
	failed := errors.New("unformatted")
	if err := check(root, cache, binary, now, func([]string) error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("lost formatter failure: %v", err)
	}
	verify("one", b)
	now = now.Add(11 * time.Hour)
	verify("one", a, b)
	verify("two", a, b)
	saved := cache
	cache = ""
	verify("two", a, b)
	cache = saved
	write(cache, "{broken")
	verify("two", a, b)
	write(a, "new")
	if err := check(root, cache, binary, now, func([]string) error { write(b, "during"); return nil }); err == nil {
		t.Fatal("accepted changing source")
	}
	write(b, "changed")
	verify("two", a)
	write(b, "next")
	if err := check(root, cache, binary, now, func([]string) error { write(binary, "changed"); return nil }); err == nil {
		t.Fatal("accepted changing tool")
	}
	verify("two", b)
}
