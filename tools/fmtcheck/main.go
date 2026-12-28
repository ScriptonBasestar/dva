// Command fmtcheck rechecks only Go sources without a recent gofmt -s verdict.
// DVA still fingerprints the whole input set before and after the dev step.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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
	id, err := digest(tool)
	if err != nil {
		return err
	}
	var cache string
	if os.Getenv("DVA_CI_FRESH") != "1" {
		root, err := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
		if err != nil {
			return err
		}
		cache = filepath.Join(strings.TrimSuffix(string(root), "\n"), "dva-fmtcheck-v1.json")
	}
	return check(".", cache, id, time.Now(), func(paths []string) error {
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

func check(root, cache, tool string, now time.Time, format func([]string) error) error {
	next := receipt{tool, now, map[string]string{}}
	var old receipt
	if cache != "" {
		data, err := os.ReadFile(cache)
		if err == nil && json.Unmarshal(data, &old) == nil && old.Tool == tool && !now.Before(old.Since) && now.Sub(old.Since) < 12*time.Hour {
			next.Since = old.Since // a partial refresh must not extend older proofs
		} else {
			old.Files = nil
		}
	}
	var changed []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
		if old.Files[path] != sum {
			changed = append(changed, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(next.Files) == 0 {
		return fmt.Errorf("no Go files found")
	}
	for start := 0; start < len(changed); start += 128 {
		batch := changed[start:min(start+128, len(changed))]
		args := make([]string, len(batch))
		for i, path := range batch {
			args[i] = path
			if strings.HasPrefix(path, "-") {
				args[i] = "./" + path
			}
		}
		if err := format(args); err != nil {
			return err
		}
		for _, path := range batch {
			sum, err := digest(path)
			if err != nil {
				return err
			}
			if sum != next.Files[path] {
				return fmt.Errorf("source changed during format check: %s", path)
			}
		}
	}
	fmt.Printf("gofmt -s: checked=%d reused=%d\n", len(changed), len(next.Files)-len(changed))
	if cache == "" {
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
