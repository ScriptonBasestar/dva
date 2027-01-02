package cirun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/config"
)

const queueMergeFile = "dva-queue-merge.json"

// hostRequiredPolicy reads the device default for profiles without their own
// queue_required_policy. Older binaries reject unknown fields in the priority
// file, so the default has a sibling file. A missing file changes nothing.
func hostRequiredPolicy() (string, error) {
	policy, ok := os.LookupEnv(queuePolicyEnv)
	if !ok || !filepath.IsAbs(policy) {
		return "", nil
	}
	path := filepath.Join(filepath.Dir(policy), queueMergeFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	invalid := func(err error) (string, error) {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return invalid(errors.New("expected regular file"))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	fields, err := policyObject(data)
	if err != nil {
		return invalid(err)
	}
	if len(fields) != 2 || string(fields["version"]) != "1" || string(fields["queue_required_policy"]) != `"cumulative"` {
		return invalid(errors.New(`expected version 1 and queue_required_policy "cumulative"`))
	}
	return "cumulative", nil
}

// bindHostPolicy records the device default on a landed required range. The
// record keeps it, so a drain or lookup in another environment agrees with the
// submission. Any declaration in the profile wins. Base-independent requests
// already merge across ranges, and requests without a landed range stay as is.
func (r *QueueRequestRecord) bindHostPolicy(p config.CIProfile) error {
	if p.QueueRequiredPolicy != "" || !r.transferableRequired() || !r.targetGroup() || r.Base == "" ||
		r.BaseIndependent || p.Purpose == "release" || len(p.ExternalGitInputs) != 0 {
		return nil
	}
	policy, err := hostRequiredPolicy()
	r.HostRequiredPolicy = policy
	return err
}

// requiredPolicyOf is the declared policy, or the device default bound at
// submission when the profile declares none.
func (r QueueRequestRecord) requiredPolicyOf(p config.CIProfile) string {
	if p.QueueRequiredPolicy == "" && r.transferableRequired() {
		return r.HostRequiredPolicy
	}
	return p.QueueRequiredPolicy
}
