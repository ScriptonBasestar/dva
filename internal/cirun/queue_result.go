package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrResultUnavailable covers records without proof of one owned, terminal run.
var ErrResultUnavailable = errors.New("queue result unavailable")

// QueueResult exposes only the verified outcome. Binding identifies the exact
// stored request bytes. It is a comparison value, not authorization.
type QueueResult struct {
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	Binding   string `json:"binding"`
	Outcome   string `json:"outcome"`
	Attempt   int    `json:"attempt"`
	AttemptID string `json:"attempt_id"`
}

func bindRequest(data []byte, r QueueRequestRecord, binding *string) error {
	// A missing UID must not be interpreted as UID zero.
	var fields struct {
		UID *int `json:"uid"`
	}
	if json.Unmarshal(data, &fields) != nil || fields.UID == nil || *fields.UID != r.UID || r.UID != os.Getuid() || r.UID != os.Geteuid() {
		return ErrResultUnavailable
	}
	digest := sha256.Sum256(data)
	*binding = hex.EncodeToString(digest[:])
	return nil
}

// GetBound reads an owned request and its binding from a single snapshot.
func (s RequestStore) GetBound(id string) (QueueRequestRecord, string, error) {
	var binding string
	r, err := s.bound(id, &binding, nil)
	return r, binding, err
}

// QueueDiagnostics counts step outcomes without exposing project names or output.
// Counts describe the receipt; they never replace its terminal outcome.
type QueueDiagnostics struct {
	JUnit *JUnitSummary `json:"junit,omitempty"`
	QueueResult
	UnverifiedSteps  int `json:"unverified_steps"`
	OtherFailedSteps int `json:"other_failed_steps"`
	standard         *QueueStandardEvidence
}

// QueueStandardEvidence is the standard CI metadata from the bound receipt.
type QueueStandardEvidence struct {
	Contract         string `json:"contract"`
	ContractRevision string `json:"contract_revision"`
	Entrypoint       string `json:"entrypoint"`
	Scope            string `json:"scope"`
	Satisfied        bool   `json:"satisfied"`
}

// QueueStandardResult opts in to standard evidence without changing version 1.
type QueueStandardResult struct {
	QueueResult
	Standard *QueueStandardEvidence `json:"standard,omitempty"`
}

// Result checks a single request without scanning the receipt directory.
func (s RequestStore) Result(id string) (QueueResult, error) {
	var detail QueueDiagnostics
	var binding string
	_, err := s.bound(id, &binding, &detail)
	result := detail.QueueResult
	if err == nil {
		result.Version = 1
	}
	return result, err
}

// ResultStandard returns only standard fields from the same verified snapshot.
func (s RequestStore) ResultStandard(id string) (QueueStandardResult, error) {
	var detail QueueDiagnostics
	var binding string
	_, err := s.bound(id, &binding, &detail)
	if err != nil {
		return QueueStandardResult{}, err
	}
	detail.Version = 3
	return QueueStandardResult{QueueResult: detail.QueueResult, Standard: detail.standard}, nil
}

// ResultDiagnostics returns version 2 from the same locked receipt snapshot.
func (s RequestStore) ResultDiagnostics(id string) (QueueDiagnostics, error) {
	var result QueueDiagnostics
	var binding string
	rec, err := s.bound(id, &binding, &result)
	if err != nil {
		return QueueDiagnostics{}, err
	}
	result.JUnit = s.summarizeJUnit(result.QueueResult, rec.JUnit)
	return result, nil
}

// Hold the shared store lock through receipt validation. Updates and retention
// take the exclusive lock, so the request cannot change during the comparison.
// Only an owned, bound record can accompany ErrResultUnavailable. Its state
// remains observable even when there is no verified direct receipt.
func (s RequestStore) bound(id string, binding *string, result *QueueDiagnostics) (QueueRequestRecord, error) {
	if !ValidRequestID(id) {
		return QueueRequestRecord{}, ErrUnknownRequest
	}
	lock, err := s.lock(false)
	if err != nil {
		return QueueRequestRecord{}, err
	}
	if lock == nil {
		return QueueRequestRecord{}, ErrUnknownRequest
	}
	defer releaseStoreLock(lock)
	rec, err := s.readRecordBound(id, binding)
	if err != nil || result == nil {
		return rec, err
	}
	if !eligibleResult(rec) {
		return rec, ErrResultUnavailable
	}
	// HostRequestStore and stateDirectory are siblings under the same host root.
	dir := filepath.Join(filepath.Dir(s.Dir), "ci")
	report, err := readResultReceipt(dir, rec.Receipt)
	if err != nil || !matchesResult(rec, report) {
		return rec, ErrResultUnavailable
	}
	result.QueueResult = QueueResult{Version: 2, RequestID: id, Binding: *binding, Outcome: report.Status, Attempt: rec.Attempts, AttemptID: report.ID}
	result.standard = standardEvidence(rec, report)
	counts := report.Verification()
	result.UnverifiedSteps = counts.UnverifiedSteps
	result.OtherFailedSteps = counts.OtherFailedSteps
	return rec, nil
}

func standardEvidence(rec QueueRequestRecord, report Report) *QueueStandardEvidence {
	if report.Contract != "standard" || report.Entrypoint != rec.Profile || report.Satisfied == nil ||
		(report.Scope != "full" && report.Scope != "partial") {
		return nil
	}
	switch report.Entrypoint {
	case "dev", "commit", "integrate", "full":
	default:
		return nil
	}
	// Revisions are Git object IDs. Validate before exposing receipt-controlled
	// text to avoid leaking arbitrary private strings through this summary.
	rev := report.ContractRevision
	if (len(rev) != 40 && len(rev) != 64) || strings.ToLower(rev) != rev {
		return nil
	}
	if _, err := hex.DecodeString(rev); err != nil {
		return nil
	}
	if *report.Satisfied {
		if report.Scope != "full" || report.Status != "succeeded" {
			return nil
		}
		success := false
		for _, step := range report.Steps {
			if step.Status != "succeeded" && step.Status != "skipped" {
				return nil
			}
			success = success || step.Status == "succeeded"
		}
		if !success {
			return nil
		}
	}
	return &QueueStandardEvidence{Contract: report.Contract, ContractRevision: rev, Entrypoint: report.Entrypoint, Scope: report.Scope, Satisfied: *report.Satisfied}
}

func eligibleResult(r QueueRequestRecord) bool {
	return (r.State == RequestPass || r.State == RequestFail) && r.Reason != ReasonJoined && r.Attempts > 0 &&
		r.Profile != "" && r.Head != "" && filepath.IsAbs(r.Top) &&
		(r.RelPath == "." || filepath.IsLocal(r.RelPath)) && filepath.Join(r.Top, r.RelPath) == r.Root
}

func readResultReceipt(dir, path string) (Report, error) {
	name := filepath.Base(path)
	id := strings.TrimSuffix(name, ".json")
	if !safeID(id) || name != id+".json" || !filepath.IsAbs(path) || filepath.Join(dir, name) != path {
		return Report{}, ErrResultUnavailable
	}
	state, err := openSummaryState(dir)
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = state.Close() }()
	f, _, err := openSummaryReceipt(state, name)
	if err != nil {
		return Report{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	closeErr := f.Close()
	var report Report
	if err != nil || closeErr != nil || len(data) > 4<<20 || json.Unmarshal(data, &report) != nil || report.ID != id {
		return Report{}, ErrResultUnavailable
	}
	return report, nil
}

func matchesResult(r QueueRequestRecord, report Report) bool {
	req := report.Request
	if req == nil || req.ID != r.ID || req.Root != r.Root || req.Head != r.Head || req.Base != r.Base ||
		req.Attempt != r.Attempts || report.Profile != r.Profile || report.Subproject != r.Subproject {
		return false
	}
	if r.State == RequestPass {
		return report.Status == "succeeded"
	}
	verdict, _ := failedVerdict(report.Steps)
	return r.State == RequestFail && report.Status == "failed" && verdict
}
