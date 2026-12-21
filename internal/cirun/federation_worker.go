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
	if os.Getenv(FederationEnv) == "" {
		return nil, errors.New("worker requires a federation policy")
	}
	head, dirty, err := sourceCommit(ctx, root)
	if err != nil {
		return nil, err
	}
	if dirty == nil || *dirty {
		return nil, errors.New("remote verification does not match the worker's clean HEAD and allowed scope")
	}
	in := IntakeRequest{Dir: root, Profile: profile, Subproject: subproject, Head: head, Base: base, CheckDirty: true, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	rec, refused, err := prepareQueueRequest(ctx, in, nil)
	if err != nil || refused != nil {
		return refused, err
	}
	dc, _, skip := resolveDrainConfig(ctx, rec, rec.Top, nil)
	if skip != nil {
		return nil, skip
	}
	run, err := prepareFederation(ctx, dc.opts, nil, &rec, dc.envFiles)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, errors.New("missing worker federation identity")
	}
	key, job, generation, err := run.client.Next(ctx, run.key, federation.Job{Head: rec.Head, Base: rec.Base, Profile: rec.Profile, Subproject: rec.Subproject, Executor: executor})
	if err != nil || job == nil {
		return nil, err
	}
	store, err := HostRequestStore()
	if err != nil {
		return nil, err
	}
	in.ExpectedKey, in.ExpectedGeneration = key, generation
	result, err := SubmitQueueRequest(ctx, store, in)
	return &result, err
}
