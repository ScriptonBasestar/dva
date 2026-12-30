package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// verifyReclaimedEnv permits a change of root, never a change of input.
// Check all declarations before opening any file in the detached checkout.
func verifyReclaimedEnv(ctx context.Context, c *config.Config, rec QueueRequestRecord, top string) error {
	decls := c.AllEnvFileConfigs()
	if len(decls) != len(rec.EnvFiles) {
		return errors.New("env_file declaration count changed")
	}
	scope := c.EnvFileScope()
	for i, decl := range decls {
		f := rec.EnvFiles[i]
		path, failure := config.ResolveEnvFilePath(decl.Path, scope)
		if failure != nil || filepath.IsAbs(path) || filepath.Join(requesterConfigDir(rec), path) != f.Path {
			return fmt.Errorf("cannot relocate env_file %s", decl.Path)
		}
		rel, err := insideTop(top, filepath.Join(c.FileDir(), path))
		if err != nil || rel != f.Location || !filepath.IsLocal(rel) {
			return fmt.Errorf("env_file location changed: %s", decl.Path)
		}
		if err := checkEnvBlob(ctx, top, rec.Head, rel, f.Present); err != nil {
			return err
		}
	}
	files, _, err := inspectEnvFilesAt(c, c.FileDir(), top)
	if err != nil {
		return err
	}
	for i := range files {
		files[i].Pinned = rec.EnvFiles[i].Pinned
		files[i].Path = filepath.Join(rec.Top, filepath.FromSlash(files[i].Location))
	}
	return sameEnvFiles(rec.EnvFiles, files)
}

func checkEnvBlob(ctx context.Context, top, head, rel string, present bool) error {
	path := top
	for part := range strings.SplitSeq(rel, "/") {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) && !present {
			break
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("unsafe env_file path: %s", rel)
		}
	}
	kind, err := headObjectKind(ctx, top, head, rel)
	if err != nil {
		return err
	}
	if (present && kind != "blob") || (!present && kind != "missing") {
		return fmt.Errorf("env_file %s does not match the queued commit", rel)
	}
	return nil
}

// pinnedEnvFiles measures tracked relative inputs from the requested commit.
// Untracked and external files keep their submitting-checkout identity.
func pinnedEnvFiles(ctx context.Context, c *config.Config, loc requestLocation) ([]RequestEnvFile, []string, error) {
	var files []RequestEnvFile
	var missing []string
	scope := c.EnvFileScope()
	for _, decl := range c.AllEnvFileConfigs() {
		path, failure := config.ResolveEnvFilePath(decl.Path, scope)
		if failure != nil {
			return nil, nil, fmt.Errorf("env_file %s did not resolve to a path", decl.Path)
		}
		if !filepath.IsAbs(path) {
			absolute := filepath.Join(c.FileDir(), path)
			if rel, err := insideTop(loc.top, absolute); err == nil && filepath.IsLocal(rel) {
				kind, data, err := headObject(ctx, loc.top, loc.head, rel)
				if err != nil {
					return nil, nil, err
				}
				if kind == "blob" {
					sum := sha256.Sum256(data)
					files = append(files, RequestEnvFile{Path: absolute, Location: rel, Present: true, Digest: hex.EncodeToString(sum[:]), Pinned: true})
					continue
				}
				if kind != "missing" {
					return nil, nil, fmt.Errorf("unsafe pinned env_file %s (%s)", decl.Path, kind)
				}
			}
		}
		single := *c
		single.EnvFile = []any{map[string]any{"path": decl.Path, "required": decl.Required}}
		local, absent, err := inspectEnvFilesAt(&single, c.FileDir(), loc.top)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, local...)
		missing = append(missing, absent...)
	}
	return files, missing, nil
}

// Bind each tracked input to the detached checkout, preserving declaration
// order and keeping ignored local inputs in the original checkout.
func bindPinnedEnv(ctx context.Context, c *config.Config, rec QueueRequestRecord, top string) error {
	decls := c.AllEnvFileConfigs()
	if len(decls) != len(rec.EnvFiles) {
		return errors.New("env_file declaration count changed")
	}
	var inputs []any
	scope := c.EnvFileScope()
	for i, d := range decls {
		f := rec.EnvFiles[i]
		if f.Pinned {
			path, failure := config.ResolveEnvFilePath(d.Path, scope)
			if failure != nil || filepath.IsAbs(path) || filepath.Join(requesterConfigDir(rec), path) != f.Path {
				return fmt.Errorf("cannot relocate env_file %s", d.Path)
			}
			rel, err := insideTop(top, filepath.Join(c.FileDir(), path))
			if err != nil || !filepath.IsLocal(rel) || rel != f.Location {
				return fmt.Errorf("env_file location changed: %s", d.Path)
			}
			if err := checkEnvBlob(ctx, top, rec.Head, rel, true); err != nil {
				return err
			}
			d.Path = filepath.Join(top, filepath.FromSlash(rel))
		}
		inputs = append(inputs, map[string]any{"path": d.Path, "required": d.Required})
	}
	c.EnvFile = inputs
	return nil
}
