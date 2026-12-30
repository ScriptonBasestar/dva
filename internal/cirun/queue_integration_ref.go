package cirun

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	"gopkg.in/yaml.v3"
)

// Resolve repository intent at the queued revision. Only the primary checkout
// fallback is common to multiple revisions of the same clone.
func inferredQueueTarget(ctx context.Context, r QueueRequestRecord, primary map[string]string) string {
	if !filepath.IsAbs(r.CommonDir) || hexObjectName[r.ObjectFormat] == nil || !hexObjectName[r.ObjectFormat].MatchString(r.Head) {
		return ""
	}
	const path = ".gz-git.yaml"
	entry, err := boundedOutput(requestGit(ctx, r.CommonDir, "--no-replace-objects", "--no-lazy-fetch", "ls-tree", r.Head, "--", path), 4096)
	if err != nil {
		return ""
	}
	if len(entry) != 0 {
		// Only a regular file in the commit can declare a target.
		if !bytes.HasPrefix(entry, []byte("100644 blob ")) && !bytes.HasPrefix(entry, []byte("100755 blob ")) {
			return ""
		}
		data, err := boundedOutput(requestGit(ctx, r.CommonDir, "--no-replace-objects", "--no-lazy-fetch", "cat-file", "blob", r.Head+":"+path), 1<<20)
		if err != nil {
			return ""
		}
		if name, declared := integrationDeclaration(data); declared {
			return name
		}
	}
	// A branch-local request may have captured the primary before DVA
	// understood integration declarations. With no declaration, keep that
	// original choice even if the primary checkout has since moved.
	if r.PendingTarget != "" {
		name, ok := strings.CutPrefix(r.PendingTarget, queueTargetRemote)
		if !ok || !config.PlainBranchName(name) {
			return ""
		}
		return name
	}
	if name, known := primary[r.CommonDir]; known {
		return name
	}
	name := primaryQueueTarget(ctx, r.CommonDir)
	if primary != nil {
		primary[r.CommonDir] = name
	}
	return name
}

// Malformed or ambiguous declarations disable cross-worktree inference.
// An absent declaration permits the ordinary tracked-checkout fallback.
func integrationDeclaration(data []byte) (string, bool) {
	var doc struct {
		Branch struct {
			Integration yaml.Node `yaml:"integrationBranch"`
		} `yaml:"branch"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return "", false
	} else if err != nil || !errors.Is(dec.Decode(new(yaml.Node)), io.EOF) {
		return "", true
	}
	n := doc.Branch.Integration
	if n.Kind == 0 {
		return "", false
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" || !config.PlainBranchName(n.Value) {
		return "", true
	}
	return n.Value, true
}
