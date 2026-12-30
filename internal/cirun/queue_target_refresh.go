package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// RefreshQueueTarget is opt-in. The caller selects a local checkout as well as
// a request. Never contact a remote selected solely by a shared queue record.
func (s RequestStore) RefreshQueueTarget(ctx context.Context, root, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := s.Get(id)
	if err != nil {
		return "", err
	}
	if r.State != RequestPending || r.QueuePurpose != "optional" || r.UID != os.Getuid() ||
		r.QueueSeries != "" || r.Executor != "" || r.FederationScope != "" || r.Fresh ||
		r.QueuePolicy == "all" || r.Attempts != 0 || r.LiveJoins == nil || *r.LiveJoins != 0 {
		return "", ErrRequestNotCancellable
	}
	eligible := r
	if eligible.QueuePolicy == "" && eligible.ReplacementOff == replacementOffPolicy {
		eligible.QueuePolicy = "latest-pending"
	}
	if (eligible.QueuePolicy != "latest-pending" && eligible.QueuePolicy != "latest-only") || !eligible.replaceableHistory() {
		return "", ErrRequestNotCancellable
	}
	common, err := requestGitOutput(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || strings.TrimSuffix(common, "\n") != r.CommonDir {
		return "", errors.New("refresh requires a checkout of the queued repository")
	}
	ref := r.PendingTarget
	if r.targetGroup() {
		ref = r.SupersedeBranch
	}
	if ref == "" {
		target, ok := backlogPolicy(ctx, r)
		if !ok {
			return "", ErrRequestNotCancellable
		}
		if target == "" {
			target = inferredQueueTarget(ctx, r, nil)
		}
		ref = queueTargetRemote + target
	}
	name, ok := strings.CutPrefix(ref, queueTargetRemote)
	if !ok || !config.PlainBranchName(name) || name == "HEAD" {
		return "", errors.New("no unambiguous origin integration branch to refresh")
	}
	if err := refreshTrackingRef(ctx, root, name, r.ObjectFormat); err != nil {
		return "", err
	}
	if reason := targetContains(ctx, r, ref); reason != "" {
		return "", fmt.Errorf("refreshed %s cannot cover the selected request: %s", ref, reason)
	}
	return ref, nil
}

// Fetch only the advertised commit. Ignore configured destination refspecs,
// then compare-and-swap a single tracking ref after proving fast-forward.
func refreshTrackingRef(ctx context.Context, root, name, format string) error {
	branch, ref := queueBranchPrefix+name, queueTargetRemote+name
	out, err := requestGitOutput(ctx, root, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", ref)
	if err != nil {
		return errors.New("cannot inspect tracking ref")
	}
	old := ""
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(line, ref+" "); ok {
			var sym string
			old, sym, _ = strings.Cut(rest, " ")
			if sym != "" {
				return errors.New("refusing symbolic tracking ref")
			}
		}
	}
	if requestGit(ctx, root, "remote", "get-url", "origin").Run() != nil {
		return errors.New("origin remote is not configured")
	}
	remote := func(args ...string) ([]byte, error) {
		cmd := requestGit(ctx, root, args...)
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
		return boundedOutput(cmd, 4096)
	}
	data, err := remote("ls-remote", "--refs", "--exit-code", "origin", branch)
	tip, found, _ := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\t")
	if err != nil || found != branch || hexObjectName[format] == nil || !hexObjectName[format].MatchString(tip) {
		return fmt.Errorf("cannot resolve origin branch %s", branch)
	}
	if tip == old {
		return nil
	}
	if _, err := remote("fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--no-auto-maintenance", "--refmap=", "origin", tip); err != nil {
		return fmt.Errorf("cannot fetch origin branch %s", branch)
	}
	if old != "" && requestGit(ctx, root, "--no-replace-objects", "--no-lazy-fetch", "merge-base", "--is-ancestor", old, tip).Run() != nil {
		return errors.New("tracking update is not a proven fast-forward")
	}
	if err := requestGit(ctx, root, "update-ref", "--no-deref", ref, tip, old).Run(); err != nil {
		return fmt.Errorf("cannot advance %s; check concurrent changes", ref)
	}
	return nil
}
