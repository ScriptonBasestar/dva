// Command fmtcheck rechecks only Go sources without a recent gofmt -s verdict.
// The command owns expiry and validates the entire tree before publishing.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type receipt struct {
	Tool  string
	Since time.Time
	Files map[string]string
}

func digest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func formatter() (string, error) {
	path, err := exec.LookPath("gofmt")
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	// A mise shim identifies the dispatcher, not the selected formatter.
	if filepath.Base(path) == "mise" {
		out, err := exec.Command(path, "which", "gofmt").Output()
		if err != nil {
			return "", fmt.Errorf("mise which gofmt: %w", err)
		}
		path = strings.TrimSpace(string(out))
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("expected absolute gofmt path: %q", path)
	}
	return path, nil
}

func run() error {
	tool, err := formatter()
	if err != nil {
		return err
	}
	var cache string
	if os.Getenv("DVA_CI_FRESH") != "1" {
		root, err := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
		if err != nil {
			return err
		}
		cache = filepath.Join(strings.TrimSuffix(string(root), "\n"), "dva-fmtcheck-v2.json")
	}
	return check(".", cache, tool, time.Now(), func(paths []string) error {
		cmd := exec.Command(tool, append([]string{"-s", "-l"}, paths...)...)
		cmd.Stderr = os.Stderr
		bad, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("gofmt: %w", err)
		}
		if len(bad) != 0 {
			return fmt.Errorf("run make fmt for:\n%s", bad)
		}
		return nil
	})
}

func snapshot(root, tool string) (receipt, error) {
	id, err := digest(tool)
	if err != nil {
		return receipt{}, err
	}
	next := receipt{Tool: id, Files: map[string]string{}}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") || !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		sum, err := digest(path)
		if err != nil {
			return err
		}
		next.Files[path] = sum
		return nil
	})
	if err != nil {
		return receipt{}, err
	}
	if len(next.Files) == 0 {
		return receipt{}, fmt.Errorf("no Go files found")
	}
	return next, nil
}

// The paths passed to gofmt and the reported work must agree even when
// the command switches to a whole-directory traversal.
func formatPlan(root string, changed []string, total int) (paths []string, checked int) {
	if len(changed) > 128 {
		return []string{root}, total
	}
	slices.Sort(changed)
	return changed, len(changed)
}

func check(root, cache, tool string, now time.Time, format func([]string) error) error {
	next, err := snapshot(root, tool)
	if err != nil {
		return err
	}
	next.Since = now
	var old receipt
	if cache != "" {
		data, err := os.ReadFile(cache)
		if err == nil && json.Unmarshal(data, &old) == nil && old.Tool == next.Tool && !now.Before(old.Since) && now.Sub(old.Since) < 12*time.Hour {
			next.Since = old.Since // a partial refresh must not extend older proofs
		} else {
			old.Files = nil
		}
	}
	var changed []string
	for path, sum := range next.Files {
		if old.Files[path] == sum {
			continue
		}
		if strings.HasPrefix(path, "-") {
			path = "./" + path
		}
		changed = append(changed, path)
	}
	paths, checked := formatPlan(root, changed, len(next.Files))
	if checked > 0 {
		if err := format(paths); err != nil {
			return err
		}
	}
	after, err := snapshot(root, tool)
	if err != nil {
		return err
	}
	if after.Tool != next.Tool || !maps.Equal(after.Files, next.Files) {
		return fmt.Errorf("inputs changed during format check")
	}
	fmt.Printf("gofmt -s: checked=%d reused=%d\n", checked, len(next.Files)-checked)
	if cache == "" || len(changed) == 0 {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(cache), ".fmtcheck-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), cache)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
