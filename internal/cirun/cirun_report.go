package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun/ociexec"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"github.com/ScriptonBasestar/dva/internal/statedir"
)

var ErrBusy = errors.New("a conflicting dva ci run is active")

// Conflict identifies the lock preventing admission. RunID is omitted when unknown.
type Conflict struct {
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	RunID string `json:"run_id,omitempty"`
}

type BusyError struct {
	ActiveRunID string
	Conflict    Conflict
}

func (e *BusyError) Error() string {
	message := fmt.Sprintf("%s (%s %q)", ErrBusy, e.Conflict.Kind, e.Conflict.Key)
	if e.ActiveRunID != "" {
		message += fmt.Sprintf(" (active run %s)", e.ActiveRunID)
	}
	return message
}
func (e *BusyError) Unwrap() error { return ErrBusy }

type Options struct {
	stagedHead      string // validated synthetic commit, set only by the local drain
	previousAttempt *Report
	shared          *federationRun
	// Only the drain supplies this after recording the lease and workspace.
	prepareSiblings             func(context.Context) error
	deviceManaged               bool
	shortLane                   bool // one worker, outside the ordinary claims
	WaitReporter                *WaitReporter
	directWait                  *directWait
	deviceCheck                 func(context.Context, Attestation) error
	Root, ProfileName, StateDir string
	Contract, Entrypoint, Scope string
	// Subproject is the declared child named by `dva ci --subproject`. Run is
	// the only source of config.CISubprojectEnv for steps and records it in the
	// receipt, so the receipt names the scope the steps actually received.
	Subproject string
	// ConfigPath is relative to Root and identifies the primary loaded config.
	ConfigPath string
	Profile    config.CIProfile
	// Fresh bypasses declared step result caches. The profile may also require it.
	Fresh bool
	Env   []string
	// WorkerEnvironment marks root-owned Cargo/Rust declarations. They remain
	// explicit even when numerically equal to an inherited runtime default.
	WorkerEnvironment map[string]bool
	Output            io.Writer
	// HeldLease is the lease the queue drain took itself (dva TASK-639). Run
	// then takes no profile admission, refuses a host_slot step, records the
	// steps' process groups on this lease and applies the queue worker total,
	// but neither completes nor quarantines it: Report.CleanupUncertain tells
	// the drain which to do.
	HeldLease *HeldLease
	// Request names the queued request a drain run serves; the receipt
	// carries it as "request".
	Request *RequestObservation
	// QueueShare makes the profile's own admission a queue-pool lease (dva
	// TASK-638 «CPU 몫»): the synchronous `dva ci --queue --wait` leader sets
	// it.
	QueueShare        bool
	lockDirectory     string // test seam; production callers cannot set it.
	resourceDirectory string // test seam; production callers share host state.
}

// HeldLease is a queue lease taken outside Run, with the class, core count
// and policy it was admitted under (the policy holds worker_limits).
type HeldLease struct {
	origin resourceadmission.Origin
	// Set by the drain only when acquisition required an idle host.
	limitedLight bool
	WorkerCap    int
	Lease        *resourceadmission.Lease
	Class        string
	Cores        int
	Policy       resourceadmission.Policy
}

// RequestObservation ties a drain receipt to its queued request record.
type RequestObservation struct {
	DiskFreeBefore uint64 `json:"disk_free_before,omitempty"`
	RetryKey       string `json:"retry_key,omitempty"`
	// DetachedExecution marks a drain using a separate checkout and no
	// requester-owned DVA inputs. Missing means independence is unconfirmed.
	DetachedExecution bool   `json:"detached_execution,omitempty"`
	ID                string `json:"id"`
	Root              string `json:"root"`
	Head              string `json:"head"`
	Base              string `json:"base,omitempty"`
	Attempt           int    `json:"attempt"`
}

type StepReport struct {
	RetryInputs        string                `json:"retry_inputs,omitempty"`
	UnverifiedExitCode int                   `json:"unverified_exit_code,omitempty"`
	OutputObservation  *OutputObservation    `json:"output_observation,omitempty"`
	Admission          *AdmissionObservation `json:"admission,omitempty"`
	OSWaitResources    *OSWaitResources      `json:"os_wait_resources,omitempty"`
	Workdir            string                `json:"workdir,omitempty"`
	Condition          *ConditionReport      `json:"condition,omitempty"`
	Reuse              *ReuseReport          `json:"reuse,omitempty"`
	CompositionBudget  *CompositionBudget    `json:"composition_budget,omitempty"`
	ExternalDeadline   string                `json:"external_deadline,omitempty"`
	OCI                *ociexec.Report       `json:"oci,omitempty"`
	Name               string                `json:"name"`
	Status             string                `json:"status"`
	Error              string                `json:"error,omitempty"`
	SkipReason         string                `json:"skip_reason,omitempty"`
	StartedAt          time.Time             `json:"started_at"`
	FinishedAt         time.Time             `json:"finished_at"`
	Duration           time.Duration         `json:"duration"`
	HostSlotWait       time.Duration         `json:"host_slot_wait,omitempty"`
	WorkerBudget       *WorkerBudget         `json:"worker_budget,omitempty"`
	// LaunchFailed marks a step that failed before its process started
	// (the launch record on the resource lease, or the start itself).
	LaunchFailed bool `json:"launch_failed,omitempty"`
}

// OSWaitResources contains usage returned when DVA waits for the step process.
// The exact child-process coverage depends on the operating system.
type OSWaitResources struct {
	CollectionStatus string `json:"collection_status"`
	UserCPU          string `json:"user_cpu,omitempty"`
	SystemCPU        string `json:"system_cpu,omitempty"`
	PeakRSSBytes     *int64 `json:"peak_rss_bytes,omitempty"`
}

type ConditionReport struct {
	DefinitionSHA256 string `json:"definition_sha256"`
	Timeout          string `json:"timeout"`
	Outcome          string `json:"outcome"`
	Selected         *bool  `json:"selected,omitempty"`
}

// ReuseReport distinguishes a command that ran from a valid prior PASS. A
// reused step remains succeeded so dependency handling stays unchanged.
type ReuseReport struct {
	// EngineSHA256 identifies the DVA executable already measured for this key.
	EngineSHA256  string `json:"engine_sha256,omitempty"`
	Key           string `json:"key,omitempty"`
	Disposition   string `json:"disposition"`
	OriginalRunID string `json:"original_run_id,omitempty"`
	// OriginalDuration is the prior native step's elapsed time, in nanoseconds.
	OriginalDuration time.Duration `json:"original_duration,omitempty"`
	FinishedAt       time.Time     `json:"finished_at,omitzero"`
	Reason           string        `json:"reason,omitempty"`
}

type CompositionBudget struct {
	Deadline  string `json:"deadline"`
	JobsLimit int    `json:"jobs_limit"`
}

// ExternalDeadline records the caller-owned DVA_DEADLINE a run honoured. Value
// is the caller's text, Canonical its UTC RFC3339Nano form, and Binding is true
// when DVA_DEADLINE, not a DVA-declared timeout, ended the run. Source names
// the input that set it: DVA_DEADLINE, or DVA_TIME_BUDGET_SECONDS when this
// DVA converted a relative budget (Budget keeps its text). A nested DVA sees
// only the converted absolute value and reports DVA_DEADLINE.
type ExternalDeadline struct {
	Value     string `json:"value"`
	Canonical string `json:"canonical"`
	Source    string `json:"source"`
	Budget    string `json:"budget_seconds,omitempty"`
	Binding   bool   `json:"binding"`
}

type CompositionParent struct {
	RunID string `json:"run_id"`
	Root  string `json:"root"`
	Step  string `json:"step"`
}

// WorkerBudget records the numeric worker limits actually supplied to a CI step.
// Sources are fixed runtime labels; it intentionally excludes all other environment values.
type WorkerBudget struct {
	Node                   *NodeBudget     `json:"node,omitempty"`
	AdmissionLimit         int             `json:"admission_limit,omitempty"`
	RequestedGoJobs        int             `json:"requested_go_jobs,omitempty"`
	GoCheck                string          `json:"go_worker_check,omitempty"`
	GoMaxProcs             *ObservedWorker `json:"go_max_procs,omitempty"`
	GoPackageJobs          *ObservedWorker `json:"go_package_jobs,omitempty"`
	PytestWorkers          *ObservedWorker `json:"pytest_workers,omitempty"`
	PytestXdistAutoWorkers *ObservedWorker `json:"pytest_xdist_auto_workers,omitempty"`
	PytestMaxWorkers       *ObservedWorker `json:"pytest_max_workers,omitempty"`
	ToolJobs               int             `json:"tool_jobs,omitempty"`
	Source                 string          `json:"source,omitempty"`
	DVAJobs                int             `json:"dva_ci_jobs"`
	CargoBuildJobs         int             `json:"cargo_build_jobs"`
	CargoBuildJobsSource   string          `json:"cargo_build_jobs_source,omitempty"`
	RustTestThreads        int             `json:"rust_test_threads"`
	RustTestThreadsSource  string          `json:"rust_test_threads_source,omitempty"`
}

// ObservedWorker is an explicit numeric setting, not proof that a tool used it.
type ObservedWorker struct {
	Value  int    `json:"value"`
	Source string `json:"source"`
}

// Attestation describes the Git inputs a run measured. Reason explains an
// unavailable attestation. Commit is HEAD at run start and Dirty whether the
// root's inputs differed from it; both are absent when unavailable, when HEAD
// is unborn, and in receipts written before they existed.
type Attestation struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Dirty     *bool  `json:"dirty,omitempty"`
}

type Report struct {
	ResourceCost                       *ResourceCost
	SharedRun                          string
	Provenance                         *ReceiptProvenance
	Admission                          *AdmissionObservation
	Observability                      *Observability
	NativeStages                       *NativeStageObservation
	ID, Root, Profile, Status, LogPath string
	Contract, ContractRevision         string
	Entrypoint, Scope                  string
	Satisfied                          *bool
	Subproject                         string
	Error                              string
	SkipReason                         string
	StartedAt, FinishedAt              time.Time
	Duration                           time.Duration
	Steps                              []StepReport
	Attestation                        Attestation
	Conflict                           *Conflict
	Parent                             *CompositionParent
	CompositionDepth                   int
	Fresh                              bool
	ExternalDeadline                   *ExternalDeadline
	// RequestedHead identifies the direct request only. Attestation records execution inputs.
	RequestedHead string
	// Queue is set only on the report `dva ci --queue` returns; Run never sets it,
	// so receipts on disk never carry it.
	Queue *QueueObservation
	// Request is the queued request a drain run served (Options.Request).
	Request *RequestObservation
	// CleanupUncertain reports, for a HeldLease run, that a step's process
	// group cleanup was not confirmed, so the caller must quarantine the
	// lease. It is never written to a receipt.
	CleanupUncertain bool
	// Tracker is what --report did after the run (RecordTracker).
	Tracker *TrackerRecord
}

func (r Report) MarshalJSON() ([]byte, error) {
	type wire struct {
		ResourceCost     *ResourceCost           `json:"resource_cost,omitempty"`
		SharedRun        string                  `json:"shared_run,omitempty"`
		Provenance       *ReceiptProvenance      `json:"provenance,omitempty"`
		Admission        *AdmissionObservation   `json:"admission,omitempty"`
		Observability    *Observability          `json:"observability,omitempty"`
		NativeStages     *NativeStageObservation `json:"native_stages,omitempty"`
		ID               string                  `json:"id"`
		Contract         string                  `json:"contract,omitempty"`
		ContractRevision string                  `json:"contract_revision,omitempty"`
		Entrypoint       string                  `json:"entrypoint,omitempty"`
		Scope            string                  `json:"scope,omitempty"`
		Satisfied        *bool                   `json:"satisfied,omitempty"`
		Root             string                  `json:"root"`
		Profile          string                  `json:"profile"`
		Subproject       string                  `json:"subproject,omitempty"`
		Status           string                  `json:"status"`
		LogPath          string                  `json:"log_path"`
		Error            string                  `json:"error,omitempty"`
		SkipReason       string                  `json:"skip_reason,omitempty"`
		StartedAt        time.Time               `json:"started_at"`
		FinishedAt       time.Time               `json:"finished_at"`
		Duration         *string                 `json:"duration"`
		Steps            []StepReport            `json:"steps"`
		RequestedHead    string                  `json:"requested_head,omitempty"`
		Attestation      Attestation             `json:"attestation"`
		Conflict         *Conflict               `json:"conflict,omitempty"`
		Parent           *CompositionParent      `json:"parent,omitempty"`
		CompositionDepth int                     `json:"composition_depth,omitempty"`
		Fresh            bool                    `json:"fresh,omitempty"`
		ExternalDeadline *ExternalDeadline       `json:"external_deadline,omitempty"`
		Queue            *QueueObservation       `json:"queue,omitempty"`
		Request          *RequestObservation     `json:"request,omitempty"`
		Tracker          *TrackerRecord          `json:"tracker,omitempty"`
	}
	var duration *string
	if r.Status != "waiting" {
		value := r.Duration.String()
		duration = &value
	}
	return json.Marshal(wire{ResourceCost: r.ResourceCost, SharedRun: r.SharedRun,
		Provenance: r.Provenance, Admission: r.Admission, Observability: r.Observability, NativeStages: r.NativeStages,
		ID: r.ID, Contract: r.Contract, ContractRevision: r.ContractRevision, Entrypoint: r.Entrypoint, Scope: r.Scope,
		Satisfied: r.Satisfied, Root: r.Root, Profile: r.Profile, Subproject: r.Subproject, Status: r.Status,
		LogPath: r.LogPath, Error: r.Error, SkipReason: r.SkipReason, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		Duration: duration, Steps: r.Steps, RequestedHead: r.RequestedHead, Attestation: r.Attestation, Conflict: r.Conflict, Parent: r.Parent,
		CompositionDepth: r.CompositionDepth, Fresh: r.Fresh, ExternalDeadline: r.ExternalDeadline, Queue: r.Queue, Request: r.Request, Tracker: r.Tracker,
	})
}

func (r *Report) UnmarshalJSON(data []byte) error {
	type wire struct {
		ResourceCost     *ResourceCost           `json:"resource_cost,omitempty"`
		SharedRun        string                  `json:"shared_run,omitempty"`
		Provenance       *ReceiptProvenance      `json:"provenance,omitempty"`
		Admission        *AdmissionObservation   `json:"admission,omitempty"`
		Observability    *Observability          `json:"observability,omitempty"`
		NativeStages     *NativeStageObservation `json:"native_stages,omitempty"`
		ID               string                  `json:"id"`
		Contract         string                  `json:"contract,omitempty"`
		ContractRevision string                  `json:"contract_revision,omitempty"`
		Entrypoint       string                  `json:"entrypoint,omitempty"`
		Scope            string                  `json:"scope,omitempty"`
		Satisfied        *bool                   `json:"satisfied,omitempty"`
		Root             string                  `json:"root"`
		Profile          string                  `json:"profile"`
		Subproject       string                  `json:"subproject,omitempty"`
		Status           string                  `json:"status"`
		LogPath          string                  `json:"log_path"`
		Error            string                  `json:"error,omitempty"`
		SkipReason       string                  `json:"skip_reason,omitempty"`
		StartedAt        time.Time               `json:"started_at"`
		FinishedAt       time.Time               `json:"finished_at"`
		Duration         *string                 `json:"duration"`
		Steps            []StepReport            `json:"steps"`
		RequestedHead    string                  `json:"requested_head,omitempty"`
		Attestation      Attestation             `json:"attestation"`
		Conflict         *Conflict               `json:"conflict,omitempty"`
		Parent           *CompositionParent      `json:"parent,omitempty"`
		CompositionDepth int                     `json:"composition_depth,omitempty"`
		Fresh            bool                    `json:"fresh,omitempty"`
		ExternalDeadline *ExternalDeadline       `json:"external_deadline,omitempty"`
		Queue            *QueueObservation       `json:"queue,omitempty"`
		Request          *RequestObservation     `json:"request,omitempty"`
		Tracker          *TrackerRecord          `json:"tracker,omitempty"`
	}
	var in wire
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	var d time.Duration
	if in.Duration == nil {
		if in.Status != "waiting" {
			return fmt.Errorf("missing duration for %s receipt", in.Status)
		}
	} else {
		var err error
		d, err = time.ParseDuration(*in.Duration)
		if err != nil {
			return err
		}
	}
	*r = Report{ResourceCost: in.ResourceCost, SharedRun: in.SharedRun, Provenance: in.Provenance, Admission: in.Admission, Observability: in.Observability, NativeStages: in.NativeStages, ID: in.ID,
		Contract: in.Contract, ContractRevision: in.ContractRevision, Entrypoint: in.Entrypoint, Scope: in.Scope, Satisfied: in.Satisfied,
		Root: in.Root, Profile: in.Profile, Subproject: in.Subproject, Status: in.Status, LogPath: in.LogPath, Error: in.Error,
		SkipReason: in.SkipReason, StartedAt: in.StartedAt, FinishedAt: in.FinishedAt, Duration: d, Steps: in.Steps,
		RequestedHead: in.RequestedHead, Attestation: in.Attestation, Conflict: in.Conflict, Parent: in.Parent, CompositionDepth: in.CompositionDepth, Fresh: in.Fresh,
		ExternalDeadline: in.ExternalDeadline, Queue: in.Queue, Request: in.Request, Tracker: in.Tracker}
	return nil
}

func stateDirectory(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	// Do not use HOME/XDG_STATE_HOME: sessions must share UID-owned resource locks.
	root, err := statedir.HostRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "ci"), nil
}
