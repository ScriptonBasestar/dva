package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/federation"
)

// ReceiptStoreEnv is an operator opt-in, never a value from a project's env_file.
const ReceiptStoreEnv = "DVA_CI_RECEIPT_FILE"

func storeProfile(contract, name string, fresh bool, external int) bool {
	return os.Getenv(FederationEnv) == "" && os.Getenv(ReceiptStoreEnv) != "" &&
		contract == config.StandardCIContract && (name == "full" || name == "integrate") && !fresh && external == 0
}

func UseReceiptStore(o Options) bool {
	return o.Scope == "full" && o.ProfileName == o.Entrypoint && storeProfile(o.Contract, o.Entrypoint, o.Fresh || o.Profile.Fresh, len(o.Profile.ExternalGitInputs))
}

func sharingPath() string {
	if path := os.Getenv(FederationEnv); path != "" {
		return path
	}
	return os.Getenv(ReceiptStoreEnv)
}

// The object store holds completed successes only. A miss grants no lease and
// does not prevent a concurrent machine from doing the same work.
func (f *federationRun) lookup(ctx context.Context, o Options) (*federation.Lease, error) {
	if !f.client.IsStore() {
		return f.observe(ctx)
	}
	payload, err := f.client.ReadStore(ctx, f.key)
	if err == nil {
		err = validateStoredResult(payload, o, time.Now())
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		fmt.Fprintf(os.Stderr, "dva ci: shared receipt unavailable (%v), using local checks\n", err)
		return &federation.Lease{State: "pending"}, nil
	}
	return &federation.Lease{State: "pass", Payload: payload}, nil
}

func validateStoredResult(payload []byte, o Options, now time.Time) error {
	steps := executionProfile(o).Steps
	var e sharedEvidence
	if json.Unmarshal(payload, &e) != nil || !safeID(e.Run) || e.Started.IsZero() || e.Finished.Before(e.Started) || e.Finished.After(now) || now.Sub(e.Finished) > 24*time.Hour || len(e.Steps) == 0 || len(e.Steps) != len(steps) {
		return errors.New("invalid or expired shared result")
	}
	success := false
	for i, s := range e.Steps {
		if s.Name != steps[i].Name || s.LaunchFailed || s.UnverifiedExitCode != 0 || (s.Status != "succeeded" && s.Status != "skipped") {
			return errors.New("unexpected shared step")
		}
		if i == 0 && o.Request != nil && o.Profile.QueuePrepare != nil {
			if s.Status != "succeeded" {
				return errors.New("shared queue preparation did not succeed")
			}
			continue
		}
		success = success || s.Status == "succeeded"
	}
	if !success {
		return errors.New("no successful shared step")
	}
	return nil
}

func (f *federationRun) runStore(ctx context.Context, o Options, local func() (Report, error)) (Report, error) {
	r, err := local()
	if err != nil || !f.client.CanPublish() || r.Status != "succeeded" || r.SharedRun != "" || !matchesCIContractEvidence(r, o) {
		return r, err
	}
	outcome, payload, proofErr := evidenceFor(r, f.input)
	if proofErr == nil {
		proofErr = f.snapshot.check()
	}
	if proofErr == nil && outcome == "pass" {
		proofErr = validateStoredResult(payload, o, time.Now())
	}
	if proofErr != nil {
		return r, fmt.Errorf("shared receipt evidence: %w", proofErr)
	}
	if outcome == "pass" {
		if writeErr := f.client.WriteStore(ctx, f.key, payload); writeErr != nil {
			fmt.Fprintf(os.Stderr, "dva ci: shared receipt upload failed (%v), retaining local result\n", writeErr)
		}
	}
	return r, nil
}

func queueStoreScope(root string) (string, error) {
	c, err := federation.LoadStore(sharingPath(), root)
	if err != nil {
		return "", err
	}
	return federationScope(c)
}
