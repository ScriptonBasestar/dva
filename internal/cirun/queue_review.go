package cirun

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

// QueueReview describes local history only. Even a proven ancestor may need its
// own receipt, since a request may explicitly pin a commit.
type QueueReview struct {
	Class    string `json:"estimated_class,omitempty"`
	NewerID  string `json:"newer_request_id,omitempty"`
	Relation string `json:"relation,omitempty"`
}

// ReviewQueue takes a request-ordered snapshot after List has released its lock.
// Compare only the latest pending head in each worktree and scope, in linear
// time and with a shared deadline for all local Git lookups.
func ReviewQueue(ctx context.Context, records []QueueRequestRecord) map[string]QueueReview {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type scope struct {
		common, top, rel, config, keyConfig, profile, subproject, base, format string
		uid                                                                    int
	}
	latest := make(map[scope]*QueueRequestRecord)
	out := make(map[string]QueueReview)
	for i := len(records) - 1; i >= 0; i-- {
		r := &records[i]
		if r.State != RequestPending {
			continue
		}
		review := QueueReview{Class: estimateOf(*r).Class}
		out[r.ID] = review
		if r.Fresh || r.Attempts != 0 || !r.RetryQueuedAt.IsZero() || !r.FirstClaimedAt.IsZero() || len(r.DrainAttempts) > 0 || r.RequestedAt.IsZero() {
			continue
		}
		k := scope{r.CommonDir, r.Top, r.RelPath, r.ConfigPath, r.KeyConfigPath, r.Profile, r.Subproject, r.Base, r.ObjectFormat, r.UID}
		newer := latest[k]
		if newer == nil {
			latest[k] = r
			continue
		}
		if r.Head == newer.Head || !r.RequestedAt.Before(newer.RequestedAt) || !slices.Equal(r.EnvFiles, newer.EnvFiles) {
			continue
		}
		review.NewerID = newer.ID
		review.Relation = queueAncestry(ctx, r, newer.Head)
		out[r.ID] = review
	}
	return out
}

func queueAncestry(ctx context.Context, older *QueueRequestRecord, head string) string {
	pattern := hexObjectName[older.ObjectFormat]
	if ctx.Err() != nil || !filepath.IsAbs(older.CommonDir) || pattern == nil || !pattern.MatchString(older.Head) || !pattern.MatchString(head) {
		return "unknown"
	}
	cmd := requestGit(ctx, "", "--no-replace-objects", "--no-lazy-fetch", "--git-dir="+older.CommonDir, "merge-base", "--is-ancestor", older.Head, head)
	err := cmd.Run()
	if err == nil {
		return "ancestor"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "not_proven"
	}
	return "unknown"
}
