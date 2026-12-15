package cirun

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

// queueCEContext contains only fields needed to bind advisory task attribution.
type queueCEContext struct {
	SchemaVersion int    `json:"schemaVersion"`
	Task          string `json:"task"`
	Root          string `json:"root"`
	CommonDir     string `json:"commonDir"`
	Branch        string `json:"branch"`
}

func (c queueCEContext) matches(rec QueueRequestRecord, branch string) bool {
	return c.SchemaVersion == 1 && submissionLabel(c.Task) == c.Task && c.Task != "" &&
		c.Root == rec.Top && c.CommonDir == rec.CommonDir &&
		"refs/heads/"+c.Branch == branch && branch != ""
}

// boundedOutput avoids retaining arbitrary context or repository content.
func boundedOutput(cmd *exec.Cmd, max int64) ([]byte, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdin = nil
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, max+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, waitErr
	}
	if int64(len(data)) > max {
		return nil, io.ErrShortBuffer
	}
	return data, nil
}

func committedRepositoryID(ctx context.Context, rec QueueRequestRecord) string {
	if len(rec.Head) != 40 && len(rec.Head) != 64 {
		return ""
	}
	// A symlink or a tree must not become a declaration.
	entry, err := boundedOutput(requestGit(ctx, rec.Top, "ls-tree", rec.Head, "--", ".ce/task-runtime.yaml"), 4096)
	if err != nil || !bytes.HasPrefix(entry, []byte("100644 blob ")) {
		return ""
	}
	data, err := boundedOutput(requestGit(ctx, rec.Top, "show", rec.Head+":.ce/task-runtime.yaml"), 32768)
	if err != nil {
		return ""
	}
	var declaration struct {
		RepositoryID string `yaml:"repository-id"`
	}
	if yaml.Unmarshal(data, &declaration) != nil {
		return ""
	}
	return submissionLabel(declaration.RepositoryID)
}

func readQueueCEContext(ctx context.Context, top string) (queueCEContext, error) {
	var result queueCEContext
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return result, os.ErrNotExist
	}
	ce := filepath.Join(home, ".local", "share", "ce", "bin", "ce")
	cmd := exec.CommandContext(ctx, ce, "task", "context", "show", "--json")
	cmd.Dir = top
	cmd.WaitDelay = time.Second
	data, err := boundedOutput(cmd, 32768)
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return queueCEContext{}, err
	}
	return result, nil
}

// LocalCloneID uses the recorded Git identity even after a worktree is removed.
func (rec QueueRequestRecord) LocalCloneID() string {
	if rec.CommonDir == "" {
		return ""
	}
	return localCloneID(rec.CommonDir)
}

func resolveQueueContext(ctx context.Context, rec QueueRequestRecord, s *QueueSubmission) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	// Repository identity belongs to the requested commit, independent of
	// the checkout. Task identity requires the matching linked worktree.
	if s.RepositoryID == "" && rec.Top != "" {
		s.RepositoryID = committedRepositoryID(ctx, rec)
	}
	if s.Branch == "" || s.TaskID != "" || s.Kind == "ci" {
		return
	}
	// A regular .git file identifies a linked worktree. Primary checkouts and
	// unbound Git fixtures need no CE subprocess.
	info, err := os.Lstat(filepath.Join(rec.Top, ".git"))
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if c, err := readQueueCEContext(ctx, rec.Top); err == nil && c.matches(rec, s.Branch) {
		s.TaskID = c.Task
	}
}
