package resourceadmission

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// readRecoveryClaim always prefers the live record. Only a missing record
// warrants looking for an earlier release, including between plan and apply.
func readRecoveryClaim(dir, id string) ([]byte, error) {
	if !recoveryID.MatchString(id) {
		return nil, errors.New("invalid claim ID")
	}
	data, err := readRecoveryFile(filepath.Join(dir, id+".json"), 8192)
	if !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	archive, archiveErr := readRecoveryFile(filepath.Join(dir, id+".released"), 8192)
	if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read archived claim %s: %w", id, archiveErr)
	}
	raw, receiptErr := readReceiptBytes(filepath.Join(dir, id+".recovery-receipt"))
	if errors.Is(archiveErr, os.ErrNotExist) && errors.Is(receiptErr, os.ErrNotExist) {
		return nil, fmt.Errorf("resource claim %s not found: %w", id, err)
	}
	if receiptErr != nil {
		return nil, fmt.Errorf("cannot verify release of resource claim %s: %w", id, receiptErr)
	}
	if archiveErr != nil || !matchesRelease(id, archive, raw) {
		return nil, fmt.Errorf("cannot verify release of resource claim %s: incomplete or inconsistent recovery records", id)
	}
	return nil, fmt.Errorf("resource claim %s already released; no recovery needed", id)
}

// The receipt is written before the archive rename. Neither alone proves a
// release. This is only an accounting diagnostic, never proof of process exit.
func matchesRelease(id string, archive, raw []byte) bool {
	var receipt recoveryReceipt
	var claim entry
	var evidence RecoveryEvidence
	return json.Unmarshal(raw, &receipt) == nil && receipt.Schema == recoveryReceiptSchema &&
		!receipt.Time.IsZero() && bytes.Equal(receipt.Claim, archive) &&
		json.Unmarshal(archive, &claim) == nil && claim.ID == id && claim.State == "running" &&
		json.Unmarshal(receipt.Evidence, &evidence) == nil && evidence.ClaimID == id &&
		evidence.ClaimSHA256 == sha256Hex(archive) && evidence.PolicyFingerprint == claim.Policy
}
