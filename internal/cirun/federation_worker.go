package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/federation"
)

var workerName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")

func (r QueueRequestRecord) localFederationKey() string {
	if r.ExpectedKey != "" {
		return fmt.Sprintf("%s:%s:%d", r.FederationScope, r.ExpectedKey, r.ExpectedGeneration)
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
	head, dirty, err := sourceCommit(ctx, root)
	if err != nil {
		return nil, err
	}
	if dirty == nil || *dirty {
		return nil, errors.New("remote verification does not match the worker's clean HEAD and allowed scope")
	}
	key, job, generation, err := c.Next(ctx, federation.Job{Head: head, Base: base, Profile: profile, Subproject: subproject, Executor: executor})
	if err != nil || job == nil {
		return nil, err
	}
	store, err := HostRequestStore()
	if err != nil {
		return nil, err
	}
	result, err := SubmitQueueRequest(ctx, store, IntakeRequest{Dir: root, Profile: profile, Subproject: subproject, Head: head, Base: base, CheckDirty: true, ExpectedKey: key, ExpectedGeneration: generation, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	return &result, err
}
