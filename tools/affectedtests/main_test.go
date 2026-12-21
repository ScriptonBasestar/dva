package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSafeMonitorRequiresTrackedRegularFile(t *testing.T) {
	t.Chdir(t.TempDir())
	// Use the same spelling as packagesDevelop even when TMPDIR is a symlink.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("monitors", 0755); err != nil {
		t.Fatal(err)
	}
	path := "monitors/MON-001.md"
	if err := os.WriteFile(path, []byte("monitor"), 0644); err != nil {
		t.Fatal(err)
	}
	s := selector{run: func(args ...string) ([]byte, error) {
		if args[1] == "ls-files" {
			return []byte("100644 abc 0\t" + path + "\x00"), nil
		}
		return []byte("100644 blob abc\t" + path + "\x00"), nil
	}}
	if !s.safeMonitor(path, "base") {
		t.Fatal("regular tracked monitor rejected")
	}
	reason := ""
	s.reason = &reason
	s.run = func(args ...string) ([]byte, error) {
		switch args[1] {
		case "rev-parse", "merge-base":
			return []byte("abc\n"), nil
		case "log":
			return nil, nil
		case "diff":
			if len(args) > 5 {
				return []byte("M\x00" + path + "\x00"), nil
			}
			return nil, nil
		case "ls-files":
			if args[2] == "--stage" {
				return []byte("100644 abc 0\t" + path + "\x00"), nil
			}
			return nil, nil
		case "ls-tree":
			return []byte("100644 blob abc\t" + path + "\x00"), nil
		case "list":
			return []byte(`{"ImportPath":"example/a","Dir":` + strconv.Quote(root) + `}`), nil
		}
		return nil, errors.New("unexpected command")
	}
	selected, err := s.selectPackagesMode("base", true)
	if err != nil || strings.Join(selected, " ") != "DOCS" || reason != "monitor_only" {
		t.Fatalf("selection=%v reason=%s err=%v", selected, reason, err)
	}
	for _, mode := range []string{"120000", "100755", ""} {
		bad := selector{run: func(args ...string) ([]byte, error) {
			if args[1] == "ls-files" {
				return []byte(mode + " abc 0\t" + path + "\x00"), nil
			}
			return []byte(mode + " blob abc\t" + path + "\x00"), nil
		}}
		if bad.safeMonitor(path, "base") {
			t.Fatalf("invalid Git mode %q accepted", mode)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", path); err != nil {
		t.Fatal(err)
	}
	if s.safeMonitor(path, "base") {
		t.Fatal("symlink accepted")
	}
	if monitorName.MatchString("monitors/MON-001.md/extra") || monitorName.MatchString("tasks/MON-001.md") {
		t.Fatal("invalid monitor path accepted")
	}
}

func TestSelectionSummary(t *testing.T) {
	for _, tc := range []struct {
		kind, reason, want string
		count              int
	}{
		{"full", "embedded", "affectedtests_selection_v1 kind=full reason=embedded explicit_package_count=0", 1},
		{"docs", "monitor_only", "affectedtests_selection_v1 kind=docs reason=monitor_only explicit_package_count=0", 1},
		{"packages", "affected_go", "affectedtests_selection_v1 kind=packages reason=affected_go explicit_package_count=2", 2},
	} {
		if got := selectionSummary(tc.kind, tc.reason, tc.count); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
}

func TestMonitorSelectionReasons(t *testing.T) {
	pkgs := []packageInfo{{path: "example/a", dir: "internal/a", embeds: []string{"monitors/MON-002.md"}}}
	for _, tc := range []struct {
		paths  []string
		safe   map[string]bool
		reason string
		full   bool
	}{
		{[]string{"monitors/MON-001.md"}, map[string]bool{"monitors/MON-001.md": true}, "monitor_only", false},
		{[]string{"monitors/MON-001.md"}, nil, "unsafe_monitor", true},
		{[]string{"monitors/MON-002.md"}, map[string]bool{"monitors/MON-002.md": true}, "embedded", true},
		{[]string{"monitors/MON-001.md", "internal/a/a_test.go"}, map[string]bool{"monitors/MON-001.md": true}, "affected_go", false},
		{[]string{"tasks/todo/1.md"}, nil, "unknown_or_shared", true},
	} {
		_, full, reason := affectedDevelopWithMonitor(pkgs, tc.paths, tc.safe)
		if full != tc.full || reason != tc.reason {
			t.Errorf("%v got full=%v reason=%s", tc.paths, full, reason)
		}
	}
}

func TestAffectedAddsReverseTestDependencies(t *testing.T) {
	packages := []packageInfo{
		{path: "example/internal/a", dir: "internal/a"},
		{path: "example/internal/b", dir: "internal/b", deps: []string{"example/internal/a"}},
		{path: "example/cmd/app", dir: "cmd/app", deps: []string{"example/internal/b"}},
	}
	got, full := affected(packages, []string{"internal/a/a.go"})
	if full || len(got) != 3 || got[0] != "example/cmd/app" || got[2] != "example/internal/b" {
		t.Fatalf("affected = %v, full = %v", got, full)
	}
}

func TestAffectedWidensSharedAndUnknownInputs(t *testing.T) {
	packages := []packageInfo{{path: "example/internal/a", dir: "internal/a"}}
	for _, path := range []string{"go.mod", "tools/check/main.go", "config/unknown.yaml", "docs/guide.md", "internal/missing/new.go"} {
		if _, full := affected(packages, []string{path}); !full {
			t.Errorf("%s did not widen", path)
		}
	}
}

func TestAffectedDevelopSelection(t *testing.T) {
	packages := []packageInfo{
		{path: "example/a", dir: "internal/cirun", embeds: []string{"internal/cirun/fixture.md"}},
		{path: "example/b", dir: "internal/b", deps: []string{"example/a"}},
	}
	for _, tc := range []struct {
		name  string
		paths []string
		want  string
		full  bool
	}{
		{"docs", []string{"docs/guide.md", "README.md"}, "DOCS", false},
		{"test-only", []string{"internal/cirun/a_test.go"}, "example/a", false},
		{"production", []string{"internal/cirun/a.go", "docs/guide.md"}, "example/a example/b", false},
		{"mixed tests and production", []string{"internal/b/b_test.go", "internal/cirun/a.go"}, "example/a example/b", false},
		{"embed", []string{"internal/cirun/fixture.md"}, "", true},
		{"shared", []string{"go.mod"}, "", true},
		{"unknown", []string{"internal/unknown/a.go"}, "", true},
		{"tool", []string{"tools/check/main.go"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, full := affectedDevelop(packages, tc.paths)
			if strings.Join(got, " ") != tc.want || full != tc.full {
				t.Fatalf("affectedDevelop = %v, %v; want %s, %v", got, full, tc.want, tc.full)
			}
		})
	}
}

func TestPackagesDevelopReadsEmbedNamesWithSpaces(t *testing.T) {
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	s := selector{run: func(args ...string) ([]byte, error) {
		return []byte(`{"ImportPath":"example/a","Dir":` + strconv.Quote(filepath.Join(root, "internal", "a")) + `,"EmbedFiles":["file name.md"]}`), nil
	}}
	packages, err := s.packagesDevelop()
	if err != nil || len(packages) != 1 || strings.Join(packages[0].embeds, " ") != "internal/a/file name.md" {
		t.Fatalf("packages = %#v, err = %v", packages, err)
	}
}

func TestChangedPathsRejectsDeletionAndRename(t *testing.T) {
	for _, raw := range [][]byte{[]byte("D\x00old.go\x00"), []byte("R100\x00old.go\x00new.go\x00")} {
		if _, deleted, err := changedPaths(true, raw); err != nil || !deleted {
			t.Errorf("changedPaths(%q) = deleted %v, err %v", raw, deleted, err)
		}
	}
}

func TestChangedPathsRejectsMalformedStatusStreams(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte("\x00file.go\x00"),
		[]byte("M\x00file.go"),
		[]byte("R100\x00old.go\x00"),
		[]byte("Rxx\x00old.go\x00new.go\x00"),
		[]byte("M\x00\x00"),
	} {
		if _, _, err := changedPaths(true, raw); err == nil {
			t.Errorf("changedPaths(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestPackagesAcceptsEmptyImportColumn(t *testing.T) {
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	s := selector{run: func(args ...string) ([]byte, error) {
		return []byte("example/internal/empty\t" + filepath.Join(root, "internal", "empty") + "\t  \n"), nil
	}}
	packages, err := s.packages()
	if err != nil || len(packages) != 1 || len(packages[0].deps) != 0 {
		t.Fatalf("packages = %#v, err = %v", packages, err)
	}
}

func TestSelectPackagesRefusesNoChanges(t *testing.T) {
	s := selector{run: func(args ...string) ([]byte, error) {
		switch strings.Join(args[:2], " ") {
		case "git rev-parse":
			return []byte("base\n"), nil
		case "git merge-base":
			return []byte("merge-base\n"), nil
		case "git diff", "git log", "git ls-files":
			return nil, nil
		default:
			t.Fatalf("unexpected command %q", args)
			return nil, nil
		}
	}}
	_, err := s.selectPackages("master")
	if err == nil || !strings.Contains(err.Error(), "no tracked or untracked changes") {
		t.Fatalf("selectPackages error = %v", err)
	}
}

func TestSelectPackagesUnionsEveryGitInputAndReverseDependencies(t *testing.T) {
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	s := selector{run: func(args ...string) ([]byte, error) {
		switch {
		case strings.Join(args[:2], " ") == "git rev-parse":
			return []byte("base\n"), nil
		case strings.Join(args[:2], " ") == "git merge-base":
			return []byte("merge-base\n"), nil
		case strings.Join(args[:3], " ") == "git diff --name-status" && strings.Contains(strings.Join(args, " "), "merge-base HEAD"):
			return []byte("M\x00internal/a/a.go\x00"), nil
		case args[1] == "log" && args[len(args)-2] == "merge-base..HEAD":
			// An edit and its revert leave no entry in the final diff.
			return []byte("M\x00internal/reverted/r.go\x00M\x00internal/reverted/r.go\x00"), nil
		case strings.Join(args[:3], " ") == "git diff --name-status" && strings.Contains(strings.Join(args, " "), "--cached"):
			return []byte("M\x00internal/b/b.go\x00"), nil
		case strings.Join(args[:3], " ") == "git diff --name-status":
			return []byte("M\x00cmd/app/main.go\x00"), nil
		case strings.Join(args[:2], " ") == "git ls-files":
			return []byte("internal/new/new.go\x00"), nil
		case strings.Join(args[:2], " ") == "go list":
			return []byte(strings.Join([]string{
				"example/internal/a\t" + filepath.Join(root, "internal", "a") + "\t",
				"example/internal/b\t" + filepath.Join(root, "internal", "b") + "\texample/internal/a",
				"example/cmd/app\t" + filepath.Join(root, "cmd", "app") + "\texample/internal/b",
				"example/internal/new\t" + filepath.Join(root, "internal", "new") + "\t",
				"example/internal/reverted\t" + filepath.Join(root, "internal", "reverted") + "\t",
			}, "\n") + "\n"), nil
		default:
			t.Fatalf("unexpected command %q", args)
			return nil, nil
		}
	}}
	got, err := s.selectPackages("master")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"example/cmd/app", "example/internal/a", "example/internal/b", "example/internal/new", "example/internal/reverted"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("packages = %v, want %v", got, want)
	}
}

func TestSelectPackagesReturnsGitFailure(t *testing.T) {
	s := selector{run: func(args ...string) ([]byte, error) {
		if strings.Join(args[:2], " ") == "git rev-parse" {
			return []byte("base\n"), nil
		}
		if strings.Join(args[:2], " ") == "git merge-base" {
			return []byte("merge-base\n"), nil
		}
		return nil, errors.New("fixture failure")
	}}
	_, err := s.selectPackages("master")
	if err == nil || !strings.Contains(err.Error(), "git diff") || !strings.Contains(err.Error(), "fixture failure") {
		t.Fatalf("selectPackages error = %v", err)
	}
}
