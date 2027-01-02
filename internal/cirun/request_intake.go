package cirun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Request reasons of the asynchronous queue (dva TASK-637). A request that is
// refused before a record exists carries one of the rejection reasons with
// state "rejected", or ignored_input with state "skipped".
const (
	ReasonInvalidRequest    = "invalid_request"
	ReasonConfigError       = "config_error"
	ReasonIgnoredInput      = "ignored_input"
	ReasonDirtyWorktree     = "dirty_worktree"
	ReasonAdmissionRequired = "admission_required"
	ReasonConfigOutsideHead = "config_outside_head"
	ReasonEnvIncomplete     = "env_incomplete"
	ReasonRerunLimit        = "rerun_limit"
	ReasonStoreError        = "store_error"
	ReasonUnknownRequest    = "unknown_request"
)

// Request document states that are not record states.
const (
	RequestRejected = "rejected"
	RequestError    = "error"
)

// Intake outcomes: a new record, a live record with the same key, or the
// key's finished result.
const (
	IntakeRecorded = string(submitRecorded)
	IntakeLive     = string(submitLive)
	IntakeFinished = string(submitFinished)
)

// requestDisqualifyingEnv are the variables that refuse a request: DVA_FILE
// names a config the drain never sees, and the other two mark a request made
// from inside a dva ci step or a resource-supervised run, whose drain run
// would request again.
var requestDisqualifyingEnv = []string{config.EnvFileKey, "DVA_CI_PARENT_RUN", "DVA_RESOURCE_SUPERVISED"}

// IntakeRequest is one `dva ci [profile] --queue` submission, or the handoff
// of a `--queue --wait` that ran out of waiting.
type IntakeRequest struct {
	ExpectedGeneration    int64
	Executor, ExpectedKey string
	Policy, Priority      string
	ManualUrgent          bool // verified by the interactive CLI, never set by automation
	NoDebounce            bool
	// RequireCumulative rejects a request that would not merge with adjacent landed ranges.
	RequireCumulative bool
	QueueIntent
	// IntakePath is advisory provenance, never part of the request key.
	IntakePath string
	// Dir is the requester's working directory; the config is discovered from
	// it with symlinks resolved, never from DVA_FILE.
	Dir        string
	Profile    string
	Subproject string
	Fresh      bool
	// Head is the requested commit; empty means the root worktree's HEAD.
	Head string
	// Base identifies the optional immutable comparison commit.
	Base string
	// CheckDirty refuses a root worktree whose tracked files differ from Head.
	// The bare intake sets it when --head is absent; the handoff always does.
	Staged     bool
	CheckDirty bool
	Rerun      bool
}

// IntakeResult is what a submission returned. Record is nil when the request
// ended before a record was written or found; Paths lists the inputs of an
// ignored_input result.
const (
	IntakeWarningPendingReviewIncomplete = "pending_review_incomplete"
	IntakeWarningInterruptionIncomplete  = "interruption_incomplete"
	IntakeWarningPurposeOmitted          = "agent_queue_purpose_omitted"
	IntakeWarningWakeFailed              = "scheduler_wake_failed"
)

type IntakeResult struct {
	Capacity       *QueueCapacity
	EnvDifferences map[string][]string
	Resolution     *QueueResolution
	Warnings       []string
	Intake         string
	Record         *QueueRequestRecord
	State          string
	Reason         string
	Paths          []string
	Detail         string
	ExitCode       int
}

func rejected(reason string, err error) IntakeResult {
	return IntakeResult{State: RequestRejected, Reason: reason, Detail: err.Error(), ExitCode: 2}
}

func ignoredInput(paths []string) IntakeResult {
	return IntakeResult{State: RequestSkipped, Reason: ReasonIgnoredInput, Paths: paths, Detail: "inputs are not in the requested commit: " + strings.Join(paths, ", "), ExitCode: 1}
}

func storeFailure(err error) IntakeResult {
	return IntakeResult{State: RequestError, Reason: ReasonStoreError, Detail: err.Error(), ExitCode: 5}
}

// RequestStateExit is the exit code of returning a request in state: 0 for a
// live or passed request, 1 for a fail, unknown or skipped result.
func RequestStateExit(state string) int {
	switch state {
	case RequestPass, RequestPending, RequestRunning:
		return 0
	default:
		return 1
	}
}

// SubmitQueueRequest checks a queued CI request in the order of TASK-637
// «입구» 2–7 and records it in store, or returns the live request or finished
// result with the same key. It starts no step. A refusal is a result with its
// reason and exit code; the error is only for an internal failure.
func SubmitQueueRequest(ctx context.Context, store RequestStore, in IntakeRequest) (IntakeResult, error) {
	for attempt := 0; ; attempt++ {
		result, err := submitQueueRequestOnce(ctx, store, in)
		if !errors.Is(err, errCumulativeChanged) || attempt >= 3 || ctx.Err() != nil {
			return result, err
		}
	}
}

func submitQueueRequestOnce(ctx context.Context, store RequestStore, in IntakeRequest) (IntakeResult, error) {
	if in.Priority == "urgent" && !in.ManualUrgent {
		return rejected(ReasonInvalidRequest, errors.New("urgent requires an interactive terminal")), nil
	}
	rec, result, err := store.prepareCumulative(ctx, in)
	if err != nil || result != nil && result.Intake != IntakeFinished {
		return derefResult(result), err
	}
	if in.Staged {
		in.IntakePath = IntakePathStaged
		in.Policy = "all"
	}
	source := queueSubmission(ctx, rec)
	source.IntakePath = validIntakePath(in.IntakePath)
	if err := source.checkPurposeReference(os.Getenv("DVA_CI_PURPOSE_REF")); err != nil {
		return rejected(ReasonInvalidRequest, err), nil
	}
	if result != nil {
		return *result, nil
	}
	// Preserve what the caller supplied before the profile resolves a default.
	// This is submission metadata, never a replacement or authorization signal.
	switch {
	case in.QueuePurpose != "":
		source.PurposeSource = "explicit"
	case rec.QueuePurpose != "":
		source.PurposeSource = "policy"
	default:
		source.PurposeSource = "unspecified"
	}
	if !in.Rerun && rec.replaceablePurpose() && !rec.Fresh && rec.replacementEnabled() {
		if previous := store.completedSuccessor(ctx, rec); previous != nil {
			return *previous, nil
		}
	}
	decision := optionalLoadDecision(in, rec, time.Now(), SampleHost)
	submitted, err := store.submitWithDecision(rec, in.Rerun, source, decision)
	if err == nil && submitted.NotCreated != nil && submitted.NotCreated.Reason == "host_pending_limit" {
		var scanned bool
		scanned, err = store.consolidateForSlot(ctx, rec)
		if err == nil && scanned {
			// One final locked decision, including concurrent arrivals and joins.
			decision = optionalLoadDecision(in, rec, time.Now(), SampleHost)
			submitted, err = store.submitWithDecision(rec, in.Rerun, source, decision)
		}
	}
	if err != nil {
		if _, ok := errors.AsType[*RequestStoreError](err); ok {
			return storeFailure(err), nil
		}
		return IntakeResult{}, err
	}
	if submitted.NotCreated != nil {
		refused := *submitted.NotCreated
		if refused.Capacity != nil {
			refused.EnvDifferences = store.refusedEnvDifferences(rec)
		}
		return refused, nil
	}
	out := intakeResult(submitted)
	if source.Kind == "ai_agent" && source.protected() && source.PurposeReference == "" {
		out.Warnings = append(out.Warnings, PurposeUnverified)
	}
	if source.Kind == "ai_agent" && in.QueuePurpose == "" && in.IntakePath != IntakePathWaitHandoff {
		out.Warnings = append(out.Warnings, IntakeWarningPurposeOmitted)
	}
	if submitted.ReviewIncomplete {
		out.Warnings = append(out.Warnings, IntakeWarningPendingReviewIncomplete)
		out.Detail = "request recorded; pending review incomplete"
	} else if submitted.reviewsAncestors() {
		// The request is durable. Never report it as rejected on cleanup failure.
		stored := "request recorded"
		if submitted.Outcome == submitLive {
			stored = "request already queued"
		}
		if err := store.supersedePending(ctx, submitted.Record); err != nil {
			out.Detail = stored + "; pending review incomplete: " + err.Error()
			out.Warnings = append(out.Warnings, IntakeWarningPendingReviewIncomplete)
		} else if submitted.Record.QueuePolicy == "latest-only" {
			if _, err := store.SupersedeRunning(ctx, submitted.Record.ID); err != nil {
				out.Detail = stored + "; interruption incomplete: " + err.Error()
				out.Warnings = append(out.Warnings, IntakeWarningInterruptionIncomplete)
			}
		}
	}
	if out.Record != nil && out.Record.State == RequestPending {
		diffs, err := store.DifferingEnvFiles(*out.Record)
		if err != nil {
			out.Warnings = append(out.Warnings, IntakeWarningPendingReviewIncomplete)
		} else {
			out.EnvDifferences = diffs
		}
	}
	if submitted.Outcome == submitRecorded && submitted.Record.Executor == "" && submitted.Record.FederationScope == "" {
		if err := store.notifyScheduler(); err != nil {
			out.Warnings = append(out.Warnings, IntakeWarningWakeFailed)
		}
	}
	return out, nil
}

// reviewsAncestors reports whether older requests of the group need a review
// now. A repeat reviews only a target group: the live request may just have
// moved there, past ancestors that its own intake compared as another group.
// The request keeps its original time, so only requests older than it qualify.
func (s submitResult) reviewsAncestors() bool {
	r := s.Record
	switch s.Outcome {
	case submitRecorded:
		return r.replacementEnabled()
	case submitLive:
		return r.targetGroup() && r.replaceablePurpose() && r.ReplacementRetentionReason() == "requires_pair_verification"
	default:
		return false
	}
}

// prepareQueueRequest checks admission inputs without writing to the queue.
func prepareQueueRequest(ctx context.Context, in IntakeRequest, contract *string) (QueueRequestRecord, *IntakeResult, error) {
	refuse := func(r IntakeResult) (QueueRequestRecord, *IntakeResult, error) {
		return QueueRequestRecord{}, &r, nil
	}
	for _, name := range requestDisqualifyingEnv {
		if os.Getenv(name) != "" {
			return refuse(rejected(ReasonInvalidRequest, fmt.Errorf("%s is set; a queued request discovers its config and must not come from inside another dva ci run", name)))
		}
	}
	if err := checkCatFileNUL(ctx); err != nil {
		return refuse(rejected(ReasonConfigError, err))
	}
	dir, err := filepath.EvalSymlinks(in.Dir)
	if err != nil {
		return refuse(rejected(ReasonConfigError, fmt.Errorf("working directory: %w", err)))
	}
	configFile, err := config.DiscoverFile(dir)
	if err != nil {
		return refuse(rejected(ReasonConfigError, err))
	}
	loc, result, err := resolveRequestLocation(ctx, filepath.Dir(configFile), in.Head)
	if err != nil || result != nil {
		return QueueRequestRecord{}, result, err
	}
	in.Base = strings.ToLower(in.Base)
	if in.Base != "" {
		if err := validateQueueBase(ctx, loc.root, loc.objectFormat, in.Base); err != nil {
			return refuse(rejected(ReasonInvalidRequest, err))
		}
	}
	if in.Staged {
		if err := in.ValidateStagedSyntax(); err != nil {
			return refuse(rejected(ReasonInvalidRequest, err))
		}
		parent := loc.head
		head, tree, err := stagedCommit(ctx, loc)
		if err != nil {
			return refuse(rejected(ReasonInvalidRequest, err))
		}
		in.Head, loc.head, in.Policy, in.CheckDirty = head, head, "all", false
		rec, refusal, err := inspectRequestInputs(ctx, loc, configFile, in, contract)
		if err != nil || refusal != nil {
			return rec, refusal, err
		}
		if rec.FederationScope != "" {
			return refuse(rejected(ReasonInvalidRequest, errors.New("--staged requires local execution")))
		}
		rec.StagedInput, rec.StagedParent, rec.StagedTree = true, parent, tree
		return rec, nil, nil
	}
	if in.CheckDirty {
		dirty, err := worktreeDiffers(ctx, loc.top, loc.head)
		if err != nil {
			return QueueRequestRecord{}, nil, err
		}
		if dirty {
			return refuse(rejected(ReasonDirtyWorktree, fmt.Errorf("tracked files in %s differ from %s; commit them or name a commit with --head", loc.top, loc.head)))
		}
	}
	return inspectRequestInputs(ctx, loc, configFile, in, contract)
}

func derefResult(r *IntakeResult) IntakeResult {
	if r == nil {
		return IntakeResult{}
	}
	return *r
}

func intakeResult(s submitResult) IntakeResult {
	rec := s.Record
	out := IntakeResult{Intake: string(s.Outcome), Record: &rec, State: rec.State, Reason: rec.Reason}
	switch s.Outcome {
	case submitRecorded, submitLive:
		out.ExitCode = 0
	case submitFinished:
		out.ExitCode = RequestStateExit(rec.State)
		if s.RerunLimit {
			out.Reason = ReasonRerunLimit
			out.Detail = fmt.Sprintf("key %s already has %d requests; no further --rerun is queued", rec.Key, maxRequestsPerKey)
		}
	}
	return out
}

// requestLocation is the validated root, worktree and commit of a request.
type requestLocation struct {
	root, top, rel, commonDir, objectFormat, head string
}

var catFileNULOption = regexp.MustCompile(`^\s+-Z\s`)

// checkCatFileNUL proves git cat-file accepts -Z without a repository: the
// help is printed before any repository discovery. The option list is the
// contract; the exit code is only "help was printed", which Git has given as
// 129 and, on 2.56.1 (the CI runner's Git), as 0. Any other code is a
// failure.
func checkCatFileNUL(ctx context.Context) error {
	cmd := requestGit(ctx, "", "cat-file", "-h")
	out, err := cmd.Output()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if err != nil && !ok {
		return fmt.Errorf("git cat-file -h: %w", err)
	}
	if ok && exitErr.ExitCode() != 129 {
		return fmt.Errorf("git cat-file -h did not print its option list: exit %d, want 0 or 129", exitErr.ExitCode())
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if catFileNULOption.MatchString(line) {
			return nil
		}
	}
	return errors.New("git cat-file does not support -Z; the queue needs a Git that does")
}

var hexObjectName = map[string]*regexp.Regexp{
	"sha1":   regexp.MustCompile(`^[0-9a-f]{40}$`),
	"sha256": regexp.MustCompile(`^[0-9a-f]{64}$`),
}

// ValidatePinnedIntakeSyntax checks only explicit request values. The actual
// intake still resolves the commits and verifies the profile and host policy.
func (in IntakeRequest) ValidatePinnedIntakeSyntax() error {
	if in.QueuePurpose == "" {
		return errors.New("expected an explicit --queue-purpose")
	}
	if err := in.validate(true, in.Rerun, in.Fresh, true); err != nil {
		return err
	}
	if in.Priority != "" {
		if err := validateQueuePriority(in.Priority); err != nil {
			return err
		}
	}
	for _, pattern := range hexObjectName {
		if pattern.MatchString(in.Head) && (in.Base == "" || pattern.MatchString(in.Base)) {
			return nil
		}
	}
	return errors.New("expected full lowercase commit IDs of the same format")
}

func validateQueueBase(ctx context.Context, root, format, base string) error {
	pattern := hexObjectName[format]
	if pattern == nil || !pattern.MatchString(base) {
		return fmt.Errorf("base %q is not a full %s object name", base, format)
	}
	kind, err := requestGitOutput(ctx, root, "cat-file", "-t", base)
	if err != nil {
		return fmt.Errorf("read base commit %s: %w", base, err)
	}
	if strings.TrimSpace(kind) != "commit" {
		return fmt.Errorf("base %s is not a commit", base)
	}
	return nil
}

// resolveRequestLocation is «입구» 5: root must be a directory of a Git
// worktree, and head a full commit name present in it whose tree has root.
func resolveRequestLocation(ctx context.Context, root, head string) (requestLocation, *IntakeResult, error) {
	invalid := func(err error) (requestLocation, *IntakeResult, error) {
		r := rejected(ReasonInvalidRequest, err)
		return requestLocation{}, &r, nil
	}
	root, err := canonicalPath(root)
	if err != nil {
		return invalid(fmt.Errorf("ci root: %w", err))
	}
	answers, err := revParseAll(func(args ...string) (string, error) {
		return requestGitOutput(ctx, root, args...)
	}, "--show-toplevel", "--git-common-dir", "--show-object-format")
	if err != nil {
		return invalid(fmt.Errorf("%s is not in a Git worktree: %w", root, err))
	}
	top, err := canonicalPath(answers[0])
	if err != nil {
		return invalid(fmt.Errorf("worktree top: %w", err))
	}
	rel, err := insideTop(top, root)
	if err != nil {
		return invalid(fmt.Errorf("ci root: %w", err))
	}
	commonDir, err := canonicalPath(answers[1])
	if err != nil {
		return invalid(fmt.Errorf("git common dir: %w", err))
	}
	// The key is the synchronous queue's: resolve it the way that path does
	// and refuse a request whose two resolutions disagree.
	keyCommon, keyTop, keyRel, err := KeyLocation(ctx, root)
	if err != nil {
		return invalid(err)
	}
	if keyCommon != commonDir || keyTop != top || keyRel != rel {
		return invalid(fmt.Errorf("the Git environment changes where %s resolves (%s %s %s against %s %s %s)", root, keyCommon, keyTop, keyRel, commonDir, top, rel))
	}
	format := answers[2]
	pattern, ok := hexObjectName[format]
	if !ok {
		return invalid(fmt.Errorf("unsupported object format %q", format))
	}
	implicitHead := head == ""
	if implicitHead {
		// Peeling reads the object, so this also proves HEAD is a commit.
		out, err := requestGitOutput(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return invalid(fmt.Errorf("read HEAD: %w", err))
		}
		head = strings.TrimSpace(out)
	}
	head = strings.ToLower(head)
	if !pattern.MatchString(head) {
		return invalid(fmt.Errorf("head %q is not a full %s object name", head, format))
	}
	if !implicitHead {
		if _, err := requestGitOutput(ctx, root, "cat-file", "-e", head+"^{commit}"); err != nil {
			return invalid(fmt.Errorf("head %s is not a commit in %s: %w", head, top, err))
		}
	}
	loc := requestLocation{root: root, top: top, rel: rel, commonDir: commonDir, objectFormat: format, head: head}
	if rel != "." {
		kind, err := headObjectKind(ctx, top, head, rel)
		if err != nil {
			return requestLocation{}, nil, err
		}
		if kind != "tree" {
			r := ignoredInput([]string{rel})
			r.Detail = fmt.Sprintf("ci root %s is not a directory in %s", rel, head)
			return requestLocation{}, &r, nil
		}
	}
	return loc, nil, nil
}

// worktreeDiffers reports whether tracked files of the worktree differ from
// head (git diff exit 1). Any other Git failure is an internal error.
//
// It diffs against the given head, not the symbolic HEAD the card's «입구» 6
// names. Without --head the caller passes HEAD as resolveRequestLocation
// resolved it once, so the clean check and the record name the same commit
// even if HEAD moves between the two Git calls. The --queue --wait handoff
// passes the commit the wait measured, which may no longer be HEAD; the
// worktree must match that commit for the handed-off request to mean it.
func worktreeDiffers(ctx context.Context, top, head string) (bool, error) {
	cmd := requestGit(ctx, top, "diff", "--quiet", head, "--")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return false, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
		return true, nil
	}
	return false, fmt.Errorf("git diff --quiet %s: %w: %s", head, err, bytes.TrimSpace(stderr.Bytes()))
}

// inspectRequestInputs loads the config of the requested commit and applies
// «요청 레코드»'s input checks in their order, then fills the record for the
// store.
func inspectRequestInputs(ctx context.Context, loc requestLocation, configFile string, in IntakeRequest, contract *string) (QueueRequestRecord, *IntakeResult, error) {
	fail := func(r IntakeResult) (QueueRequestRecord, *IntakeResult, error) {
		return QueueRequestRecord{}, &r, nil
	}
	reader := headConfigReader{loc: loc, kinds: map[string]string{}}
	c, err := config.Load(loc.root, config.FromFile(configFile), config.ForCIFrom(func(path string) ([]byte, error) {
		return reader.read(ctx, path)
	}))
	switch {
	case reader.gitErr != nil:
		return QueueRequestRecord{}, nil, reader.gitErr
	case reader.refused != nil:
		return fail(*reader.refused)
	case err != nil:
		return fail(rejected(ReasonConfigError, fmt.Errorf("config of commit %s: %w", loc.head, err)))
	}
	if in.Subproject != "" {
		if _, ok := c.Subprojects[in.Subproject]; !ok {
			return fail(rejected(ReasonConfigError, fmt.Errorf("unknown CI subproject %q", in.Subproject)))
		}
	}
	profileName := c.CIProfileName(in.Profile)
	profile, err := c.ResolveCIProfile(profileName)
	if err != nil {
		return fail(rejected(ReasonConfigError, err))
	}
	// Capture the exact declaration used for admission without reloading it
	// or changing the native queue key and record format.
	if contract != nil && c.CI != nil {
		*contract = c.CI.Contract
	}
	if len(profile.ExternalGitInputs) > 0 {
		return fail(rejected(ReasonInvalidRequest, errors.New("external_git_inputs does not support asynchronous queue requests")))
	}
	if profile.QueueBaseRequired && in.Base == "" {
		return fail(rejected(ReasonInvalidRequest, fmt.Errorf("ci profile %q requires --base with a full comparison commit", profileName)))
	}
	var envFiles []RequestEnvFile
	var missingRequired []string
	if in.Head != "" && os.Getenv(FederationEnv) == "" {
		envFiles, missingRequired, err = pinnedEnvFiles(ctx, c, loc)
	} else {
		envFiles, missingRequired, err = inspectRequestEnvFiles(c, loc.top)
	}
	if err != nil {
		return fail(rejected(ReasonConfigError, err))
	}
	// The files config.Load reads besides env files, named as Load names them
	// (symlinks not resolved): the config, its override and the modules head
	// names. Load read them from head; these rules refuse a worktree that has an
	// input head lacks. A probe failure is a config error, which ranks before
	// every later rule.
	inputs := []string{configFile, strings.TrimSuffix(configFile, ".yml") + config.OverrideExt}
	for _, mod := range c.Modules {
		inputs = append(inputs, filepath.Join(filepath.Dir(configFile), config.DotDirName, mod+".yml"))
	}
	presence := make([]bool, len(inputs))
	for i, input := range inputs {
		_, statErr := os.Lstat(input)
		if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return fail(rejected(ReasonConfigError, fmt.Errorf("config input %s: %w", input, statErr)))
		}
		presence[i] = statErr == nil
	}
	if profile.Admission == nil {
		return fail(rejected(ReasonAdmissionRequired, fmt.Errorf("ci profile %q in commit %s has no admission block; a queued run needs a resource admission lease", profileName, loc.head)))
	}

	var ignored []string
	for i, input := range inputs {
		refused, err := reader.check(ctx, input, presence[i])
		if err != nil {
			return QueueRequestRecord{}, nil, err
		}
		if refused == nil {
			continue
		}
		if refused.Reason != ReasonIgnoredInput {
			return fail(*refused)
		}
		ignored = append(ignored, refused.Paths...)
	}
	if len(ignored) > 0 {
		return fail(ignoredInput(ignored))
	}
	if len(missingRequired) > 0 {
		return fail(rejected(ReasonEnvIncomplete, fmt.Errorf("required env_file is missing: %s", strings.Join(missingRequired, ", "))))
	}

	configRel, err := insideTop(loc.top, configFile)
	if err != nil {
		return QueueRequestRecord{}, nil, err
	}
	keyConfigFile, err := canonicalPath(configFile)
	if err != nil {
		return fail(rejected(ReasonConfigError, fmt.Errorf("config file: %w", err)))
	}
	keyConfigRel, err := insideTop(loc.top, keyConfigFile)
	if err != nil {
		return fail(rejected(ReasonConfigOutsideHead, fmt.Errorf("config file %s resolves outside the worktree %s", configFile, loc.top)))
	}
	key := RequestKey{staged: in.Staged, CommonDir: loc.commonDir, RelPath: loc.rel, Subproject: in.Subproject, Profile: profileName, Head: loc.head, Base: in.Base, ConfigPath: keyConfigRel, Fresh: in.Fresh || profile.Fresh}
	for _, f := range envFiles {
		key.EnvFiles = append(key.EnvFiles, EnvFileState{Location: f.Location, Present: f.Present, Digest: f.Digest})
	}
	if (in.Executor != "" || in.ExpectedKey != "") && os.Getenv(FederationEnv) == "" {
		return fail(rejected(ReasonConfigError, errors.New("remote execution requires a federation policy")))
	}
	if in.Executor != "" && !workerName.MatchString(in.Executor) {
		return fail(rejected(ReasonConfigError, errors.New("invalid worker name")))
	}
	if c.CI != nil && storeProfile(c.CI.Contract, profileName, key.Fresh, len(profile.ExternalGitInputs)) {
		scope, err := queueStoreScope(loc.root)
		if err != nil {
			return fail(rejected(ReasonConfigError, err))
		}
		key.direct = scope
	} else if path := os.Getenv(FederationEnv); path != "" {
		if key.Fresh || len(profile.ExternalGitInputs) > 0 {
			return fail(rejected(ReasonConfigError, errors.New("federation requires non-fresh verification without external Git inputs")))
		}
		scope, err := queueFederationScope(path, loc.root)
		if err != nil {
			return fail(rejected(ReasonConfigError, err))
		}
		key.direct = scope
		if in.ExpectedKey != "" {
			key.direct += fmt.Sprintf(":%s:%d", in.ExpectedKey, in.ExpectedGeneration)
		}
	}
	digest, err := key.Digest()
	if err != nil {
		return QueueRequestRecord{}, nil, err
	}
	rec := QueueRequestRecord{
		ExpectedGeneration: in.ExpectedGeneration, Executor: in.Executor, ExpectedKey: in.ExpectedKey, FederationScope: strings.SplitN(key.direct, ":", 2)[0], Key: digest, Profile: profileName, Subproject: in.Subproject, Fresh: key.Fresh,
		Root: loc.root, Top: loc.top, RelPath: loc.rel, CommonDir: loc.commonDir,
		Head: loc.head, Base: in.Base, ObjectFormat: loc.objectFormat, UID: os.Getuid(),
		ConfigPath: configRel, KeyConfigPath: keyConfigRel, EnvFiles: envFiles,
		Estimate: RequestEstimate{Class: profile.Admission.Class, WaitTimeout: profile.Admission.WaitTimeout, Timeout: profile.Timeout, Cores: profile.Admission.DeclaredCores()},
	}
	// The selected head identifies the input, not the lifetime of the
	// obligation. Keep the resolved profile intact for receipt comparison.
	local := !in.Rerun && !rec.Fresh && in.IntakePath != IntakePathWaitHandoff &&
		rec.Executor == "" && rec.FederationScope == "" && in.QueueSeries == ""
	wantsExpiry := profile.QueueExpireAfter != nil && profile.Purpose == "feedback"
	wantsSupersede := profile.QueueSupersedePending != nil && *profile.QueueSupersedePending
	policy := profile.QueuePolicy
	if in.Policy != "" {
		policy = in.Policy
	}
	if in.QueuePurpose == "required" {
		policy = requiredPolicy(in, profile, local)
	}
	if in.QueuePurpose == "user" || profile.Purpose == "release" {
		if in.Policy != "" && in.Policy != "all" {
			return fail(rejected(ReasonInvalidRequest, errors.New("user and release requests require policy all")))
		}
		policy = "all"
	}
	if local && in.QueuePurpose == "optional" && policy == "" && profile.QueueSupersedePending == nil {
		policy = "latest-pending"
	}
	transfer := in.QueuePurpose == "required" && policy == "latest-pending"
	if transfer && !local {
		return fail(rejected(ReasonInvalidRequest, errors.New("required latest-pending needs a local request without rerun, fresh, series or wait handoff")))
	}
	if transfer || (local && in.QueuePurpose == "optional" && policy == "latest-pending") {
		if in.Base != "" {
			if err := bindComparisonBase(profile); err != nil {
				return fail(rejected(ReasonConfigError, err))
			}
		}
		rec.RequiredProfile, err = resolvedProfileDigest(Options{Profile: profile})
		if err != nil {
			return QueueRequestRecord{}, nil, err
		}
		rec.RequiredContract = c.CI.Contract
	}
	switch policy {
	case "":
	case "all":
		wantsSupersede = false
	case "latest-pending", "latest-only":
		if transfer {
			wantsSupersede = true
			break
		}
		if in.protected() && in.Policy != "" {
			return fail(rejected(ReasonInvalidRequest, errors.New("protected requests cannot be replaced")))
		}
		if !in.protected() && !in.Rerun && !rec.Fresh && in.IntakePath != IntakePathWaitHandoff {
			if profile.Purpose != "" && profile.Purpose != "feedback" && (policy != "latest-pending" || in.QueuePurpose != "optional") {
				return fail(rejected(ReasonInvalidRequest, errors.New("profile does not allow replacement")))
			}
			in.QueuePurpose = "optional"
			wantsSupersede = true
		} else {
			policy = "all"
		}
	default:
		return fail(rejected(ReasonInvalidRequest, errors.New("invalid queue policy")))
	}
	rec.QueuePolicy = policy
	// A required cumulative interval always binds its endpoints. A profile
	// can still allow optional feedback to ignore the comparison base.
	rec.BaseIndependent = (transfer && profile.QueueRequiredPolicy != "cumulative" || in.QueuePurpose == "optional") && policy == "latest-pending" && rec.Executor == "" && rec.FederationScope == "" && profile.QueueBaseIndependent != nil && *profile.QueueBaseIndependent
	latest := policy == "latest-pending" || policy == "latest-only"
	allowSeries := policy != "all" && (latest || (profile.QueueAllowSeries != nil && *profile.QueueAllowSeries) ||
		(wantsSupersede && profile.Purpose == "feedback"))
	if err := in.validate(in.Head != "", in.Rerun, rec.Fresh, allowSeries); err != nil {
		return fail(rejected(ReasonInvalidRequest, err))
	}
	rec.QueueIntent = in.QueueIntent
	if err := rec.setPriority(in.Priority, profile.QueuePriority); err != nil {
		return fail(rejected(ReasonInvalidRequest, err))
	}
	implicit := in.CheckDirty && in.Head == ""
	switch {
	case in.QueueSeries != "":
	case in.protected() && !transfer:
		rec.ReplacementOff = replacementOffProtected
	case in.Rerun || rec.Fresh:
		rec.ReplacementOff = replacementOffRerunFresh
	case in.IntakePath == IntakePathWaitHandoff:
		rec.ReplacementOff = replacementOffWaitHandoff
	case !wantsSupersede && !wantsExpiry:
		rec.ReplacementOff = replacementOffPolicy
	case !implicit && !latest:
		// With expiry alone, naming a commit is not what turns replacement off.
		rec.ReplacementOff = replacementOffPolicy
		if wantsSupersede {
			rec.ReplacementOff = replacementOffPinned
		}
	default:
		branch := branchAt(ctx, loc.top, rec.Head)
		rec.ReplacementOff = replacementOffPolicy
		if wantsSupersede {
			target := c.CI.QueueTarget
			if target == "" && latest && local {
				target = inferredQueueTarget(ctx, rec, nil)
			}
			rec.SupersedeBranch, rec.ReplacementOff = replacementGroup(ctx, rec, target, branch)
			if latest && target != "" && branch != "" && rec.SupersedeBranch == branch &&
				rec.Executor == "" && rec.FederationScope == "" {
				rec.PendingTarget = queueTargetRemote + target
			}
		}
		// Expiry still follows the submitting checkout alone.
		if wantsExpiry && policy != "all" && !transfer && implicit && branch != "" {
			rec.QueueExpireAfter = *profile.QueueExpireAfter
		}
	}
	if transfer && profile.QueueRequiredPolicy == "cumulative" && in.Policy == "" && (!rec.targetGroup() || rec.Base == "") {
		// Pre-landing and baseless requests retain exact identity.
		rec.QueuePolicy, rec.ReplacementOff = "all", replacementOffProtected
		rec.SupersedeBranch, rec.PendingTarget, rec.RequiredProfile, rec.RequiredContract = "", "", "", ""
	}
	if transfer && in.Policy == "" {
		if err := rec.bindHostPolicy(profile); err != nil {
			return fail(rejected(ReasonInvalidRequest, err))
		}
	}
	if in.RequireCumulative && (!transfer || in.Policy != "" || !rec.targetGroup() || rec.Base == "" || rec.requiredPolicyOf(profile) != "cumulative") {
		return fail(rejected(ReasonInvalidRequest, errors.New("--require-cumulative: this request would not merge with adjacent landed ranges")))
	}
	if latest && rec.replacementEnabled() && !in.NoDebounce {
		rec.QueueDebounce, _ = time.ParseDuration(profile.QueueDebounce)
		rec.QueueMaxWait, _ = time.ParseDuration(profile.QueueMaxWait)
	}
	return rec, nil, nil
}

// check checks one config input against head. It returns why the request
// cannot use the input, or nil: the input lies or links outside the worktree,
// or only the worktree has it.
func (r *headConfigReader) check(ctx context.Context, input string, present bool) (*IntakeResult, error) {
	loc := r.loc
	outside := func(err error) (*IntakeResult, error) {
		r := rejected(ReasonConfigOutsideHead, err)
		return &r, nil
	}
	rel, err := insideTop(loc.top, input)
	if err != nil {
		return outside(fmt.Errorf("config input %s is outside the worktree %s", input, loc.top))
	}
	if present {
		if resolved, err := filepath.EvalSymlinks(input); err == nil {
			if _, err := insideTop(loc.top, resolved); err != nil {
				return outside(fmt.Errorf("config input %s resolves to %s outside the worktree %s", input, resolved, loc.top))
			}
		}
	}
	kind, known := r.kinds[rel]
	if !known {
		if kind, err = headObjectKind(ctx, loc.top, loc.head, rel); err != nil {
			return nil, err
		}
	}
	switch {
	case kind == "blob":
	case kind == "symlink":
		return outside(fmt.Errorf("config input %s is a link in %s to a path outside the worktree or an absolute path", rel, loc.head))
	case present:
		ignored := ignoredInput([]string{rel})
		return &ignored, nil
	}
	return nil, nil
}

// headConfigReader reads config files from the requested commit, which is what
// the drain runs with; the worktree may be on another commit or edited. When a
// read fails for a reason other than the content, refused or gitErr says why.
// kinds keeps the kind of each path read: a commit's content never changes, so
// check does not ask Git again.
type headConfigReader struct {
	loc     requestLocation
	kinds   map[string]string
	refused *IntakeResult
	gitErr  error
}

func (r *headConfigReader) read(ctx context.Context, path string) ([]byte, error) {
	rel, err := insideTop(r.loc.top, path)
	if err != nil {
		refused := rejected(ReasonConfigOutsideHead, fmt.Errorf("config input %s is outside the worktree %s", path, r.loc.top))
		r.refused = &refused
		return nil, err
	}
	kind, data, err := headObject(ctx, r.loc.top, r.loc.head, rel)
	if err != nil {
		r.gitErr = err
		return nil, err
	}
	r.kinds[rel] = kind
	if kind == "blob" {
		return data, nil
	}
	notRead := fmt.Errorf("%s in commit %s is not a readable file (%s)", rel, r.loc.head, kind)
	if kind == "missing" {
		notRead = fmt.Errorf("%s in commit %s: %w", rel, r.loc.head, fs.ErrNotExist)
		// An override is optional. One that only the worktree has is refused
		// with the other inputs, after the rules that rank before that.
		if strings.HasSuffix(path, config.OverrideExt) {
			return nil, notRead
		}
	}
	_, statErr := os.Lstat(path)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return nil, fmt.Errorf("config input %s: %w", path, statErr)
	}
	r.refused, r.gitErr = r.check(ctx, path, statErr == nil)
	return nil, notRead
}

// inspectRequestEnvFiles resolves every env_file declaration the way config
// loading does and measures it in the requester's worktree, never in head.
// missing lists the required declarations that are absent; an unresolved path
// or a present file that cannot be read is an error.
func inspectRequestEnvFiles(c *config.Config, top string) (files []RequestEnvFile, missing []string, err error) {
	return inspectEnvFilesAt(c, c.FileDir(), top)
}

// inspectEnvFilesAt is inspectRequestEnvFiles with the directory relative
// env_file paths resolve against given: the requester's config directory. The
// drain reads the head config inside its own work tree but measures env files
// where the request measured them (dva TASK-639 «작업 트리»). The scope's
// variables do not depend on the config directory, so the drain's scope
// resolves ${VAR} paths as the request's did when the process environment
// agrees.
func inspectEnvFilesAt(c *config.Config, basePath, top string) (files []RequestEnvFile, missing []string, err error) {
	report := config.InspectEnvFiles(c.EnvFile, basePath, c.EnvFileScope())
	files = []RequestEnvFile{}
	for _, e := range report.Entries {
		if e.Resolved == "" {
			return nil, nil, fmt.Errorf("env_file %s did not resolve to a path", e.File)
		}
		path := filepath.Clean(e.Resolved)
		present := true
		f, openErr := os.Open(path)
		switch {
		case openErr == nil:
			_ = f.Close()
		case errors.Is(openErr, fs.ErrNotExist):
			present = false
		default:
			return nil, nil, fmt.Errorf("env_file %s: %w", e.File, openErr)
		}
		if !present && e.Required {
			missing = append(missing, e.File)
		}
		state, err := measureEnvFile(top, path, present)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, RequestEnvFile{Path: path, Location: state.Location, Present: state.Present, Digest: state.Digest})
	}
	return files, missing, nil
}

// headObjectKind classifies <head>:<rel> with git cat-file --batch-check
// --follow-symlinks -Z: blob, tree, commit, tag, submodule, symlink, dangling,
// loop, notdir or missing. One query per call, so only the first NUL record is
// the answer (symlink and the three failures add a second one).
func headObjectKind(ctx context.Context, top, head, rel string) (string, error) {
	kind, _, err := catHeadObject(ctx, top, head, rel, "--batch-check")
	return kind, err
}

// headObject is headObjectKind with the content of a blob.
func headObject(ctx context.Context, top, head, rel string) (string, []byte, error) {
	kind, rest, err := catHeadObject(ctx, top, head, rel, "--batch")
	if err != nil || kind != "blob" {
		return kind, nil, err
	}
	data, ok := bytes.CutSuffix(rest, []byte{0})
	if !ok {
		return "", nil, fmt.Errorf("git cat-file --batch %s:%s: unterminated content", head, rel)
	}
	return kind, data, nil
}

// catHeadObject asks git cat-file about <head>:<rel> and returns its kind and
// the output after the first NUL record.
func catHeadObject(ctx context.Context, top, head, rel, mode string) (kind string, rest []byte, err error) {
	cmd := requestGit(ctx, top, "cat-file", mode, "--follow-symlinks", "-Z")
	cmd.Stdin = strings.NewReader(head + ":" + rel + "\x00")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("git cat-file %s %s:%s: %w: %s", mode, head, rel, err, bytes.TrimSpace(stderr.Bytes()))
	}
	record, rest, ok := bytes.Cut(out, []byte{0})
	if !ok {
		return "", nil, fmt.Errorf("git cat-file %s %s:%s: unterminated answer", mode, head, rel)
	}
	kind, err = parseBatchCheck(string(record))
	return kind, rest, err
}

func parseBatchCheck(record string) (string, error) {
	if strings.HasSuffix(record, " missing") {
		return "missing", nil
	}
	fields := strings.Split(record, " ")
	switch len(fields) {
	case 3:
		switch fields[1] {
		case "blob", "tree", "commit", "tag":
			return fields[1], nil
		}
	case 2:
		if fields[1] == "submodule" {
			return "submodule", nil
		}
		switch fields[0] {
		case "symlink", "dangling", "loop", "notdir":
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("unexpected git cat-file --batch-check answer %q", record)
}

// Propagate read-only object access through nested intake and profile probes.
type localQueueObjects struct{}

func localQueueContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, localQueueObjects{}, true)
}

// requestGit runs git with every GIT_* variable removed (a hook's GIT_DIR must
// not redirect -C) and LC_ALL=C. An empty dir runs without -C.
func requestGit(ctx context.Context, dir string, args ...string) *exec.Cmd {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	if ctx.Value(localQueueObjects{}) == true {
		args = append([]string{"--no-lazy-fetch", "--no-replace-objects"}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.WaitDelay = time.Second
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(key, "GIT_") || key == "LC_ALL" {
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C")
	return cmd
}

// revParseAll answers several git rev-parse options with one process, paths
// absolute and in the order asked. A path may hold a newline, which makes the
// joint answer ambiguous; each option is then asked alone.
func revParseAll(git func(args ...string) (string, error), options ...string) ([]string, error) {
	out, err := git(append([]string{"rev-parse", "--path-format=absolute"}, options...)...)
	if err != nil {
		return nil, err
	}
	answers := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(answers) != len(options) {
		answers = make([]string, len(options))
		for i, option := range options {
			if answers[i], err = git("rev-parse", "--path-format=absolute", option); err != nil {
				return nil, err
			}
		}
	}
	for i := range answers {
		answers[i] = strings.TrimSpace(answers[i])
	}
	return answers, nil
}

// branchAt names the branch checked out in top, or "" when HEAD is detached,
// unborn or not at head. One process reads both, so they describe one state.
func branchAt(ctx context.Context, top, head string) string {
	out, err := requestGitOutput(ctx, top, "rev-parse", "HEAD", "--symbolic-full-name", "HEAD")
	if err != nil {
		return ""
	}
	tip, ref, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if tip != head || !strings.HasPrefix(ref, "refs/heads/") {
		return ""
	}
	return ref
}

func requestGitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := requestGit(ctx, dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := bytes.TrimSpace(stderr.Bytes()); len(msg) > 0 {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return string(out), nil
}
