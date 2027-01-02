package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// DispatchPlan describes a direct invocation. It never grants permission.
type DispatchPlan struct {
	QueueOwner string              `json:"queue_owner"`
	Purpose    string              `json:"purpose"`
	Managed    bool                `json:"managed"`
	Admission  *config.CIAdmission `json:"admission,omitempty"`
	Wait       string              `json:"wait_timeout,omitempty"`
	Execution  string              `json:"execution_timeout,omitempty"`
	Total      string              `json:"total_timeout,omitempty"`
	Lane       string              `json:"lane,omitempty"`
}

// QueueOwner identifies the enclosing scheduler, independent of host admission.
// Both the Pipechain agent and local runner supply a nonempty build ID.
func QueueOwner() string {
	if os.Getenv("PIPECHAIN_BUILD_ID") != "" {
		return "pipechain"
	}
	return "dva"
}

func DirectPlan(name string, p config.CIProfile) DispatchPlan {
	name = selectionBaseName(name)
	purpose := p.Purpose
	if purpose == "" {
		purpose = "verification"
		if name == "dev" {
			purpose = "feedback"
		}
		if name == "full" || name == "audit" || name == "timing" {
			purpose = "release"
		}
	}
	plan := DispatchPlan{QueueOwner: QueueOwner(), Purpose: purpose, Admission: p.Admission}
	if !pressureSupported() {
		return plan
	}
	if _, configured := os.LookupEnv("DVA_RESOURCE_POLICY"); !configured {
		return plan
	}
	for _, s := range p.Steps {
		// These paths own a different lease protocol. Never acquire twice.
		if s.ChildCI != "" || s.HostSlot || s.OCI != nil {
			return plan
		}
	}
	plan.Managed = true
	plan.Total = p.Timeout
	// A push hook can be queued longer than its entire execution budget.
	// Keep the same flight and candidate through admission.
	separateWait := name == "dev" || name == "commit" || name == "push"
	if plan.Admission == nil {
		priority := "interactive"
		if purpose == "release" {
			priority = "background"
		}
		plan.Admission = &config.CIAdmission{Mode: "required", Class: "heavy", Priority: priority, WaitTimeout: p.Timeout}
		if separateWait {
			plan.Admission.WaitTimeout = "5m"
		}
	}
	if shortCheck(p, purpose) {
		plan.Lane = shortLane
		if !separateWait {
			admission := *plan.Admission // the declaration stays as written
			admission.WaitTimeout = shortLaneWait
			plan.Admission, separateWait = &admission, true
		}
	}
	if separateWait {
		plan.Wait, plan.Execution = plan.Admission.WaitTimeout, p.Timeout
		plan.Total = directTotal(plan.Wait, plan.Execution)
	}
	return plan
}

// Selected runs retain the fast profile's admission and total deadline while
// carrying a distinct receipt and flight identity.
func selectionBaseName(name string) string {
	base, digest, ok := strings.Cut(name, ".selection.")
	if !ok || (base != "dev" && base != "commit" && base != "push") || len(digest) != 32 {
		return name
	}
	if _, err := hex.DecodeString(digest); err != nil || strings.ToLower(digest) != digest {
		return name
	}
	return base
}

func ManagedDirect(opts Options) bool {
	if _, composing := compositionGrantValue(opts.Env); composing {
		return false
	}
	for _, key := range []string{parentRunEnv, "DVA_RESOURCE_SUPERVISED"} {
		if os.Getenv(key) != "" || environmentValue(opts.Env, key) != "" {
			return false
		}
	}
	return DirectPlan(opts.ProfileName, opts.Profile).Managed
}

var ErrSuperseded = errors.New("superseded: pending feedback inputs changed; only a new request may verify the current tree")

func changedCandidate(opts Options) error {
	if DirectPlan(opts.ProfileName, opts.Profile).Purpose == "feedback" && os.Getenv(deadline.Env) == "" && os.Getenv(deadline.BudgetEnv) == "" {
		return ErrSuperseded
	}
	return errors.New("fixed CI candidate changed while waiting; verification refused")
}

// Include the effective environment without writing values to the shared record.
// The Git input digest already covers files and the index. A comparison
// ref can move independently of HEAD.
func directIdentity(ctx context.Context, root string, opts Options, profile string) (string, error) {
	hash := sha256.New()
	_, _ = fmt.Fprintln(hash, profile)
	env := append([]string(nil), opts.Env...)
	if opts.Env == nil {
		env = os.Environ()
	}
	sort.Strings(env)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "PWD", "OLDPWD", "SHLVL", "_":
			continue
		}
		_, _ = fmt.Fprintf(hash, "%s\x00", entry)
	}
	if base, _ := lookupCIEnvironment(opts.Env, "DVA_BASE"); base != "" {
		sha, err := gitOutput(ctx, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("resolve DVA_BASE: %w", err)
		}
		hash.Write(sha)
	}
	if err := hashExternalGitInputs(ctx, hash, root, opts.Profile.ExternalGitInputs); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// RunDirect never hands off to the scheduled queue. A timeout cannot turn
// the current working tree into an asynchronous request for a different tree.
func RunDirect(ctx context.Context, opts Options, source KeySource) (Report, error) {
	// Report admission independently of the profile's deadline policy.
	// Run closes the interval before executing steps. Early exits close it here.
	defer opts.WaitReporter.end()
	if opts.Env != nil {
		env := make([]string, 0, len(opts.Env))
		for _, entry := range opts.Env {
			if !strings.HasPrefix(entry, "DVA_CI_WAIT_FD=") {
				env = append(env, entry)
			}
		}
		opts.Env = env
	}
	plan := DirectPlan(opts.ProfileName, opts.Profile)
	if !ManagedDirect(opts) {
		return Report{}, errors.New("direct CI requires a managed top-level profile")
	}
	releaseWorktree, err := acquireCIWorktree(opts.Root)
	if err != nil {
		return Report{}, err
	}
	defer releaseWorktree()
	budget, err := time.ParseDuration(plan.Total)
	if err != nil || budget <= 0 {
		return Report{}, errors.New("direct CI requires a finite positive timeout")
	}
	external, err := deadline.Start(time.Now())
	if err != nil {
		return Report{}, err
	}
	ctx, stop := external.Bound(ctx)
	defer stop()
	ctx, cancel := context.WithTimeoutCause(ctx, budget, errDirectTotal)
	defer cancel()
	wait := budget
	if plan.Wait != "" {
		wait, err = time.ParseDuration(plan.Wait)
		if err != nil || wait <= 0 {
			return Report{}, errors.New("direct CI requires a finite positive wait timeout")
		}
		opts.directWait = &directWait{}
		if opts.Output != nil {
			opts.Output = &lockedWriter{w: opts.Output}
		}
	}
	opts.Profile.Admission = plan.Admission
	opts.deviceManaged = true
	opts.shortLane = plan.Lane == shortLane
	// The host policy is launcher-owned, not an env_file input.
	if opts.Env == nil {
		opts.Env = os.Environ()
	}
	opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY", os.Getenv("DVA_RESOURCE_POLICY"))
	report, runErr := runFlight(ctx, opts, QueueRequest{Key: source, Wait: wait}, false, 0)
	if runErr != nil && opts.directWait != nil {
		opts.directWait.classify(ctx, &report, &runErr)
		// A later deadline cannot turn an unrelated failure into admission proof.
		external := opts.directWait.external
		if (ctx.Err() == nil || external != nil && context.Cause(ctx) == external) &&
			report.Queue != nil && report.Queue.Role == "leader" && opts.ProfileName == "dev" {
			if ctx.Err() != nil {
				opts.directWait.execution = nil
			}
			runErr = opts.directWait.certify(runErr)
		}
	}
	return report, runErr
}

func pressureSupported() bool { return runtime.GOOS == "darwin" || runtime.GOOS == "linux" }

var pressureProbe = func(ctx context.Context) (string, bool) {
	if !pressureSupported() {
		return "", false
	}
	return devicePressure(ctx)
}

var devicePressurePoll = 2 * time.Second

func (opts Options) canShareLightWarning() bool {
	if !opts.deviceManaged || opts.QueueShare || opts.Profile.Admission == nil ||
		opts.Profile.Admission.Class != "light" || opts.Profile.Admission.Priority != "interactive" {
		return false
	}
	name := selectionBaseName(opts.ProfileName)
	// A user-defined profile can have a selection-shaped name. Require
	// the CLI's partial scope and matching entrypoint for a selected run.
	if name != opts.ProfileName {
		if opts.Scope != "partial" || opts.Entrypoint != name {
			return false
		}
	} else if opts.Entrypoint != "" && opts.Entrypoint != name {
		return false
	}
	switch name {
	case "dev":
		return opts.Profile.Purpose == "" || opts.Profile.Purpose == "feedback"
	case "commit":
		return opts.Profile.Purpose == "" || opts.Profile.Purpose == "verification"
	default:
		return false
	}
}

// Only a light request acquiring its own shared lease can narrow admission.
// Scheduled jobs retain their existing window and pressure restrictions.
func waitDevice(ctx context.Context, opts Options) (bool, error) {
	last := ""
	blocked := opts.directWait != nil && opts.directWait.pressureHold != nil
	clear := false
	for {
		if err := context.Cause(ctx); err != nil {
			return false, err
		}
		reason, critical := pressureProbe(ctx)
		if reason == "" {
			if !blocked || clear {
				return false, nil
			}
			clear = true
		} else {
			clear = false
		}
		if !critical && reason == memoryWarning && opts.deviceManaged && opts.Profile.Admission.Class == "light" {
			_, _ = fmt.Fprintln(queueWarnings(opts), "ci device memory warning: light admission limited to one worker")
			return true, nil
		}
		if reason != "" && reason != last {
			opts.directWait.phase("device_pressure")
			_, _ = fmt.Fprintf(queueWarnings(opts), "ci device held: %s\n", reason)
			last = reason
		}
		if reason != "" {
			blocked = true
		}
		// A deadline spent probing or logging is not a device wait.
		if err := context.Cause(ctx); err != nil {
			return false, fmt.Errorf("CI held (%s): %w", last, err)
		}
		select {
		case <-ctx.Done():
			err := fmt.Errorf("CI held (%s): %w", last, context.Cause(ctx))
			opts.directWait.observeExpiry(ctx, err)
			return false, err
		case <-time.After(devicePressurePoll):
		}
	}
}

// Cancel only work supervised by this run. The normal step cleanup owns
// process groups and releases the lease after the children have stopped.
func monitorDevice(ctx context.Context, cancel context.CancelCauseFunc, done chan struct{}) {
	defer close(done)
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			if reason, critical := pressureProbe(ctx); critical {
				cancel(fmt.Errorf("critical device pressure: %s", reason))
				return
			}
		}
	}
}
