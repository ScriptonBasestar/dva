package resourceadmission

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// InspectRecovery derives both values from the same live record. Only
// recovery reports previous releases. Liveness consumers such as queue drain
// need the original missing-file error to apply their own receipt policy.
func InspectRecovery(dir, id string) (string, ClaimLiveness, error) {
	if !recoveryID.MatchString(id) {
		return "", ClaimLiveness{}, errors.New("invalid claim ID")
	}
	e, data, err := readClaim(dir, id)
	if err != nil {
		return "", ClaimLiveness{}, recoveryLookupError(dir, id, err)
	}
	return sha256Hex(data), claimLiveness(e), nil
}

// Also used under the recovery locks if another actor released the claim
// between preview and apply.
func recoveryLookupError(dir, id string, err error) error {
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	archive, archiveErr := readRecoveryFile(filepath.Join(dir, id+".released"), 8192)
	if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
		return fmt.Errorf("read archived claim %s: %w", id, archiveErr)
	}
	raw, receiptErr := readReceiptBytes(filepath.Join(dir, id+".recovery-receipt"))
	if errors.Is(archiveErr, os.ErrNotExist) && errors.Is(receiptErr, os.ErrNotExist) {
		return fmt.Errorf("resource claim %s not found: %w", id, err)
	}
	if receiptErr != nil {
		return fmt.Errorf("cannot verify release of resource claim %s: %w", id, receiptErr)
	}
	if archiveErr != nil || !matchesRelease(id, archive, raw) {
		return fmt.Errorf("cannot verify release of resource claim %s: incomplete or inconsistent recovery records", id)
	}
	return fmt.Errorf("resource claim %s already released; no recovery needed", id)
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
