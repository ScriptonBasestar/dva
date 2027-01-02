package cirun

// The cache is deliberately opt-in per step.  A profile describes the command,
// but only the owner of that command knows its complete source and output set.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun/ociexec"
	"github.com/ScriptonBasestar/dva/internal/config"
)

const reuseSchema = 1

type reuseRuntimeKey struct{}

type reuseRuntime struct {
	runID    string
	fresh    bool
	location *reuseLocation
}

// One Git-confirmed cache location per execution. Never memoize ls-files:
// probes and prior steps can change tracked, ignored and untracked inputs.
type reuseLocation struct {
	mu                 sync.Mutex
	root, common, head string
}

func (l *reuseLocation) resolve(ctx context.Context, root string) (string, error) {
	if _, override := os.LookupEnv("GIT_COMMON_DIR"); l == nil || override {
		return gitCommonDirectory(ctx, root)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if l.root == root && l.head != "" && l.head == reuseHead(root, l.common) {
		return l.common, nil
	}
	dir, err := gitCommonDirectory(ctx, root)
	if err == nil {
		l.root, l.common, l.head = root, dir, reuseHead(root, dir)
	}
	return dir, err
}

// Recognize only ordinary checkouts and Git's absolute linked-worktree
// layout. After relocation or for custom layouts let Git resolve it again.
func reuseHead(root, common string) string {
	dot := filepath.Join(root, ".git")
	info, err := os.Lstat(dot)
	if err != nil {
		return ""
	}
	// If Git could have fallen back to an enclosing repository, ask it.
	for _, name := range []string{"objects", "refs"} {
		if st, err := os.Stat(filepath.Join(common, name)); err != nil || !st.IsDir() {
			return ""
		}
	}
	if info.IsDir() {
		if _, err = os.Lstat(filepath.Join(dot, "commondir")); dot != common || !os.IsNotExist(err) {
			return ""
		}
		return reuseHeadContents(dot)
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	data, err := os.ReadFile(dot)
	if err != nil {
		return ""
	}
	dir, ok := strings.CutPrefix(strings.TrimSuffix(string(data), "\n"), "gitdir: ")
	parent := filepath.Join(common, "worktrees")
	if !ok || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) != parent {
		return ""
	}
	for _, p := range []string{parent, dir} {
		if st, err := os.Lstat(p); err != nil || !st.IsDir() {
			return ""
		}
	}
	marker := filepath.Join(dir, "commondir")
	if st, err := os.Lstat(marker); err != nil || !st.Mode().IsRegular() || st.Size() != 6 {
		return ""
	}
	b, err := os.ReadFile(marker)
	if err != nil || string(b) != "../..\n" {
		return ""
	}
	return reuseHeadContents(dir)
}

// Git can skip a damaged nested checkout and discover its parent. Require
// exactly the HEAD bytes observed when Git identified this cache directory.
func reuseHeadContents(dir string) string {
	path := filepath.Join(dir, "HEAD")
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() > 4096 {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

type reuseRecord struct {
	Schema           int               `json:"schema"`
	StepName         string            `json:"step_name,omitempty"`
	Key              string            `json:"key"`
	RunID            string            `json:"run_id"`
	FinishedAt       time.Time         `json:"finished_at"`
	OutputState      map[string]string `json:"output_state,omitempty"`
	EngineSHA256     string            `json:"engine_sha256,omitempty"`
	OriginalDuration time.Duration     `json:"original_duration,omitempty"`
}

// Diagnostic fields are optional. Decode them separately so an unexpected
// type cannot invalidate an otherwise usable success or mask a core error.
func (r *reuseRecord) UnmarshalJSON(data []byte) error {
	type record reuseRecord
	var decoded struct {
		record
		EngineSHA256     json.RawMessage `json:"engine_sha256"`
		OriginalDuration json.RawMessage `json:"original_duration"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = reuseRecord(decoded.record)
	var engine string
	if len(decoded.EngineSHA256) > 0 && json.Unmarshal(decoded.EngineSHA256, &engine) == nil {
		r.EngineSHA256 = engine
	}
	var duration time.Duration
	if len(decoded.OriginalDuration) > 0 && json.Unmarshal(decoded.OriginalDuration, &duration) == nil && duration > 0 {
		r.OriginalDuration = duration
	}
	return nil
}

// reusePlan is deliberately computed before and after a command.  The second
// measurement prevents a successful command which changed its own declared
// inputs from becoming a false cache hit for a later run.
type reusePlan struct {
	engineSHA256 string
	key          string
	categories   map[string]string
	pathEntries  [][32]byte
	tools        []reuseToolDetail
	cache        string
	outputs      []string
	stepName     string
	oci          *ociexec.ReuseIdentity
}

// Only hashes and safe labels are retained for diagnostics. Values remain
// part of the existing cache key and are never written to error output.
type reuseToolDetail struct {
	name   string
	digest [32]byte
}

// A cache integrity failure means the command's own declared contract could
// not be proven after it ran. Continuing independent steps would produce a
// misleading partial CI result even for profiles that opt out of ordinary
// fail-fast cancellation.
type reuseIntegrityError struct{ err error }

func (e *reuseIntegrityError) Error() string { return e.err.Error() }
func (e *reuseIntegrityError) Unwrap() error { return e.err }

func reuseFor(ctx context.Context, root string, step config.CIStep, env []string) (reusePlan, error) {
	if step.Reuse == nil {
		return reusePlan{}, nil
	}
	if step.OCI != nil {
		return ociReuseFor(ctx, root, step)
	}
	if step.ChildCI != "" {
		return reusePlan{}, fmt.Errorf("ci step %q: reuse is only supported by native run steps", step.Name)
	}
	if strings.TrimSpace(step.Reuse.MaxAge) == "" {
		return reusePlan{}, fmt.Errorf("ci step %q: reuse.max_age is required", step.Name)
	}
	if d, err := time.ParseDuration(step.Reuse.MaxAge); err != nil || d <= 0 {
		return reusePlan{}, fmt.Errorf("ci step %q: reuse.max_age must be a positive duration", step.Name)
	}
	if len(step.Reuse.Inputs) == 0 {
		return reusePlan{}, fmt.Errorf("ci step %q: reuse.inputs must not be empty", step.Name)
	}
	repository := step.Reuse.Scope == "repository"
	var pathEntries []string
	if repository {
		entries, err := validateRepositoryReuse(root, step, env)
		if err != nil {
			return reusePlan{}, err
		}
		pathEntries = entries
	}
	h := sha256.New()
	categoryHashes := map[string]hash.Hash{}
	write := func(category, key, value string) {
		if categoryHashes[category] == nil {
			categoryHashes[category] = sha256.New()
		}
		writeReuseField(io.MultiWriter(h, categoryHashes[category]), key, value)
	}
	write("definition", "schema", fmt.Sprint(reuseSchema))
	if repository {
		write("definition", "scope", "repository-v2")
		for _, entry := range pathEntries {
			write("path", "path_entry", entry)
		}
	}
	write("definition", "step", step.Name)
	write("definition", "run", step.Run)
	write("definition", "workdir", step.Workdir)
	write("runtime", "goos", runtime.GOOS)
	write("runtime", "goarch", runtime.GOARCH)
	write("runtime", "dva_version", config.Version)
	write("runtime", "dva_commit", config.ResolvedCommit().String())
	engineHash, err := reuseEngineHash()
	if err != nil {
		return reusePlan{}, fmt.Errorf("hash DVA executable: %w", err)
	}
	write("runtime", "dva_engine", engineHash)
	shellHash, err := hashPath("/bin/sh")
	if err != nil {
		return reusePlan{}, fmt.Errorf("hash shell: %w", err)
	}
	write("runtime", "shell", shellHash)
	if step.Reuse.IncludeIgnored {
		write("definition", "include_ignored", "true")
	}
	inputs, err := reuseInputs(ctx, root, step.Reuse.Inputs, step.Reuse.IncludeIgnored)
	if err != nil {
		return reusePlan{}, fmt.Errorf("ci step %q reuse inputs: %w", step.Name, err)
	}
	for _, input := range inputs {
		write("inputs", "input", input)
	}
	workdir := root
	if step.Workdir != "" {
		workdir = filepath.Join(root, step.Workdir)
		if filepath.IsAbs(step.Workdir) {
			workdir = step.Workdir
		}
	}
	workdir, err = filepath.EvalSymlinks(workdir)
	if err != nil {
		return reusePlan{}, fmt.Errorf("canonicalize step workdir: %w", err)
	}
	rel, err := filepath.Rel(root, workdir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return reusePlan{}, errors.New("step workdir escapes root")
	}
	toolDetails := make([]reuseToolDetail, 0, len(step.Reuse.Tools))
	for _, name := range step.Reuse.Tools {
		resolved, err := reuseTool(ctx, workdir, name, env)
		if err != nil {
			return reusePlan{}, fmt.Errorf("ci step %q reuse tool %q: %w", step.Name, name, err)
		}
		if repository {
			if err := refuseCheckoutLocal(root, strings.SplitN(resolved, "\x00", 2)[0], "tools"); err != nil {
				return reusePlan{}, err
			}
		}
		write("tools", "tool", name+"\x00"+resolved)
		toolDetails = append(toolDetails, reuseToolDetail{name: safeReuseToolName(name), digest: sha256.Sum256([]byte(name + "\x00" + resolved))})
	}
	values := environmentMap(env)
	if jobs, err := strconv.Atoi(values["DVA_CI_JOBS"]); err == nil {
		if step.Environment["DVA_NODE_RUNNER"] != "" {
			write("definition", "node_jobs", strconv.Itoa(jobs))
		}
		if run, b := nodeCommand(step.Run, jobs); b.Applied > 0 {
			write("definition", "node_run", run)
		}
	}
	// For opaque scripts DVA_CI_JOBS is deliberately absent: a step sees only DVA's own computed
	// worker budget (ciEnv overwrites the ambient value), the tool knobs that
	// budget feeds — CARGO_BUILD_JOBS default, GOMAXPROCS, GOFLAGS,
	// RUST_TEST_THREADS — are keyed separately, and no consumer sizes behavior
	// from the informational variable itself. Keying it churned caches on
	// host CPU counts and unrelated profile edits without a behavior change.
	// A step that does read it can restore discrimination per step with
	// reuse.environment.
	// PYTEST_MAX_WORKERS is the counterpoint and is keyed: the admission cap
	// creates the variable from nothing (CapWorkerEnvironment sets an absent
	// entry to the limit), so absence and a limit value are different
	// executions the key must discriminate, unlike the informational budget.
	keys := []string{"PATH", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "GOFLAGS", "GOTOOLCHAIN", "CGO_ENABLED", "GOMAXPROCS", "CARGO_BUILD_JOBS", "RUST_TEST_THREADS", "PYTEST_MAX_WORKERS", "PYTEST_XDIST_AUTO_NUM_WORKERS", "PYTHONPATH", "PYTHONHOME", "PYTHONSAFEPATH", "MAKEFLAGS", "MFLAGS", config.CISubprojectEnv}
	if values[config.CIStagedHeadEnv] != "" {
		keys = append(keys, config.CIStagedHeadEnv)
	}
	keys = append(keys, step.Reuse.Environment...)
	keys = append(keys, step.Reuse.UnlessEnvironment...)
	for key := range step.Environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	keys = compactStrings(keys)
	for _, key := range keys {
		if key == "" || strings.Contains(key, "=") {
			return reusePlan{}, fmt.Errorf("invalid reuse environment name %q", key)
		}
		// The key is hashed with the value and only the digest is persisted.
		value, present := values[key]
		if repository && strings.Contains(value, root) {
			return reusePlan{}, fmt.Errorf("repository reuse environment %s contains checkout root", key)
		}
		presence := "absent"
		if present {
			presence = "present"
		}
		write("environment", "env", key+"\x00"+presence+"\x00"+value)
	}
	for _, command := range step.Reuse.Probes {
		digest, err := reuseProbeDigest(ctx, root, workdir, command, env)
		if err != nil {
			return reusePlan{}, fmt.Errorf("reuse probe failed: %w", err)
		}
		write("probes", "probe", command+"\x00"+digest)
	}
	outputs, err := canonicalReusePaths(step.Reuse.Outputs)
	if err != nil {
		return reusePlan{}, fmt.Errorf("ci step %q reuse outputs: %w", step.Name, err)
	}
	if repository {
		for _, output := range outputs {
			write("outputs", "output", output)
		}
	}
	runtimeState, _ := ctx.Value(reuseRuntimeKey{}).(reuseRuntime)
	commonDir, err := runtimeState.location.resolve(ctx, root)
	if err != nil {
		return reusePlan{}, err
	}
	rootDigest := sha256.Sum256([]byte(root))
	key := hex.EncodeToString(h.Sum(nil))
	cacheDir := filepath.Join(commonDir, "dva-ci-cache", "v1", hex.EncodeToString(rootDigest[:]))
	if repository {
		cacheDir = filepath.Join(commonDir, "dva-ci-cache", "v2", "repository")
	}
	categories := make(map[string]string, len(categoryHashes))
	for name, digest := range categoryHashes {
		categories[name] = hex.EncodeToString(digest.Sum(nil))
	}
	pathDetails := make([][32]byte, len(pathEntries))
	for i, entry := range pathEntries {
		pathDetails[i] = sha256.Sum256([]byte(entry))
	}
	return reusePlan{key: key, engineSHA256: engineHash, categories: categories, pathEntries: pathDetails, tools: toolDetails, cache: filepath.Join(cacheDir, key+".json"), outputs: outputs, stepName: step.Name}, nil
}

// Tool declarations may contain paths or private values. Only ordinary
// executable names are safe to print in diagnostics.
func safeReuseToolName(name string) string {
	if name == "" || len(name) > 80 {
		return ""
	}
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return ""
	}
	return name
}

func changedReuseDetails(before, after reusePlan) []string {
	var details []string
	for i := 0; i < max(len(before.pathEntries), len(after.pathEntries)); i++ {
		if i >= len(before.pathEntries) || i >= len(after.pathEntries) || before.pathEntries[i] != after.pathEntries[i] {
			details = append(details, fmt.Sprintf("PATH[%d]", i+1))
		}
	}
	for i := 0; i < max(len(before.tools), len(after.tools)); i++ {
		if i < len(before.tools) && i < len(after.tools) && before.tools[i] == after.tools[i] {
			continue
		}
		label := fmt.Sprintf("tool[%d]", i+1)
		if i < len(before.tools) && i < len(after.tools) && before.tools[i].name != "" && before.tools[i].name == after.tools[i].name {
			label += "=" + before.tools[i].name
		}
		details = append(details, label)
	}
	return details
}

// changedReuseCategories compares in-memory hashes only. Neither environment
// values nor filenames, probe output, tool paths or category hashes are logged.
func changedReuseCategories(before, after reusePlan) []string {
	changed := make(map[string]bool)
	for name, value := range before.categories {
		if after.categories[name] != value {
			changed[name] = true
		}
	}
	for name, value := range after.categories {
		if before.categories[name] != value {
			changed[name] = true
		}
	}
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func writeReuseField(w io.Writer, key, value string) {
	_, _ = fmt.Fprintf(w, "%d:%s=%d:%s\x00", len(key), key, len(value), value)
}

func environmentMap(env []string) map[string]string {
	values := map[string]string{}
	for _, value := range env {
		if key, val, ok := strings.Cut(value, "="); ok {
			values[key] = val
		}
	}
	return values
}

func compactStrings(values []string) []string {
	if len(values) == 0 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}

func reuseInputs(ctx context.Context, root string, patterns []string, includeIgnored bool) ([]string, error) {
	for _, pattern := range patterns {
		if pattern == "" || filepath.IsAbs(pattern) || strings.HasPrefix(filepath.Clean(pattern), ".."+string(os.PathSeparator)) || filepath.Clean(pattern) == ".." {
			return nil, fmt.Errorf("pathspec escapes root: %q", pattern)
		}
	}
	args := []string{"ls-files", "-z", "--cached", "--others"}
	if !includeIgnored {
		args = append(args, "--exclude-standard")
	}
	args = append(args, "--")
	data, err := gitStdout(ctx, root, append(args, patterns...)...)
	if err != nil {
		return nil, gitError(err)
	}
	paths := []string{}
	for path := range strings.SplitSeq(string(data), "\x00") {
		if path != "" {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("declared inputs matched no files: %s", strings.Join(patterns, " "))
	}
	sort.Strings(paths)
	entries := make([]string, 0, len(paths))
	for _, name := range paths {
		path := filepath.Join(root, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			// Git still lists a tracked deletion.  Its explicit marker makes the
			// manifest differ from the prior file without treating deletion as a
			// path escape or an unreadable cache input.
			entries = append(entries, name+"\x00missing")
			continue
		}
		if err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("input escapes root: %s", name)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return nil, err
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(root, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return nil, fmt.Errorf("input symlink escapes root: %s", name)
			}
			resolvedInfo, err := os.Stat(resolved)
			if err != nil {
				return nil, err
			}
			if !resolvedInfo.Mode().IsRegular() {
				return nil, fmt.Errorf("input symlink does not resolve to a regular file: %s", name)
			}
			digest, err := hashPath(resolved)
			if err != nil {
				return nil, err
			}
			entries = append(entries, name+"\x00link\x00"+target+"\x00"+resolvedInfo.Mode().String()+"\x00"+digest)
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("input is not a regular file: %s", name)
		}
		digest, err := hashPath(path)
		if err != nil {
			return nil, err
		}
		entries = append(entries, name+"\x00"+info.Mode().String()+"\x00"+digest)
	}
	return entries, nil
}

func hashPath(path string) (digest string, retErr error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	return hashAndClose(f)
}

func hashAndClose(f *os.File) (digest string, retErr error) {
	defer func() { retErr = errors.Join(retErr, f.Close()) }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func reuseTool(ctx context.Context, workdir, name string, env []string) (string, error) {
	if name == "" || strings.ContainsRune(name, os.PathSeparator) {
		return "", errors.New("tool must be a PATH command name")
	}
	path, err := lookupReuseTool(name, environmentMap(env)["PATH"], workdir)
	if err != nil {
		return "", err
	}
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	// Mise exposes a single shim whose bytes do not identify the selected tool.
	// Ask that shim for its selected executable under precisely the step's PATH.
	if filepath.Base(resolvedPath) == "mise" || filepath.Base(path) == "mise" {
		out, err := runMiseWhich(ctx, workdir, resolvedPath, name, env)
		if err != nil {
			return "", fmt.Errorf("mise which %s: %w", name, err)
		}
		selected := strings.TrimSpace(string(out))
		if selected == "" || !filepath.IsAbs(selected) {
			return "", errors.New("mise which returned no absolute executable")
		}
		resolvedPath, err = filepath.EvalSymlinks(selected)
		if err != nil {
			return "", err
		}
	}
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("resolved tool is not a regular file")
	}
	digest, err := hashPath(resolvedPath)
	if err != nil {
		return "", err
	}
	return resolvedPath + "\x00" + digest, nil
}

func lookupReuseTool(name, searchPath, workdir string) (string, error) {
	if searchPath == "" {
		return "", errors.New("step PATH is empty")
	}
	for _, dir := range filepath.SplitList(searchPath) {
		if dir == "" {
			dir = workdir
		} else if !filepath.IsAbs(dir) {
			dir = filepath.Join(workdir, dir)
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate, nil
		}
		// Like execvp, an entry under a non-directory holds no command.
		if err != nil && !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
			return "", err
		}
	}
	return "", exec.ErrNotFound
}

const miseWhichOutputLimit = 64 << 10

type limitedReuseOutput struct {
	bytes.Buffer
	overflow bool
}

func (w *limitedReuseOutput) Write(data []byte) (int, error) {
	if w.Len()+len(data) > miseWhichOutputLimit {
		w.overflow = true
		return 0, errors.New("mise which output exceeded limit")
	}
	return w.Buffer.Write(data)
}

func runMiseWhich(parent context.Context, workdir, mise, name string, env []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, reuseCommandTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := &limitedReuseOutput{}
	cmd := exec.CommandContext(ctx, mise, "which", name)
	cmd.Dir, cmd.Env = workdir, env
	cmd.Stdout, cmd.Stderr = out, io.Discard
	cmd.WaitDelay = time.Second
	resourceStart := time.Now()
	if err := startResourceProcess(ctx, cmd); err != nil {
		return nil, fmt.Errorf("start mise which: %w", err)
	}
	pid := cmd.Process.Pid
	defer observeResourceCleanup(ctx, pid)
	waited := make(chan error, 1)
	go func() { waited <- waitResourceProcess(ctx, cmd, resourceStart, "mise-which") }()
	select {
	case err := <-waited:
		cleanupGroup(pid)
		if out.overflow {
			return nil, errors.New("mise which output exceeded 64 KiB")
		}
		if err != nil {
			return nil, miseWhichError(ctx, name, err)
		}
	case <-ctx.Done():
		terminateProcessGroup(pid, waited)
		return nil, ctx.Err()
	}
	return out.Bytes(), nil
}

// miseWhichError reports a failed mise which run. When ctx is done, CommandContext killed the
// process and os/exec's Wait returns the kill's *ExitError in preference to the context error,
// so the deadline or cancellation is reported instead of the kill.
func miseWhichError(ctx context.Context, name string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("mise which %s: %w", name, err)
}

func canonicalReusePaths(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" || filepath.IsAbs(path) || filepath.Clean(path) == ".." || strings.HasPrefix(filepath.Clean(path), ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("path escapes root: %q", path)
		}
		out = append(out, filepath.Clean(path))
	}
	sort.Strings(out)
	return compactStrings(out), nil
}

func reuseOutputState(root string, paths []string) (map[string]string, error) {
	state := map[string]string{}
	for _, name := range paths {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("declared output is missing: %s", name)
		}
		if err != nil {
			return nil, err
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, parent)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("declared output parent escapes root: %s", name)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("declared output is a symlink: %s", name)
		}
		if info.Mode().IsRegular() {
			digest, err := hashPath(path)
			if err != nil {
				return nil, err
			}
			state[name] = info.Mode().String() + "\x00" + digest
			continue
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("declared output has unsupported type: %s", name)
		}
		err = filepath.WalkDir(path, func(current string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("declared output contains symlink: %s", current)
			}
			entryInfo, err := entry.Info()
			if err != nil {
				return err
			}
			if entry.IsDir() {
				rel, err := filepath.Rel(root, current)
				if err != nil {
					return err
				}
				state[filepath.ToSlash(rel)] = "dir\x00" + entryInfo.Mode().String()
				return nil
			}
			if !entryInfo.Mode().IsRegular() {
				return fmt.Errorf("declared output contains unsupported type: %s", current)
			}
			rel, err := filepath.Rel(root, current)
			if err != nil {
				return err
			}
			digest, err := hashPath(current)
			if err != nil {
				return err
			}
			state[filepath.ToSlash(rel)] = entryInfo.Mode().String() + "\x00" + digest
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return state, nil
}

func loadReuse(plan reusePlan, maxAge time.Duration, now time.Time, root string) (*reuseRecord, string) {
	b, err := os.ReadFile(plan.cache)
	if os.IsNotExist(err) {
		return nil, "miss"
	}
	if err != nil {
		return nil, "unreadable cache"
	}
	var record reuseRecord
	if json.Unmarshal(b, &record) != nil || record.Schema != reuseSchema || record.Key != plan.key || record.RunID == "" || record.FinishedAt.IsZero() {
		return nil, "malformed cache"
	}
	if record.FinishedAt.After(now) {
		return nil, "future cache timestamp"
	}
	if now.Sub(record.FinishedAt) > maxAge {
		return nil, "expired cache"
	}
	if len(plan.outputs) > 0 {
		outputs, err := reuseOutputState(root, plan.outputs)
		if err != nil || !sameReuseState(record.OutputState, outputs) {
			return nil, "output mismatch"
		}
	}
	return &record, "reused"
}

func sameReuseState(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func saveReuse(plan reusePlan, root, runID string, now time.Time, duration time.Duration) (retErr error) {
	outputs, err := reuseOutputState(root, plan.outputs)
	if err != nil {
		return err
	}
	record := reuseRecord{Schema: reuseSchema, StepName: plan.stepName, Key: plan.key, RunID: runID, FinishedAt: now, OutputState: outputs}
	if plan.oci == nil {
		record.EngineSHA256 = plan.engineSHA256
		record.OriginalDuration = duration
	}
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(plan.cache), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(plan.cache), ".entry-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			retErr = errors.Join(retErr, err)
		}
	}()
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, plan.cache)
}
