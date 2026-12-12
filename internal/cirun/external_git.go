package cirun

import (
	"bytes"
	"context"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// hashExternalGitInputs measures separate checkouts before admission and when
// deciding whether a completed execution is still valid for its caller.
func hashExternalGitInputs(ctx context.Context, h hash.Hash, root string, inputs []config.CIExternalGitInput) error {
	for _, input := range inputs {
		path := input.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("external git input %q: %w", input.Path, err)
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return err
		}
		top, err := gitStdout(ctx, path, "rev-parse", "--show-toplevel")
		if err != nil {
			return fmt.Errorf("external git input %q: %w", input.Path, gitError(err))
		}
		topPath, err := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
		if err != nil || topPath != path {
			return fmt.Errorf("external git input %q must name the checkout root", input.Path)
		}
		status, err := gitStdout(ctx, path, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil {
			return fmt.Errorf("external git input %q status: %w", input.Path, gitError(err))
		}
		if len(status) != 0 {
			return fmt.Errorf("external git input %q has uncommitted changes", input.Path)
		}
		head, err := gitStdout(ctx, path, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return fmt.Errorf("external git input %q HEAD: %w", input.Path, gitError(err))
		}
		base, err := gitStdout(ctx, path, "rev-parse", "--verify", "--end-of-options", input.Base+"^{commit}")
		if err != nil {
			return fmt.Errorf("external git input %q base: %w", input.Path, gitError(err))
		}
		if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
			return fmt.Errorf("external git input %q has no checkout metadata: %w", input.Path, err)
		}
		_, _ = fmt.Fprintf(h, "external-git\x00%s\x00%s\x00%s\x00%s\x00", path, input.Base, bytes.TrimSpace(head), bytes.TrimSpace(base))
	}
	return nil
}
