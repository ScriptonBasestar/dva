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
		if names, declared := integrationDeclaration(data); declared {
			return selectIntegrationBranch(ctx, r.CommonDir, names)
		}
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
func integrationDeclaration(data []byte) ([]string, bool) {
	var doc struct {
		Branch struct {
			Integration yaml.Node `yaml:"integrationBranch"`
		} `yaml:"branch"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return nil, false
	} else if err != nil || !errors.Is(dec.Decode(new(yaml.Node)), io.EOF) {
		return nil, true
	}
	n := doc.Branch.Integration
	if n.Kind == 0 {
		return nil, false
	}
	nodes := []*yaml.Node{&n}
	if n.Kind == yaml.SequenceNode {
		nodes = n.Content
	}
	var names []string
	for _, item := range nodes {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" || !config.PlainBranchName(item.Value) {
			return nil, true
		}
		names = append(names, item.Value)
	}
	return names, true
}

// Match declaration order, never the order of Git's output or which branch
// happens to contain this particular candidate.
func selectIntegrationBranch(ctx context.Context, common string, names []string) string {
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return names[0]
	}
	refs, err := requestGitOutput(ctx, common, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes/origin")
	if err != nil {
		return ""
	}
	present := map[string]bool{}
	for ref := range strings.SplitSeq(refs, "\n") {
		present[ref] = true
	}
	for _, name := range names {
		if present[queueBranchPrefix+name] || present[queueTargetRemote+name] {
			return name
		}
	}
	return ""
}
