package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// ValidateStagedSyntax is shared by the read-only classifier and actual intake.
// An index belongs to one worktree, so never dispatch it to another executor.
func (in IntakeRequest) ValidateStagedSyntax() error {
	if in.Head != "" || in.Executor != "" || in.QueueSeries != "" || (in.Policy != "" && in.Policy != "all") {
		return errors.New("--staged requires local intake without --head, --executor or --queue-series and only allows --policy all")
	}
	if in.QueuePurpose != "required" && in.QueuePurpose != "user" {
		return errors.New("--staged requires --queue-purpose required or user")
	}
	if in.Base != "" && !hexObjectName["sha1"].MatchString(in.Base) && !hexObjectName["sha256"].MatchString(in.Base) {
		return errors.New("--base requires a full lowercase commit ID")
	}
	if in.Priority != "" {
		return validateQueuePriority(in.Priority)
	}
	return nil
}

// stagedCommit snapshots the index, not the filesystem. A fixed identity and
// timestamp make the same (parent, tree) join the same queue key on retries.
func stagedCommit(ctx context.Context, loc requestLocation) (head, tree string, err error) {
	if os.Getenv("GIT_INDEX_FILE") != "" || os.Getenv(FederationEnv) != "" {
		return "", "", errors.New("--staged requires the worktree index and a local queue")
	}
	ctx = localQueueContext(ctx)
	out, err := requestGitOutput(ctx, loc.top, "write-tree")
	if err != nil {
		return "", "", fmt.Errorf("write staged tree: %w", err)
	}
	tree = strings.TrimSpace(out)
	if !hexObjectName[loc.objectFormat].MatchString(tree) {
		return "", "", errors.New("invalid staged tree ID")
	}
	parentTree, err := requestGitOutput(ctx, loc.top, "rev-parse", "--verify", loc.head+"^{tree}")
	if err != nil {
		return "", "", err
	}
	if tree == strings.TrimSpace(parentTree) {
		return "", "", errors.New("--staged requires staged changes relative to HEAD")
	}
	cmd := requestGit(ctx, loc.top, "hash-object", "-t", "commit", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(stagedObject(tree, loc.head))
	raw, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("write staged snapshot: %w", err)
	}
	head = strings.TrimSpace(string(raw))
	if !hexObjectName[loc.objectFormat].MatchString(head) {
		return "", "", errors.New("invalid staged snapshot ID")
	}
	current, err := requestGitOutput(ctx, loc.top, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || strings.TrimSpace(current) != loc.head {
		return "", "", errors.New("HEAD changed during staged snapshot")
	}
	return head, tree, nil
}

func stagedObject(tree, parent string) string {
	// Hash canonical commit bytes so signing, user identity, log encoding and
	// wall clock settings cannot change this private, non-branch object.
	const who = "DVA CI <ci@dva.invalid> 1000000000 +0000"
	return fmt.Sprintf("tree %s\nparent %s\nauthor %s\ncommitter %s\n\nDVA staged CI snapshot\n", tree, parent, who, who)
}

// Only an exact intake snapshot supplies a staged comparison to CI steps.
// Validate the pinned object, not the current state of the requester.
func verifyStagedObject(ctx context.Context, top string, r QueueRequestRecord) error {
	pattern := hexObjectName[r.ObjectFormat]
	if pattern == nil || !pattern.MatchString(r.Head) || !pattern.MatchString(r.StagedParent) || !pattern.MatchString(r.StagedTree) {
		return errors.New("invalid staged snapshot binding")
	}
	raw, err := requestGitOutput(localQueueContext(ctx), top, "cat-file", "commit", r.Head)
	if err != nil {
		return fmt.Errorf("read staged snapshot: %w", err)
	}
	if raw != stagedObject(r.StagedTree, r.StagedParent) {
		return errors.New("staged snapshot does not match recorded tree and parent")
	}
	return nil
}

// One private ref per request protects the synthetic commit from GC until the
// terminal record is durable. Compare-and-delete never touches a moved ref.
func (r QueueRequestRecord) stagedRef(create bool) error {
	pattern := hexObjectName[r.ObjectFormat]
	if !ValidRequestID(r.ID) || pattern == nil || !pattern.MatchString(r.Head) || !pattern.MatchString(r.StagedParent) || !pattern.MatchString(r.StagedTree) || r.CommonDir == "" {
		return errors.New("invalid staged snapshot binding")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ref := "refs/dva/ci/staged/" + r.ID
	args := []string{"--git-dir=" + r.CommonDir, "update-ref", "--no-deref"}
	if create {
		args = append(args, ref, r.Head, "")
	} else {
		args = append(args, "-d", ref, r.Head)
	}
	_, err := requestGitOutput(ctx, "", args...)
	return err
}
