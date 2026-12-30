package cirun

import (
	"context"
	"strings"
)

// replacementCovers is shared by admission, drain, and result replay. The
// caller has already checked scope, intent, profile and environment equality.
func replacementCovers(ctx context.Context, prior, next QueueRequestRecord) bool {
	relation := queueAncestry(ctx, &prior, next.Head)
	if relation == "ancestor" {
		return true
	}
	if relation != "not_proven" || !prior.transferableRequired() || !next.transferableRequired() {
		return false
	}
	return exactReplay(ctx, prior, next)
}

func exactReplay(ctx context.Context, prior, next QueueRequestRecord) bool {
	// A single-commit replay onto a descendant of its old parent is
	// lossless only when every changed path, mode and both blob IDs agree.
	// Never rely on a subject, a task label or whitespace-normalized patch IDs.
	parent, delta := requiredDelta(ctx, prior)
	newerParent, newerDelta := requiredDelta(ctx, next)
	if parent == "" || newerParent == "" || delta == "" || delta != newerDelta {
		return false
	}
	prior.Head = parent
	return queueAncestry(ctx, &prior, newerParent) == "ancestor"
}

func requiredDelta(ctx context.Context, r QueueRequestRecord) (string, string) {
	git := func(args ...string) (string, error) {
		return requestGitOutput(ctx, "", append([]string{"--no-replace-objects", "--no-lazy-fetch", "--git-dir=" + r.CommonDir}, args...)...)
	}
	parents, err := git("rev-list", "-1", "--parents", r.Head)
	fields := strings.Fields(parents)
	if err != nil || len(fields) != 2 || fields[0] != r.Head {
		return "", ""
	}
	raw, err := git("diff-tree", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-abbrev", "--raw", "-r", "-z", fields[1], r.Head)
	if err != nil {
		return "", ""
	}
	return fields[1], raw
}
