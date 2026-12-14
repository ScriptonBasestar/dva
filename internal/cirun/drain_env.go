package cirun

import (
	"context"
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
