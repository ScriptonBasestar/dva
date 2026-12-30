package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const inputLock = "ci-inputs.json"
const maxInputLock = 16 << 10

var siblingName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")
var siblingOID = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

// QueueInputs describes local availability, not admission or a CI result.
type QueueInputs struct {
	Ready    bool              `json:"ready"`
	Reason   string            `json:"reason,omitempty"`
	Siblings map[string]string `json:"siblings,omitempty"`
}

func parseInputs(data []byte) (map[string]string, error) {
	var fields map[string]json.RawMessage
	var schema string
	var pins map[string]string
	if len(data) > maxInputLock || !utf8.Valid(data) ||
		decodeCompositionJSON(string(data), &fields) != nil || len(fields) != 2 ||
		json.Unmarshal(fields["schema"], &schema) != nil || schema != "ci-inputs/1" ||
		json.Unmarshal(fields["siblings"], &pins) != nil || len(pins) == 0 || len(pins) > 32 {
		return nil, errors.New("invalid ci-inputs/1 declaration")
	}
	for name, oid := range pins {
		if !siblingName.MatchString(name) || !siblingOID.MatchString(oid) || strings.Trim(oid, "0") == "" {
			return nil, errors.New("invalid sibling name or commit")
		}
	}
	return pins, nil
}

// InspectQueueInputs reads the current declaration without preparing checkouts.
func InspectQueueInputs(ctx context.Context, root string) *QueueInputs {
	path := filepath.Join(root, inputLock)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxInputLock {
		return &QueueInputs{Reason: "invalid_inputs"}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return &QueueInputs{Reason: "unreadable_inputs"}
	}
	pins, err := parseInputs(data)
	if err != nil {
		return &QueueInputs{Reason: "invalid_inputs"}
	}
	common, _, rel, err := KeyLocation(ctx, root)
	if err != nil || rel != "." {
		return &QueueInputs{Reason: "unsupported_input_root"}
	}
	return resolveInputs(ctx, common, pins)
}

func siblingDir(common, name string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(common)), name, ".git")
}

func resolveInputs(ctx context.Context, common string, pins map[string]string) *QueueInputs {
	result := &QueueInputs{Siblings: pins}
	for _, name := range slices.Sorted(maps.Keys(pins)) {
		dir := siblingDir(common, name)
		real, err := filepath.EvalSymlinks(dir)
		if filepath.Base(common) != ".git" || err != nil || real != dir || dir == common {
			result.Reason = "missing_sibling"
			return result
		}
		cmd := requestGit(ctx, "", "--no-lazy-fetch", "--no-replace-objects", "--git-dir="+dir, "rev-parse", "--verify", pins[name]+"^{commit}")
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != pins[name] {
			result.Reason = "missing_sibling_commit"
			return result
		}
	}
	result.Ready = true
	return result
}

// Read the lock from the requested tree, never from the submitter's working copy.
func queuedInputs(ctx context.Context, rec QueueRequestRecord) (*QueueInputs, error) {
	path := filepath.ToSlash(filepath.Join(rec.RelPath, inputLock))
	args := []string{"--no-lazy-fetch", "--no-replace-objects", "--git-dir=" + rec.CommonDir}
	line, err := requestGitOutput(ctx, "", append(args, "ls-tree", "-l", rec.Head, "--", ":(literal)"+path)...)
	if err != nil || line == "" {
		return nil, err
	}
	fields := strings.Fields(line)
	if rec.RelPath != "." || len(fields) < 5 || fields[0] != "100644" && fields[0] != "100755" {
		return nil, errors.New("unsupported input root or lock mode")
	}
	size, err := strconv.Atoi(fields[3])
	if err != nil || size > maxInputLock {
		return nil, errors.New("invalid input lock size")
	}
	cmd := requestGit(ctx, "", append(args, "cat-file", "blob", fields[2])...)
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	pins, err := parseInputs(data)
	if err != nil {
		return nil, err
	}
	result := resolveInputs(ctx, rec.CommonDir, pins)
	if !result.Ready {
		return nil, errors.New(result.Reason)
	}
	return result, nil
}

// Materialize only tracked content. A private index keeps sibling checkouts
// and their worktree registrations untouched, including after an interrupted run.
func (q *QueueInputs) materialize(ctx context.Context, common, workspace string) error {
	for _, name := range slices.Sorted(maps.Keys(q.Siblings)) {
		dest := filepath.Join(workspace, name)
		if err := os.Mkdir(dest, 0700); err != nil {
			return err
		}
		index := filepath.Join(workspace, ".index-"+name)
		dir := siblingDir(common, name)
		// Group supervision below owns cancellation, including filter children.
		cmd := requestGit(context.WithoutCancel(ctx), "", "--no-lazy-fetch", "--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "core.sparseCheckout=false", "--git-dir="+dir, "--work-tree="+dest, "read-tree", "--reset", "-u", q.Siblings[name])
		cmd.Dir = dest
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
		if err := runInputCheckout(ctx, cmd); err != nil {
			return fmt.Errorf("prepare sibling %s: %w", name, err)
		}
		if err := os.Remove(index); err != nil {
			return err
		}
	}
	return nil
}

func runInputCheckout(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resourceStart := time.Now()
	if err := startResourceProcess(ctx, cmd); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	defer observeResourceCleanup(ctx, pid)
	waited := make(chan error, 1)
	go func() { waited <- waitResourceProcess(ctx, cmd, resourceStart, "input-checkout") }()
	select {
	case err := <-waited:
		cleanupGroup(pid)
		return errors.Join(err, ctx.Err())
	case <-ctx.Done():
		terminateProcessGroup(pid, waited)
		return ctx.Err()
	}
}
