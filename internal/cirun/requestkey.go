package cirun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RequestKey names one queued CI request independently of the worktree it came
// from (devenv ADR-0013 §9): identical requests from different worktrees of one
// repository share a key, so both the synchronous `--queue --wait` path and the
// asynchronous queue run them once. The request intake (dva TASK-637) builds
// its key with this type as well.
type RequestKey struct {
	staged bool   // distinguish the staged step environment from an explicit --head
	direct string // domain separation for live inputs, never persisted in async keys
	// CommonDir is the absolute Git common directory.
	CommonDir string
	// RelPath is the CI root relative to the worktree top, slash-separated;
	// "." for the top itself.
	RelPath    string
	Subproject string
	Profile    string
	// Head is the full lower-case object name of HEAD.
	Head string
	Base string
	// ConfigPath is the config file relative to the worktree top.
	ConfigPath string
	// EnvFiles are the declared env_file locations in declaration order.
	EnvFiles []EnvFileState
	Fresh    bool
	// DirtyDigest is the working-tree input digest of a dirty tree, empty for
	// a clean one, so a dirty request never shares with a clean one.
	DirtyDigest string
}

// EnvFileState is one env_file declaration: its location (relative to the
// worktree top when inside it, absolute otherwise), whether it exists, and the
// sha256 hex of its contents when it does. env files are usually gitignored, so
// the Git input digest does not cover them; without Digest two worktrees with
// different .env contents would share one result.
type EnvFileState struct {
	Location string
	Present  bool
	Digest   string
}

// Digest is the sha256 hex of the compact UTF-8 JSON array
// ["v2", common dir, relative path, subproject, profile, head, config path,
// [[location, present, content sha256 or ""], ...], fresh] with
// "staged-input:v1" appended for staged input and "dirty:<digest>" for a dirty
// tree. Changing the shared layout changes every
// key; queued request records (dva TASK-637) store it.
func (k RequestKey) Digest() (string, error) {
	envFiles := make([][3]any, 0, len(k.EnvFiles))
	for _, f := range k.EnvFiles {
		envFiles = append(envFiles, [3]any{f.Location, f.Present, f.Digest})
	}
	fields := []any{"v2", k.CommonDir, k.RelPath, k.Subproject, k.Profile, strings.ToLower(k.Head), k.ConfigPath, envFiles, k.Fresh}
	if k.Base != "" {
		fields[0] = "v3"
		fields = append(fields, strings.ToLower(k.Base))
	}
	if k.staged {
		fields = append(fields, "staged-input:v1")
	}
	if k.DirtyDigest != "" {
		fields = append(fields, "dirty:"+k.DirtyDigest)
	}
	if k.direct != "" {
		fields = append(fields, "direct:"+k.direct)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return "", fmt.Errorf("encode request key: %w", err)
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}

// KeySource is what the caller resolved from configuration for a request key:
// the loaded config file and the env_file declarations as absolute paths.
type KeySource struct {
	ConfigFile string
	EnvFiles   []EnvFileLocation
}

// EnvFileLocation is one resolved env_file declaration.
type EnvFileLocation struct {
	ParsedDigest string `json:"-"`
	Path         string // absolute
	Present      bool
}

// KeyLocation resolves where root sits for a RequestKey: the canonical Git
// common directory, the canonical worktree top, and root relative to that top
// (slash-separated, "." for the top itself). The request intake (TASK-637)
// uses it to key a request the same way this package does.
func KeyLocation(ctx context.Context, root string) (commonDir, top, relPath string, err error) {
	root, err = canonicalPath(root)
	if err != nil {
		return "", "", "", fmt.Errorf("ci root: %w", err)
	}
	answers, err := revParseAll(func(args ...string) (string, error) {
		out, err := gitStdout(ctx, root, args...)
		return string(out), err
	}, "--git-common-dir", "--show-toplevel")
	if err != nil {
		return "", "", "", fmt.Errorf("read git common dir and worktree top: %w", gitError(err))
	}
	if commonDir, err = canonicalPath(answers[0]); err != nil {
		return "", "", "", err
	}
	if top, err = canonicalPath(answers[1]); err != nil {
		return "", "", "", err
	}
	if relPath, err = insideTop(top, root); err != nil {
		return "", "", "", fmt.Errorf("ci root: %w", err)
	}
	return commonDir, top, relPath, nil
}

// requestKey builds the key for root from Git and the resolved configuration.
// attestation supplies HEAD, the dirty flag and the input digest.
func requestKey(ctx context.Context, root string, opts Options, source KeySource, attestation Attestation) (RequestKey, error) {
	if attestation.Commit == "" {
		return RequestKey{}, errors.New("the queue needs a Git HEAD commit for the request key")
	}
	common, top, rel, err := KeyLocation(ctx, root)
	if err != nil {
		return RequestKey{}, err
	}
	if source.ConfigFile == "" {
		return RequestKey{}, errors.New("the queue needs the loaded config file for the request key")
	}
	configFile, err := canonicalPath(source.ConfigFile)
	if err != nil {
		return RequestKey{}, fmt.Errorf("config file: %w", err)
	}
	configRel, err := insideTop(top, configFile)
	if err != nil {
		return RequestKey{}, fmt.Errorf("config file: %w", err)
	}
	key := RequestKey{CommonDir: common, RelPath: rel, Subproject: opts.Subproject, Profile: opts.ProfileName, Head: attestation.Commit, ConfigPath: configRel, Fresh: opts.Fresh || opts.Profile.Fresh}
	for _, f := range source.EnvFiles {
		state, err := measureEnvFile(top, f.Path, f.Present)
		if err != nil {
			return RequestKey{}, err
		}
		key.EnvFiles = append(key.EnvFiles, state)
	}
	if attestation.Dirty == nil || *attestation.Dirty {
		if !attestation.Available || attestation.Before == "" {
			return RequestKey{}, errors.New("the queue cannot key a dirty tree without an input digest")
		}
		key.DirtyDigest = attestation.Before
	}
	return key, nil
}

// measureEnvFile is one env_file's EnvFileState: the symlink-resolved location
// (relative to top when inside it, absolute otherwise) and, when present, the
// sha256 hex of its contents. The synchronous key and the asynchronous request
// (dva TASK-637) measure with this one rule so equal inputs give equal keys.
func measureEnvFile(top, path string, present bool) (EnvFileState, error) {
	location := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(location); err == nil {
		location = resolved
	}
	state := EnvFileState{Location: location, Present: present}
	if present {
		// The run reads the file again; a change in between is the same race
		// a single-worktree run already has between load and execution.
		data, err := os.ReadFile(location)
		if err != nil {
			return EnvFileState{}, fmt.Errorf("env_file %s: %w", path, err)
		}
		sum := sha256.Sum256(data)
		state.Digest = hex.EncodeToString(sum[:])
	}
	if r, err := insideTop(top, location); err == nil {
		state.Location = r
	}
	return state, nil
}

// insideTop returns path relative to top, slash-separated, or an error when
// path is outside top.
func insideTop(top, path string) (string, error) {
	rel, err := filepath.Rel(top, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s is outside the worktree %s", path, top)
	}
	return filepath.ToSlash(rel), nil
}
