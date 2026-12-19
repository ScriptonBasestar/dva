package resourceadmission

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"time"
)

const recoveryReceiptSchema = "dva-resource-recovery/1"

type recoveryReceipt struct {
	Schema   string    `json:"schema"`
	Time     time.Time `json:"time"`
	Claim    []byte    `json:"claim_base64"`
	Evidence []byte    `json:"evidence_base64"`
}

// recoveryReceiptLimit bounds how much of a recovery receipt is read.
const recoveryReceiptLimit = 64 << 10

func readReceiptBytes(path string) ([]byte, error) {
	f, err := openReadOnlyReceipt(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, recoveryReceiptLimit+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if len(data) > recoveryReceiptLimit {
		return nil, fmt.Errorf("recovery receipt %s is too large", path)
	}
	return data, nil
}

// RecoveryReceiptAllowsRemoval reports whether the recovery receipt of a
// released claim lets the queue drain remove that claim's worktree (dva
// TASK-639). A claim that no longer exists was released by recovery; the
// receipt then records whether the workload was known to have ended.
//
//   - no receipt: true (nothing says the workload may still run)
//   - evidence with workload_state "unknown": false (an operator released
//     accounting without knowing the workload ended)
//   - any other evidence object: true
//   - an unreadable or malformed receipt, or one without an evidence object:
//     false and the error
//
// The receipt must be a current-user-owned regular file with mode 0400,
// opened without following a symlink.
func RecoveryReceiptAllowsRemoval(dir, id string) (bool, error) {
	if !recoveryID.MatchString(id) {
		return false, errors.New("invalid claim ID")
	}
	path := filepath.Join(dir, id+".recovery-receipt")
	data, err := readReceiptBytes(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var receipt struct {
		Schema   string `json:"schema"`
		Evidence []byte `json:"evidence_base64"`
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return false, fmt.Errorf("recovery receipt %s: %w", path, err)
	}
	if receipt.Schema != recoveryReceiptSchema {
		return false, fmt.Errorf("recovery receipt %s: unknown schema %q", path, receipt.Schema)
	}
	// Every recovery writes its evidence, so a receipt without an evidence
	// object (missing, empty or null evidence_base64, or JSON null inside)
	// proves nothing about the workload: keep the tree.
	if len(receipt.Evidence) == 0 {
		return false, fmt.Errorf("recovery receipt %s has no evidence", path)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(receipt.Evidence, &fields); err != nil {
		return false, fmt.Errorf("recovery receipt %s evidence: %w", path, err)
	}
	if fields == nil {
		return false, fmt.Errorf("recovery receipt %s evidence is not an object", path)
	}
	var evidence struct {
		WorkloadState string `json:"workload_state"`
	}
	if err := json.Unmarshal(receipt.Evidence, &evidence); err != nil {
		return false, fmt.Errorf("recovery receipt %s evidence: %w", path, err)
	}
	return evidence.WorkloadState != "unknown", nil
}
