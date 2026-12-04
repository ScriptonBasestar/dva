package cimetrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/statedir"
)

type retryFailure struct {
	Package string `json:"package"`
	Test    string `json:"test"`
}

type retryEvidence struct {
	Schema    string         `json:"schema"`
	ID        string         `json:"id"`
	Root      string         `json:"root"`
	Commit    string         `json:"commit"`
	Check     string         `json:"check"`
	Args      []string       `json:"args"`
	Failures  []retryFailure `json:"failures"`
	Completed bool           `json:"completed"`
}

var retrySHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Git state is observed independently before and after the check. Same-UID
// intentional tampering is outside this local observation's trust boundary.
func retryCommit(ctx context.Context, root string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	status := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain", "--untracked-files=normal")
	status.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := status.Output()
	if err != nil || len(out) != 0 {
		return "", errors.New("checkout is not clean")
	}
	out, err = exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "HEAD").Output()
	sha := strings.TrimSpace(string(out))
	if err != nil || !retrySHA.MatchString(sha) {
		return "", errors.New("cannot bind checkout commit")
	}
	return sha, nil
}

func prepareRetryEvidence(ctx context.Context, root, check string, argv []string) *retryEvidence {
	if root == "" || os.Getenv("DVA_CI_FRESH") == "1" || (check != "dev-test" && check != "unit" && check != "integration") || len(argv) < 4 || filepath.Base(argv[0]) != "go" || argv[1] != "test" {
		return nil
	}
	var args []string
	jsonOutput := false
	packages := 0
	for i := 2; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "-json":
			jsonOutput = true
		case arg == "-race" || arg == "-cover" || arg == "-tags=integration":
			if slices.Contains(args, arg) {
				return nil
			}
			args = append(args, arg)
		case arg == "-timeout":
			i++
			if i >= len(argv) {
				return nil
			}
		case strings.HasPrefix(arg, "-timeout="):
		case strings.HasPrefix(arg, "./") || strings.HasPrefix(arg, "github.com/ScriptonBasestar/dva/"):
			packages++
		default:
			return nil
		}
	}
	if !jsonOutput || packages == 0 || (check == "integration" && !slices.Contains(args, "-tags=integration")) {
		return nil
	}
	slices.Sort(args)
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || !filepath.IsAbs(canonical) {
		return nil
	}
	sha, err := retryCommit(ctx, canonical)
	if err != nil {
		return nil
	}
	return &retryEvidence{Schema: "dva-ci-retry-evidence/1", Root: canonical, Commit: sha, Check: check, Args: args, Completed: true}
}

func (e *retryEvidence) record(ctx context.Context, id string, p *Parser, snapshot Snapshot) error {
	if snapshot.Status != "complete" || p.retryInvalid || len(id) != 32 || !isHex(id) {
		return errors.New("incomplete failure observation")
	}
	failed, err := singleRetryFailure(p.retryFailures)
	if err != nil {
		return err
	}
	allowed, err := LoadAllowed(e.Root)
	base, _, _ := strings.Cut(failed.Test, "/")
	if err != nil || !allowed[failed.Package][base] {
		return errors.New("failed test is absent from the source allowlist")
	}
	sha, err := retryCommit(ctx, e.Root)
	if err != nil || sha != e.Commit {
		return errors.New("checkout changed during check")
	}
	root, err := statedir.HostRoot()
	if err != nil {
		return err
	}
	if err := ensurePrivateDir(root); err != nil {
		return err
	}
	dir := filepath.Join(root, "ci-retry-evidence")
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	e.ID, e.Failures = id, []retryFailure{failed}
	b, err := json.Marshal(e)
	if err != nil || len(b) > 16*1024 {
		return errors.New("failure evidence exceeds limit")
	}
	f, err := openExclusive(filepath.Join(dir, id+".json"))
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("write failure evidence: %w", err)
	}
	return f.Close()
}

func singleRetryFailure(failures []retryFailure) (retryFailure, error) {
	var leaves []retryFailure
	for _, candidate := range failures {
		parent := false
		for _, other := range failures {
			if candidate.Package == other.Package && strings.HasPrefix(other.Test, candidate.Test+"/") {
				parent = true
			}
		}
		if !parent && !slices.Contains(leaves, candidate) {
			leaves = append(leaves, candidate)
		}
	}
	if len(leaves) != 1 {
		return retryFailure{}, errors.New("failure does not identify exactly one test")
	}
	return leaves[0], nil
}
