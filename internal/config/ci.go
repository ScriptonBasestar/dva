package config

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// DefaultCIProfileName is the profile `dva ci` runs when no profile is named:
// the fast edit-loop profile. commitCIProfileName only selects the commit
// profile's hard budget caps and is not a default.
const DefaultCIProfileName = "dev"

const (
	commitCIProfileName      = "commit"
	defaultCICommitTimeout   = 10 * time.Minute
	defaultCICommitWarnAfter = 5 * time.Minute
	defaultCIMaxParallel     = 1
	maxCIMaxParallel         = 32
)

var ciNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// CIParentRunEnv carries the parent CI run identity to a child process. CI
// steps may not set it: the supervisor owns its value for nested-run checks.
const CIParentRunEnv = "DVA_CI_PARENT_RUN"

// CICompositionEnv is issued only by opted-in native CI steps.
const CICompositionEnv = "DVA_CI_COMPOSITION"

// CIStagedHeadEnv names the verified synthetic commit of a staged queue request.
const CIStagedHeadEnv = "DVA_CI_STAGED_HEAD"

// CIExternalGitVerifiedEnv is set by the supervisor only after input measurement.
const CIExternalGitVerifiedEnv = "DVA_CI_EXTERNAL_GIT_VERIFIED"

// CIChildIndependentRoot is the only supported native child CI admission mode.
const CIChildIndependentRoot = "independent-root"

// CISubprojectEnv names the declared subproject a `dva ci --subproject` run
// checks. CI steps may not set it: only the validated flag value reaches steps.
const CISubprojectEnv = "DVA_CI_SUBPROJECT"

// CIConfig declares named CI gate profiles.
type CIConfig struct {
	Contract string `yaml:"contract,omitempty" json:"contract,omitempty"`
	Family   string `yaml:"family,omitempty" json:"family,omitempty"`
	// QueueTarget is the integration branch whose commits replace one another
	// in the CI queue, whichever worktree submits them.
	QueueTarget string `yaml:"queue_target,omitempty" json:"queue_target,omitempty"`

	Checks    map[string]CIStep    `yaml:"checks,omitempty" json:"checks,omitempty"`
	Dev       *CIProfile           `yaml:"dev,omitempty" json:"dev,omitempty"`
	Commit    *CIProfile           `yaml:"commit,omitempty" json:"commit,omitempty"`
	Integrate *CIProfile           `yaml:"integrate,omitempty" json:"integrate,omitempty"`
	Full      *CIProfile           `yaml:"full,omitempty" json:"full,omitempty"`
	Profiles  map[string]CIProfile `yaml:"profiles" json:"profiles"`
}

// branchName accepts components that start with a letter, digit or underscore,
// so a leading '-', '/' or '.' and an empty component never match.
var branchName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)

// PlainBranchName reports whether name is a short branch name that is safe to
// append to a ref prefix. It is stricter than git check-ref-format. The schema
// states the same rule for ci.queue_target.
func PlainBranchName(name string) bool {
	if len(name) > 180 || !branchName.MatchString(name) || name == "HEAD" || strings.HasPrefix(name, "refs/") || strings.Contains(name, "..") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

const StandardCIContract = "standard"

const StandardCIContractRevision = "e0dae66f418d762b826f332ea1b2ee8048139eab"

var requiredCIEntrypoints = [...]string{"dev", "commit", "integrate", "full"}

func StandardCIEntrypointNames() []string {
	return slices.Clone(requiredCIEntrypoints[:])
}

// CIProfile declares the ordered gates and shared budget for a CI invocation.
type CIProfile struct {
	QueueRequiredPolicy string `yaml:"queue_required_policy,omitempty" json:"queue_required_policy,omitempty"`
	QueuePolicy         string `yaml:"queue_policy,omitempty" json:"queue_policy,omitempty"`
	QueuePriority       string `yaml:"queue_priority,omitempty" json:"queue_priority,omitempty"`
	QueueDebounce       string `yaml:"queue_debounce,omitempty" json:"queue_debounce,omitempty"`
	QueueMaxWait        string `yaml:"queue_max_wait,omitempty" json:"queue_max_wait,omitempty"`

	QueueJUnit            []string             `yaml:"queue_junit,omitempty" json:"queue_junit,omitempty"`
	ExternalGitInputs     []CIExternalGitInput `yaml:"external_git_inputs,omitempty" json:"external_git_inputs,omitempty"`
	Purpose               string               `yaml:"purpose,omitempty" json:"purpose,omitempty"`
	Kind                  string               `yaml:"kind,omitempty" json:"kind,omitempty"`
	BudgetSources         map[string]string    `yaml:"-" json:"budget_sources,omitempty"`
	Admission             *CIAdmission         `yaml:"admission,omitempty" json:"admission,omitempty"`
	Fresh                 bool                 `yaml:"fresh,omitempty" json:"fresh,omitempty"`
	QueueOnly             bool                 `yaml:"queue_only,omitempty" json:"queue_only,omitempty"`
	QueueBaseRequired     bool                 `yaml:"queue_base_required,omitempty" json:"queue_base_required,omitempty"`
	QueuePrepare          *string              `yaml:"queue_prepare,omitempty" json:"queue_prepare,omitempty"`
	QueueRequiresDocker   bool                 `yaml:"queue_requires_docker,omitempty" json:"queue_requires_docker,omitempty"`
	QueueSupersedePending *bool                `yaml:"queue_supersede_pending,omitempty" json:"queue_supersede_pending,omitempty"`
	QueueBaseIndependent  *bool                `yaml:"queue_base_independent,omitempty" json:"queue_base_independent,omitempty"`
	QueueAllowSeries      *bool                `yaml:"queue_allow_series,omitempty" json:"queue_allow_series,omitempty"`
	QueueExpireAfter      *string              `yaml:"queue_expire_after,omitempty" json:"queue_expire_after,omitempty"`
	Description           string               `yaml:"description" json:"description"`
	Timeout               string               `yaml:"timeout" json:"timeout"`
	WarnAfter             string               `yaml:"warn_after" json:"warn_after"`
	MaxParallel           int                  `yaml:"max_parallel" json:"max_parallel"`
	FailFast              *bool                `yaml:"fail_fast,omitempty" json:"fail_fast,omitempty"`
	ToolJobs              *int                 `yaml:"tool_jobs,omitempty" json:"tool_jobs,omitempty"`
	Locks                 []string             `yaml:"locks" json:"locks"`
	Steps                 []CIStep             `yaml:"steps" json:"steps"`
	SelectionSteps        []CIStep             `yaml:"selection_steps,omitempty" json:"selection_steps,omitempty"`
}

// CIExternalGitInput declares a separate clean checkout used by a managed run.
type CIExternalGitInput struct {
	Path string `yaml:"path" json:"path"`
	Base string `yaml:"base" json:"base"`
}

// CIAdmission opts a profile into the host-wide cooperative resource budget.
type CIAdmission struct {
	Mode        string `yaml:"mode,omitempty" json:"mode,omitempty"`
	Class       string `yaml:"class" json:"class"`
	Priority    string `yaml:"priority" json:"priority"`
	WaitTimeout string `yaml:"wait_timeout" json:"wait_timeout"`
	// Cores is the optional core count the profile declares for the queue's
	// CPU share (dva TASK-638): a cooperative classification, not a CPU
	// limit. nil keeps the class default (light 1, heavy the whole share)
	// and the profile's earlier serialized shape.
	Cores *int `yaml:"cores,omitempty" json:"cores,omitempty"`
}

// DeclaredCores is the declared admission.cores, or 0 when absent.
func (a *CIAdmission) DeclaredCores() int {
	if a == nil || a.Cores == nil {
		return 0
	}
	return *a.Cores
}

// FailFastEnabled preserves the established cancellation behavior unless a
// profile explicitly sets fail_fast: false. A pointer distinguishes that explicit
// opt-out from an omitted field while profiles are merged across layers.
func (p CIProfile) FailFastEnabled() bool {
	return p.FailFast == nil || *p.FailFast
}

// CIStep is one named CI gate.
type CIStep struct {
	Selectable          bool              `yaml:"-" json:"-"`
	SelectionOnly       bool              `yaml:"-" json:"-"`
	TargetPattern       string            `yaml:"target_pattern,omitempty" json:"target_pattern,omitempty"`
	UnverifiedExitCodes []int             `yaml:"unverified_exit_codes,omitempty" json:"unverified_exit_codes,omitempty"`
	Condition           *CICondition      `yaml:"condition,omitempty" json:"condition,omitempty"`
	Reuse               *CIReuse          `yaml:"reuse,omitempty" json:"reuse,omitempty"`
	ChildCI             string            `yaml:"child_ci,omitempty" json:"child_ci,omitempty"`
	Name                string            `yaml:"name" json:"name"`
	Uses                string            `yaml:"uses,omitempty" json:"uses,omitempty"`
	Run                 string            `yaml:"run" json:"run"`
	DependsOn           []string          `yaml:"depends_on" json:"depends_on"`
	Workdir             string            `yaml:"workdir" json:"workdir"`
	Environment         map[string]string `yaml:"environment" json:"environment"`
	Timeout             string            `yaml:"timeout" json:"timeout"`
	HostSlot            bool              `yaml:"host_slot,omitempty" json:"host_slot,omitempty"`
	OCI                 *CIOCI            `yaml:"oci,omitempty" json:"oci,omitempty"`
}

// undefinedCIProfileError names the declared profiles so a caller can pick one,
// and says when the missing name is the implicit default.
func undefinedCIProfileError(name string, profiles map[string]CIProfile) error {
	declared := make([]string, 0, len(profiles))
	for key := range profiles {
		declared = append(declared, key)
	}
	sort.Strings(declared)
	list := "none"
	if len(declared) > 0 {
		list = strings.Join(declared, ", ")
	}
	if name == DefaultCIProfileName {
		return fmt.Errorf("ci profile %q is not defined (%q is the default when no profile is named; name one of the declared profiles: %s)", name, DefaultCIProfileName, list)
	}
	return fmt.Errorf("ci profile %q is not defined (declared profiles: %s)", name, list)
}

// CICondition selects a native step using a bounded, project-owned command.
type CICondition struct {
	Run     string `yaml:"run" json:"run"`
	Timeout string `yaml:"timeout" json:"timeout"`
}

// CIProfileName resolves the event before plan, receipt and queue identity
// are chosen. Only absence selects dev. A broken push declaration must fail.
func (c *Config) CIProfileName(name string) string {
	if name == "" {
		return DefaultCIProfileName
	}
	if name == "push" && c != nil && c.CI != nil {
		if _, ok := c.CI.Profiles[name]; !ok {
			return DefaultCIProfileName
		}
	}
	return name
}

// ResolveCIProfile resolves an executable profile without synthesizing steps.
func (c *Config) ResolveCIProfile(name string) (CIProfile, error) {
	return c.resolveCIProfile(name, false)
}

// ResolveCIProfileForSelection includes selection-only declarations for CLI selection.
func (c *Config) ResolveCIProfileForSelection(name string) (CIProfile, error) {
	return c.resolveCIProfile(name, true)
}

func (c *Config) resolveCIProfile(name string, includeSelectionOnly bool) (CIProfile, error) {
	name = c.CIProfileName(name)
	if err := validateCIProfileName(name); err != nil {
		return CIProfile{}, err
	}
	if c == nil || c.CI == nil {
		return CIProfile{}, undefinedCIProfileError(name, nil)
	}
	profile, ok := c.CI.profile(name)
	if !ok {
		return CIProfile{}, undefinedCIProfileError(name, c.CI.Profiles)
	}
	profile, err := c.CI.expandChecks(name, profile)
	if err != nil {
		return CIProfile{}, err
	}
	profile.Steps = append([]CIStep(nil), profile.Steps...)
	for _, selection := range profile.SelectionSteps {
		selection.Selectable = true
		selection.SelectionOnly = true
		profile.Steps = append(profile.Steps, selection)
	}
	profile.SelectionSteps = nil
	profile, err = c.resolveCIBudget(profile, c.CI.Family, name)
	if err != nil {
		return CIProfile{}, err
	}
	if profile.MaxParallel == 0 {
		profile.MaxParallel = defaultCIMaxParallel
	}
	if profile.Locks == nil {
		// Keep the effective manifest and dry-run contract an array when the
		// declaration omits optional shared-resource locks.
		profile.Locks = []string{}
	}
	if err := validateCIProfile(name, profile); err != nil {
		return CIProfile{}, err
	}
	if !includeSelectionOnly {
		steps := make([]CIStep, 0, len(profile.Steps))
		for _, step := range profile.Steps {
			if !step.SelectionOnly {
				steps = append(steps, step)
			}
		}
		profile.Steps = steps
	}
	return profile, nil
}

func (c *Config) validateCIProfiles() error {
	if c == nil || c.CI == nil {
		return nil
	}
	if err := c.CI.validateContract(); err != nil {
		return err
	}
	if c.CI.QueueTarget != "" && !PlainBranchName(c.CI.QueueTarget) {
		return fmt.Errorf("ci.queue_target %q must be a plain branch name such as develop", c.CI.QueueTarget)
	}
	checkNames := make([]string, 0, len(c.CI.Checks))
	for name := range c.CI.Checks {
		checkNames = append(checkNames, name)
	}
	sort.Strings(checkNames)
	for _, name := range checkNames {
		if err := validateCICheck(name, c.CI.Checks[name]); err != nil {
			return err
		}
	}
	if c.CI.Contract == StandardCIContract {
		for _, name := range requiredCIEntrypoints {
			if _, err := c.ResolveCIProfile(name); err != nil {
				return err
			}
		}
	}
	names := make([]string, 0, len(c.CI.Profiles))
	for name := range c.CI.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := c.ResolveCIProfile(name); err != nil {
			return err
		}
	}
	return nil
}

func (c *CIConfig) validateContract() error {
	if c.Contract != "" && c.Contract != StandardCIContract {
		return fmt.Errorf("ci contract %q is unsupported", c.Contract)
	}
	usesStandardFields := c.Dev != nil || c.Commit != nil || c.Integrate != nil || c.Full != nil || len(c.Checks) > 0
	if c.Contract == "" && usesStandardFields {
		return fmt.Errorf("ci.contract: standard is required when declaring standard entrypoints or checks")
	}
	if c.Contract != StandardCIContract {
		return nil
	}
	for _, name := range requiredCIEntrypoints {
		if c.entrypoint(name) == nil {
			return fmt.Errorf("ci.%s is required by ci.contract: standard", name)
		}
		if _, conflict := c.Profiles[name]; conflict {
			return fmt.Errorf("ci.profiles.%s conflicts with required ci.%s entrypoint", name, name)
		}
	}
	return nil
}

func (c *CIConfig) entrypoint(name string) *CIProfile {
	if c == nil {
		return nil
	}
	switch name {
	case "dev":
		return c.Dev
	case "commit":
		return c.Commit
	case "integrate":
		return c.Integrate
	case "full":
		return c.Full
	default:
		return nil
	}
}

func (c *CIConfig) setEntrypoint(name string, profile *CIProfile) {
	switch name {
	case "dev":
		c.Dev = profile
	case "commit":
		c.Commit = profile
	case "integrate":
		c.Integrate = profile
	case "full":
		c.Full = profile
	}
}

func (c *CIConfig) profile(name string) (CIProfile, bool) {
	if entrypoint := c.entrypoint(name); entrypoint != nil {
		return *entrypoint, true
	}
	profile, ok := c.Profiles[name]
	return profile, ok
}

func (c *CIConfig) expandChecks(profileName string, profile CIProfile) (CIProfile, error) {
	if c.Contract != StandardCIContract {
		return profile, nil
	}
	steps := append([]CIStep(nil), profile.Steps...)
	for i, step := range steps {
		if step.Uses == "" {
			continue
		}
		if step.Name != "" || strings.TrimSpace(step.Run) != "" || step.Condition != nil || step.Reuse != nil || step.OCI != nil || step.ChildCI != "" || step.HostSlot || step.Workdir != "" || len(step.Environment) > 0 || step.Timeout != "" || len(step.UnverifiedExitCodes) > 0 || step.TargetPattern != "" {
			return CIProfile{}, fmt.Errorf("ci profile %q: step uses %q cannot override check fields", profileName, step.Uses)
		}
		check, ok := c.Checks[step.Uses]
		if !ok {
			return CIProfile{}, fmt.Errorf("ci profile %q: uses references undefined ci.checks.%s", profileName, step.Uses)
		}
		dependsOn := step.DependsOn
		check.Name = step.Uses
		check.Uses = ""
		check.DependsOn = dependsOn
		steps[i] = check
	}
	profile.Steps = steps
	return profile, nil
}

func validateCICheck(name string, step CIStep) error {
	if !validCIName(name) {
		return fmt.Errorf("ci.checks key %q must match %s", name, ciNamePattern.String())
	}
	if step.Name != "" || step.Uses != "" || len(step.DependsOn) > 0 {
		return fmt.Errorf("ci.checks.%s must be one step without name, uses, or depends_on", name)
	}
	if strings.TrimSpace(step.Run) == "" && step.OCI == nil {
		return fmt.Errorf("ci.checks.%s requires a non-empty run or oci step", name)
	}
	if step.Selectable || step.SelectionOnly || step.TargetPattern != "" {
		return fmt.Errorf("ci.checks.%s cannot declare selection fields", name)
	}
	if err := step.validateUnverifiedCodes(); err != nil {
		return fmt.Errorf("ci.checks.%s: %w", name, err)
	}
	return nil
}

func validateCIProfile(name string, profile CIProfile) error {
	if profile.QueueOnly && (profile.Admission == nil || len(profile.ExternalGitInputs) != 0) {
		return fmt.Errorf("ci profile %q: queue_only requires admission and does not support external_git_inputs", name)
	}
	if cmd := profile.QueuePrepare; cmd != nil && (profile.Admission == nil || strings.TrimSpace(*cmd) == "" || strings.ContainsRune(*cmd, 0)) {
		return fmt.Errorf("ci profile %q: queue_prepare requires admission and a nonempty command without NUL", name)
	}
	if len(profile.QueueJUnit) > 32 {
		return fmt.Errorf("ci profile %q: queue_junit allows at most 32 files", name)
	}
	for i, path := range profile.QueueJUnit {
		if len(path) > 512 || !strings.HasSuffix(path, ".xml") || slices.Contains(profile.QueueJUnit[:i], path) {
			return fmt.Errorf("ci profile %q: queue_junit requires unique relative XML paths up to 512 bytes", name)
		}
		for component := range strings.SplitSeq(path, "/") {
			if !ciNamePattern.MatchString(component) {
				return fmt.Errorf("ci profile %q: invalid queue_junit path component", name)
			}
		}
	}
	switch profile.Purpose {
	case "", "feedback", "integration", "verification", "release":
	default:
		return fmt.Errorf("ci profile %q: invalid purpose %q", name, profile.Purpose)
	}
	if a := profile.Admission; a != nil {
		if a.Mode != "" && a.Mode != "required" && a.Mode != "when-policy-configured" {
			return fmt.Errorf("ci profile %q: invalid admission mode", name)
		}
		if a.Class != "heavy" && a.Class != "light" {
			return fmt.Errorf("ci profile %q: admission class must be heavy or light", name)
		}
		if a.Cores != nil && *a.Cores < 1 {
			return fmt.Errorf("ci profile %q: admission.cores must be a positive integer", name)
		}
		if a.Priority != "interactive" && a.Priority != "normal" && a.Priority != "background" {
			return fmt.Errorf("ci profile %q: invalid admission priority", name)
		}
		if _, err := parsePositiveCIDuration(name, "admission.wait_timeout", a.WaitTimeout); err != nil {
			return err
		}
		for _, step := range profile.Steps {
			if step.OCI != nil {
				return fmt.Errorf("ci profile %q: admission does not support OCI", name)
			}
			if step.ChildCI != "" {
				return fmt.Errorf("ci profile %q: admission does not support nested child CI", name)
			}
		}
	}
	if err := validateCIProfileName(name); err != nil {
		return err
	}
	seenLocks := make(map[string]struct{}, len(profile.Locks))
	for _, lock := range profile.Locks {
		if !validCIName(lock) {
			return fmt.Errorf("ci profile %q: lock %q must match %s", name, lock, ciNamePattern.String())
		}
		if _, duplicate := seenLocks[lock]; duplicate {
			return fmt.Errorf("ci profile %q: duplicate lock %q", name, lock)
		}
		seenLocks[lock] = struct{}{}
	}
	if profile.MaxParallel < 1 || profile.MaxParallel > maxCIMaxParallel {
		return fmt.Errorf("ci profile %q: max_parallel must be between 1 and %d", name, maxCIMaxParallel)
	}
	if profile.ToolJobs != nil && *profile.ToolJobs < 1 {
		return fmt.Errorf("ci profile %q: tool_jobs must be a positive integer", name)
	}
	if err := validateQueuePolicy(name, profile); err != nil {
		return err
	}
	if profile.QueueBaseIndependent != nil && *profile.QueueBaseIndependent {
		if profile.QueueBaseRequired || (profile.QueuePrepare != nil && strings.Contains(*profile.QueuePrepare, "DVA_BASE")) {
			return fmt.Errorf("ci profile %q: queue_base_independent conflicts with required or prepared comparison base", name)
		}
		if profile.Fresh || (profile.Purpose != "" && profile.Purpose != "feedback") {
			return fmt.Errorf("ci profile %q: queue_base_independent requires non-fresh feedback", name)
		}
		for _, step := range profile.Steps {
			_, overrides := step.Environment["DVA_BASE"]
			if strings.Contains(step.Run, "DVA_BASE") || (step.Condition != nil && strings.Contains(step.Condition.Run, "DVA_BASE")) || overrides || (step.Reuse != nil && slices.Contains(step.Reuse.Environment, "DVA_BASE")) {
				return fmt.Errorf("ci profile %q: queue_base_independent conflicts with DVA_BASE", name)
			}
		}
	}
	if profile.QueueAllowSeries != nil && *profile.QueueAllowSeries &&
		(profile.Fresh || (profile.Purpose != "" && profile.Purpose != "feedback")) {
		return fmt.Errorf("ci profile %q: queue_allow_series requires an unset or feedback purpose and fresh false", name)
	}
	if profile.QueueExpireAfter != nil {
		duration, err := parsePositiveCIDuration(name, "queue_expire_after", *profile.QueueExpireAfter)
		if err != nil {
			return err
		}
		if duration > 30*24*time.Hour {
			return fmt.Errorf("ci profile %q: queue_expire_after must not exceed 720h", name)
		}
		if profile.Purpose != "feedback" || profile.Fresh {
			return fmt.Errorf("ci profile %q: queue_expire_after requires purpose feedback and fresh false", name)
		}
	}
	profileTimeout, err := parsePositiveCIDuration(name, "timeout", profile.Timeout)
	if err != nil {
		return err
	}
	if name == commitCIProfileName && profileTimeout > defaultCICommitTimeout {
		return fmt.Errorf("ci profile %q: timeout must not exceed %s", name, defaultCICommitTimeout)
	}
	if profile.WarnAfter != "" {
		warnAfter, err := parsePositiveCIDuration(name, "warn_after", profile.WarnAfter)
		if err != nil {
			return err
		}
		if warnAfter > profileTimeout {
			return fmt.Errorf("ci profile %q: warn_after must not exceed timeout", name)
		}
		if name == commitCIProfileName && warnAfter > defaultCICommitWarnAfter {
			return fmt.Errorf("ci profile %q: warn_after must not exceed %s", name, defaultCICommitWarnAfter)
		}
	}
	if len(profile.Steps) == 0 {
		return fmt.Errorf("ci profile %q: steps must not be empty", name)
	}
	if len(profile.ExternalGitInputs) > 0 {
		if !profile.Fresh {
			return fmt.Errorf("ci profile %q: external_git_inputs requires fresh: true", name)
		}
		for _, input := range profile.ExternalGitInputs {
			if strings.TrimSpace(input.Path) == "" || strings.TrimSpace(input.Base) == "" {
				return fmt.Errorf("ci profile %q: each external_git_inputs entry needs path and base", name)
			}
		}
		for _, step := range profile.Steps {
			if step.OCI != nil || step.HostSlot || step.ChildCI != "" {
				return fmt.Errorf("ci profile %q: external_git_inputs requires managed native steps", name)
			}
		}
	}

	steps := make(map[string]CIStep, len(profile.Steps))
	for _, step := range profile.Steps {
		if profile.QueuePrepare != nil && step.Name == "queue-prepare" {
			return fmt.Errorf("ci profile %q: queue_prepare reserves step name queue-prepare", name)
		}
		if step.SelectionOnly && !step.Selectable {
			return fmt.Errorf("ci profile %q step %q: selection_only requires selectable", name, step.Name)
		}
		if step.Selectable && (step.OCI != nil || step.ChildCI != "" || step.Condition != nil) {
			return fmt.Errorf("ci profile %q step %q: selectable requires a native unconditional step", name, step.Name)
		}
		if step.TargetPattern != "" {
			if !step.Selectable {
				return fmt.Errorf("ci profile %q step %q: target_pattern requires selectable", name, step.Name)
			}
			if _, err := regexp.Compile("^(?:" + step.TargetPattern + ")$"); err != nil {
				return fmt.Errorf("ci profile %q step %q: invalid target_pattern: %w", name, step.Name, err)
			}
		}
		if !validCIName(step.Name) {
			return fmt.Errorf("ci profile %q: step name %q must match %s", name, step.Name, ciNamePattern.String())
		}
		if _, exists := steps[step.Name]; exists {
			return fmt.Errorf("ci profile %q: duplicate step name %q", name, step.Name)
		}
		if step.OCI == nil && strings.TrimSpace(step.Run) == "" {
			return fmt.Errorf("ci profile %q step %q: run must not be empty", name, step.Name)
		}
		if err := step.validateUnverifiedCodes(); err != nil {
			return fmt.Errorf("ci profile %q step %q: %w", name, step.Name, err)
		}
		if step.ChildCI != "" && step.ChildCI != CIChildIndependentRoot {
			return fmt.Errorf("ci profile %q step %q: child_ci must be independent-root", name, step.Name)
		}
		if step.ChildCI != "" && step.OCI != nil {
			return fmt.Errorf("ci profile %q step %q: child_ci is only supported by native run steps", name, step.Name)
		}
		if step.HostSlot && step.OCI != nil {
			return fmt.Errorf("ci profile %q step %q: host_slot is only supported by native run steps", name, step.Name)
		}
		if step.HostSlot && profile.Admission != nil {
			// Mirrors the run-time refusal in cirun.resolveHostSlotBridge (ISSUE-626).
			return fmt.Errorf("ci profile %q step %q: profile admission and host_slot cannot be combined", name, step.Name)
		}
		if step.Condition != nil {
			if step.OCI != nil || step.ChildCI != "" {
				return fmt.Errorf("ci profile %q step %q: condition requires a native step without child_ci", name, step.Name)
			}
			if strings.TrimSpace(step.Condition.Run) == "" {
				return fmt.Errorf("ci profile %q step %q: condition.run must not be empty", name, step.Name)
			}
			conditionTimeout, err := parsePositiveCIDuration(name+" step "+fmt.Sprintf("%q", step.Name), "condition.timeout", step.Condition.Timeout)
			if err != nil {
				return err
			}
			// condition.timeout bounds only the condition command and the step timeout only the
			// step command (ISSUE-628), so the two are not compared; both stay within the profile.
			if conditionTimeout > profileTimeout {
				return fmt.Errorf("ci profile %q step %q: condition.timeout must not exceed profile timeout", name, step.Name)
			}
		}
		if err := validateCIReuse(step); err != nil {
			return fmt.Errorf("ci profile %q step %q: %w", name, step.Name, err)
		}
		if step.OCI != nil {
			if strings.TrimSpace(step.Run) != "" || step.Workdir != "" || step.Environment != nil {
				return fmt.Errorf("ci profile %q step %q: oci is exclusive with run, workdir, and environment", name, step.Name)
			}
			if step.Timeout == "" {
				return fmt.Errorf("ci profile %q step %q: oci requires an explicit timeout", name, step.Name)
			}
			if err := validateCIOCI(name, step.Name, *step.OCI); err != nil {
				return err
			}
		}
		for _, key := range []string{CIParentRunEnv, CISubprojectEnv, CICompositionEnv, CIFreshEnv, CIDeadlineEnv, CITimeBudgetEnv, CIExternalGitVerifiedEnv, CIStagedHeadEnv, "DVA_CI_TARGET"} {
			if _, reserved := step.Environment[key]; reserved {
				return fmt.Errorf("ci profile %q step %q: environment must not set reserved %s", name, step.Name, key)
			}
		}
		if step.Timeout != "" {
			stepTimeout, err := parsePositiveCIDuration(name+" step "+fmt.Sprintf("%q", step.Name), "timeout", step.Timeout)
			if err != nil {
				return err
			}
			if stepTimeout > profileTimeout {
				return fmt.Errorf("ci profile %q step %q: timeout must not exceed profile timeout", name, step.Name)
			}
		}
		steps[step.Name] = step
	}
	for stepName, step := range steps {
		seenDependencies := make(map[string]struct{}, len(step.DependsOn))
		for _, dependency := range step.DependsOn {
			if !step.SelectionOnly && steps[dependency].SelectionOnly {
				return fmt.Errorf("ci profile %q step %q: normal step depends on selection-only step %q", name, stepName, dependency)
			}
			if !validCIName(dependency) {
				return fmt.Errorf("ci profile %q step %q: dependency %q must match %s", name, stepName, dependency, ciNamePattern.String())
			}
			if _, duplicate := seenDependencies[dependency]; duplicate {
				return fmt.Errorf("ci profile %q step %q: duplicate dependency %q", name, stepName, dependency)
			}
			seenDependencies[dependency] = struct{}{}
			if _, exists := steps[dependency]; !exists {
				return fmt.Errorf("ci profile %q step %q: dependency %q is not defined", name, stepName, dependency)
			}
		}
	}
	if hasCIStepCycle(steps) {
		return fmt.Errorf("ci profile %q: step dependencies contain a cycle", name)
	}
	return nil
}

func parsePositiveCIDuration(subject, field, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("ci %s: %s must be a positive duration", subject, field)
	}
	return duration, nil
}

// IsCIName reports whether a runtime CI identity has the declared name grammar.
func IsCIName(name string) bool { return ciNamePattern.MatchString(name) }

func validCIName(name string) bool { return IsCIName(name) }

func validateCIProfileName(name string) error {
	if !validCIName(name) {
		return fmt.Errorf("ci profile %q: name must match %s", name, ciNamePattern.String())
	}
	// The history subcommand forwards to the declared history profile when
	// called without receipt selectors.
	switch name {
	case "status", "logs", "queue", "retry-failed":
		return fmt.Errorf("ci profile %q: name is reserved", name)
	}
	return nil
}

func hasCIStepCycle(steps map[string]CIStep) bool {
	const (
		unseen = iota
		visiting
		visited
	)
	states := make(map[string]int, len(steps))
	var visit func(string) bool
	visit = func(name string) bool {
		switch states[name] {
		case visiting:
			return true
		case visited:
			return false
		}
		states[name] = visiting
		if slices.ContainsFunc(steps[name].DependsOn, visit) {
			return true
		}
		states[name] = visited
		return false
	}
	for name := range steps {
		if states[name] == unseen && visit(name) {
			return true
		}
	}
	return false
}

func mergeCIProfile(base, other CIProfile) CIProfile {
	if other.ExternalGitInputs != nil {
		base.ExternalGitInputs = other.ExternalGitInputs
	}
	if other.Purpose != "" {
		base.Purpose = other.Purpose
	}
	if other.Kind != "" {
		base.Kind = other.Kind
	}
	if other.Admission != nil {
		base.Admission = other.Admission
	}
	// A fresh profile cannot accidentally regain cached execution in an overlay.
	base.Fresh = base.Fresh || other.Fresh
	base.QueueOnly = base.QueueOnly || other.QueueOnly
	base.QueueBaseRequired = base.QueueBaseRequired || other.QueueBaseRequired
	if other.QueuePrepare != nil {
		base.QueuePrepare = other.QueuePrepare
	}
	base.QueueRequiresDocker = base.QueueRequiresDocker || other.QueueRequiresDocker
	if other.QueueJUnit != nil {
		base.QueueJUnit = slices.Clone(other.QueueJUnit)
	}
	if other.QueueSupersedePending != nil {
		base.QueueSupersedePending = other.QueueSupersedePending
	}
	if other.QueueRequiredPolicy != "" {
		base.QueueRequiredPolicy = other.QueueRequiredPolicy
	}
	if other.QueuePolicy != "" {
		base.QueuePolicy = other.QueuePolicy
	}
	if other.QueuePriority != "" {
		base.QueuePriority = other.QueuePriority
	}
	if other.QueueDebounce != "" {
		base.QueueDebounce = other.QueueDebounce
	}
	if other.QueueMaxWait != "" {
		base.QueueMaxWait = other.QueueMaxWait
	}
	if other.QueueBaseIndependent != nil {
		base.QueueBaseIndependent = other.QueueBaseIndependent
	}
	if other.QueueAllowSeries != nil {
		base.QueueAllowSeries = other.QueueAllowSeries
	}
	if other.QueueExpireAfter != nil {
		base.QueueExpireAfter = other.QueueExpireAfter
	}
	if other.Description != "" {
		base.Description = other.Description
	}
	if other.Timeout != "" {
		base.Timeout = other.Timeout
	}
	if other.WarnAfter != "" {
		base.WarnAfter = other.WarnAfter
	}
	if other.MaxParallel != 0 {
		base.MaxParallel = other.MaxParallel
	}
	if other.FailFast != nil {
		base.FailFast = other.FailFast
	}
	if other.ToolJobs != nil {
		base.ToolJobs = other.ToolJobs
	}
	if other.Locks != nil {
		base.Locks = other.Locks
	}
	if other.Steps != nil {
		base.Steps = other.Steps
	}
	if other.SelectionSteps != nil {
		base.SelectionSteps = other.SelectionSteps
	}
	return base
}

func validateQueuePolicy(name string, p CIProfile) error {
	if p.QueueRequiredPolicy == "cumulative" && (p.Fresh || p.Purpose == "release" || len(p.ExternalGitInputs) != 0) {
		return fmt.Errorf("ci profile %q: cumulative requires non-fresh local checks without external Git inputs", name)
	}
	switch p.QueueRequiredPolicy {
	case "", "all", "cumulative":
	case "latest-pending":
		if p.Fresh {
			return fmt.Errorf("ci profile %q: queue_required_policy latest-pending conflicts with fresh", name)
		}
	default:
		return fmt.Errorf("ci profile %q: invalid queue_required_policy %q", name, p.QueueRequiredPolicy)
	}
	switch p.QueuePolicy {
	case "", "all":
	case "latest-pending", "latest-only":
		if p.Fresh || (p.Purpose != "" && p.Purpose != "feedback") {
			return fmt.Errorf("ci profile %q: replaceable queue_policy requires non-fresh feedback", name)
		}
	default:
		return fmt.Errorf("ci profile %q: invalid queue_policy %q", name, p.QueuePolicy)
	}
	if p.QueuePolicy != "" && (p.QueueSupersedePending != nil || p.QueuePolicy == "all" && p.QueueAllowSeries != nil && *p.QueueAllowSeries) {
		return fmt.Errorf("ci profile %q: conflicting queue replacement settings", name)
	}
	switch p.QueuePriority {
	case "", "urgent", "high", "normal", "low":
	default:
		return fmt.Errorf("ci profile %q: invalid queue_priority", name)
	}
	if p.QueueDebounce == "" && p.QueueMaxWait == "" {
		return nil
	}
	d, err := parsePositiveCIDuration(name, "queue_debounce", p.QueueDebounce)
	if err != nil {
		return err
	}
	m, err := parsePositiveCIDuration(name, "queue_max_wait", p.QueueMaxWait)
	if err != nil {
		return err
	}
	if m < d || m > 24*time.Hour || p.QueuePolicy == "" || p.QueuePolicy == "all" {
		return fmt.Errorf("ci profile %q: debounce requires latest-pending or latest-only and queue_debounce <= queue_max_wait <= 24h", name)
	}
	return nil
}
