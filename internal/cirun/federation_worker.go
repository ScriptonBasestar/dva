package cirun

import (
	"context"
	"errors"
	"os"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/federation"
)

var workerName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")

func (r QueueRequestRecord) localFederationKey() string {
	if r.ExpectedKey != "" {
		return r.FederationScope + ":" + r.ExpectedKey
	}
	return r.FederationScope
}

// PullVerification accepts only a locally selected profile at the clean HEAD
// already provisioned by the worker operator. No fetch, checkout or command
// is taken from the coordinator. The drain verifies the full key before claim.
func PullVerification(ctx context.Context, root, executor, profile, base, subproject string) (*IntakeResult, error) {
	if !workerName.MatchString(executor) || !workerName.MatchString(profile) {
		return nil, errors.New("worker requires a valid executor and profile")
	}
	c, err := federation.Load(os.Getenv(FederationEnv), root)
	if err != nil {
		return nil, err
	}
	key, job, err := c.Next(ctx, executor)
	if err != nil || job == nil {
		return nil, err
	}
	head, dirty, err := sourceCommit(ctx, root)
	if err != nil {
		return nil, err
	}
	if dirty == nil || *dirty || head != job.Head || job.Executor != executor || job.Profile != profile || job.Subproject != subproject || job.Base != base {
		return nil, errors.New("remote verification does not match the worker's clean HEAD and allowed scope")
	}
	store, err := HostRequestStore()
	if err != nil {
		return nil, err
	}
	result, err := SubmitQueueRequest(ctx, store, IntakeRequest{Dir: root, Profile: profile, Subproject: subproject, Head: head, Base: base, CheckDirty: true, ExpectedKey: key, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	return &result, err
}
