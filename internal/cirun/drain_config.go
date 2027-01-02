package cirun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// drainConfig is what «drain 한 번» 4.2 read from the head config in a drain
// work tree: the Options cirun.Run receives, the class and queue cores of the
// lease, the profile limits the window decides with, and the env files measured
// again at the requester's location for the join key.
type drainConfig struct {
	shared       *federationRun
	limitedLight bool
	opts         Options
	class        string
	cores        int
	limits       ProfileLimits
	envFiles     []EnvFileState
}

// drainEnvKeys are the variables user-level config and ci-budgets.yml come
// from; the drain records them on the request because it reads them from its
// own environment, never the requester's («cirun 변경» 설정 읽기).
var drainEnvKeys = []string{"HOME", "PATH", "XDG_CONFIG_HOME"}

func drainEnvNote() map[string]string {
	env := map[string]string{}
	for _, key := range drainEnvKeys {
		if v, ok := os.LookupEnv(key); ok {
			env[key] = v
		}
	}
	return env
}

// drainSkip is a 4.2 refusal: the request ends skipped with Reason, and Err
// says why.
type drainSkip struct {
	Reason string
	Err    error
}

func (s *drainSkip) Error() string { return s.Reason + ": " + s.Err.Error() }

func skipWith(reason string, err error) *drainSkip { return &drainSkip{Reason: reason, Err: err} }

// readDrainConfig reads the head config of rec in the work tree wt the way
// `dva ci` does, without the package-global config, DVA_FILE or a change of
// the working directory. The checks run in one order, so a request that two
// rules refuse always carries the first: config_error finding the file,
// config_drift, config_error loading it (which covers a profile that pairs
// admission with an OCI, child_ci or host_slot step), admission_required,
// config_outside_head, submodules, env_file_drift, exceeds_queue_share. The
// returned estimate is nil until the admission block is read and set on
// every return after it, skipped or not, so the record keeps the head's
// values for the next filter.
func readDrainConfig(ctx context.Context, rec QueueRequestRecord, wt string, policy resourceadmission.Policy) (drainConfig, *RequestEstimate, *drainSkip) {
	return resolveDrainConfig(ctx, rec, wt, &policy)
}

// Lookup only computes identity. Admission is always checked by readDrainConfig before execution.
func resolveDrainConfig(ctx context.Context, rec QueueRequestRecord, wt string, policy *resourceadmission.Policy) (drainConfig, *RequestEstimate, *drainSkip) {
	var dc drainConfig
	top, err := filepath.EvalSymlinks(wt)
	if err != nil {
		return dc, nil, skipWith(ReasonConfigError, err)
	}
	start := filepath.Join(top, filepath.FromSlash(rec.RelPath))
	file, err := config.DiscoverFile(start)
	if err != nil {
		return dc, nil, skipWith(ReasonConfigError, err)
	}
	// The found file is compared before it is loaded: an ancestor dva.yml
	// outside the tree is config_drift, whatever loading it would say.
	if want := filepath.Join(top, filepath.FromSlash(rec.ConfigPath)); file != want {
		return dc, nil, skipWith(ReasonConfigDrift, fmt.Errorf("the head config is %s, the request's was %s", file, want))
	}
	c, err := config.Load(start, config.ForCI(), config.FromFile(file))
	if err != nil {
		return dc, nil, skipWith(ReasonConfigError, err)
	}
	if rec.Subproject != "" {
		if _, ok := c.Subprojects[rec.Subproject]; !ok {
			return dc, nil, skipWith(ReasonConfigError, fmt.Errorf("unknown CI subproject %q", rec.Subproject))
		}
	}
	profile, err := c.ResolveCIProfile(rec.Profile)
	if err != nil {
		return dc, nil, skipWith(ReasonConfigError, err)
	}
	if profile.QueueBaseRequired && rec.Base == "" {
		return dc, nil, skipWith(ReasonInvalidRequest, fmt.Errorf("ci profile %q requires a recorded comparison commit", rec.Profile))
	}
	if rec.Base != "" {
		if err := validateQueueBase(ctx, wt, rec.ObjectFormat, rec.Base); err != nil {
			return dc, nil, skipWith(ReasonInvalidRequest, err)
		}
		if err := bindComparisonBase(profile); err != nil {
			return dc, nil, skipWith(ReasonConfigError, err)
		}
	}
	if profile.Admission == nil {
		return dc, nil, skipWith(ReasonAdmissionRequired, fmt.Errorf("ci profile %q in %s has no admission block", rec.Profile, rec.Head))
	}
	admission := profile.Admission
	estimate := &RequestEstimate{Class: admission.Class, WaitTimeout: admission.WaitTimeout, Timeout: profile.Timeout, Cores: admission.DeclaredCores()}
	limits, err := estimateLimits(*estimate)
	if err != nil {
		return dc, estimate, skipWith(ReasonConfigError, err)
	}
	if err := configInsideTop(top, file, c.Modules); err != nil {
		return dc, estimate, skipWith(ReasonConfigOutsideHead, err)
	}
	kind, err := headObjectKind(ctx, top, rec.Head, ".gitmodules")
	if err != nil {
		return dc, estimate, skipWith(ReasonConfigError, err)
	}
	if kind != "missing" {
		return dc, estimate, skipWith(ReasonSubmodules, fmt.Errorf("%s has .gitmodules; submodule content is not in a drain work tree", rec.Head))
	}
	reqDir := requesterConfigDir(rec)
	pinned := slices.ContainsFunc(rec.EnvFiles, func(f RequestEnvFile) bool { return f.Pinned })
	if pinned {
		if _, statErr := os.Lstat(rec.Top); errors.Is(statErr, fs.ErrNotExist) {
			if err := verifyReclaimedEnv(ctx, c, rec, top); err != nil {
				return dc, estimate, skipWith(ReasonEnvFileDrift, err)
			}
			reqDir = c.FileDir()
		}
		if err := bindPinnedEnv(ctx, c, rec, top); err != nil {
			return dc, estimate, skipWith(ReasonEnvFileDrift, err)
		}
	}
	files, _, err := inspectEnvFilesAt(c, reqDir, rec.Top)
	if pinned && len(files) == len(rec.EnvFiles) {
		for i, f := range rec.EnvFiles {
			if f.Pinned || reqDir == c.FileDir() {
				if files[i].Path != filepath.Join(top, filepath.FromSlash(f.Location)) {
					return dc, estimate, skipWith(ReasonEnvFileDrift, errors.New("pinned env_file path changed"))
				}
				files[i].Path, files[i].Location, files[i].Pinned = f.Path, f.Location, f.Pinned
			}
		}
	}
	if err != nil {
		return dc, estimate, skipWith(ReasonConfigError, err)
	}
	if drift := sameEnvFiles(rec.EnvFiles, files); drift != nil {
		if _, statErr := os.Lstat(rec.Top); pinned || !errors.Is(statErr, fs.ErrNotExist) {
			return dc, estimate, skipWith(ReasonEnvFileDrift, drift)
		}
		if err := verifyReclaimedEnv(ctx, c, rec, top); err != nil {
			return dc, estimate, skipWith(ReasonEnvFileDrift, fmt.Errorf("%w: %w", drift, err))
		}
		reqDir, files = c.FileDir(), rec.EnvFiles
	}
	cores := resourceadmission.QueueCores(admission.Class, admission.DeclaredCores())
	if policy != nil {
		if err := resourceadmission.CheckQueueShare(*policy, admission.Class, cores); err != nil {
			if _, ok := errors.AsType[*resourceadmission.QueueShareError](err); ok {
				return dc, estimate, skipWith(resourceadmission.ReasonExceedsQueueShare, err)
			}
			return dc, estimate, skipWith(ReasonConfigError, err)
		}
	}
	// Apply from the same directory that passed the drift check.
	env := c.EnvFileScope()
	applied := config.ApplyEnvFiles(c.EnvFile, reqDir, env)
	if err := applied.Err(); err != nil {
		return dc, estimate, skipWith(ReasonConfigError, err)
	}
	if pinned || rec.FederationScope != "" {
		if len(applied.Entries) != len(files) {
			return dc, estimate, skipWith(ReasonEnvFileDrift, errors.New("shared env_file count changed"))
		}
		for i, e := range applied.Entries {
			if (e.Status == config.EnvInputLoaded) != files[i].Present || e.ParsedDigest() != files[i].Digest {
				return dc, estimate, skipWith(ReasonEnvFileDrift, errors.New("shared env_file changed during parsing"))
			}
		}
	}
	dc.opts = Options{ConfigPath: filepath.Base(c.FilePath()), Root: c.FileDir(), ProfileName: rec.Profile, Subproject: rec.Subproject, Profile: profile, Env: env.EnvSlice(), Fresh: rec.Fresh || profile.Fresh, Contract: c.CI.Contract, Entrypoint: rec.Profile}
	if c.CI.Contract == config.StandardCIContract {
		dc.opts.Scope = "full"
	}
	if rec.Base != "" {
		dc.opts.Env = setCIEnvironment(dc.opts.Env, "DVA_BASE", rec.Base)
	}
	dc.opts.WorkerEnvironment = map[string]bool{}
	for _, key := range []string{"CARGO_BUILD_JOBS", "RUST_TEST_THREADS"} {
		_, dc.opts.WorkerEnvironment[key] = env.Vars[key]
	}
	dc.class, dc.cores, dc.limits = admission.Class, cores, limits
	for _, f := range files {
		dc.envFiles = append(dc.envFiles, EnvFileState{Location: f.Location, Present: f.Present, Digest: f.Digest})
	}
	if rec.StagedInput {
		if err := verifyStagedObject(ctx, top, rec); err != nil {
			return dc, estimate, skipWith(ReasonInvalidRequest, err)
		}
		dc.opts.stagedHead = rec.Head
	}
	if rec.Base != "" || rec.StagedInput {
		key, err := drainRekey(rec, dc.envFiles)(Attestation{})
		if err != nil {
			return dc, estimate, skipWith(ReasonInvalidRequest, err)
		}
		digest, err := key.Digest()
		if err != nil {
			return dc, estimate, skipWith(ReasonInvalidRequest, err)
		}
		if digest != rec.Key {
			return dc, estimate, skipWith(ReasonInvalidRequest, errors.New("recorded comparison base does not match the request key"))
		}
	}
	return dc, estimate, nil
}

// estimateLimits parses an estimate's durations. An empty one stays zero,
// which EffectiveLimit refuses.
func estimateLimits(e RequestEstimate) (ProfileLimits, error) {
	var limits ProfileLimits
	var err error
	if e.Timeout != "" {
		if limits.Timeout, err = time.ParseDuration(e.Timeout); err != nil {
			return ProfileLimits{}, fmt.Errorf("ci profile timeout: %w", err)
		}
	}
	if e.WaitTimeout != "" {
		if limits.WaitTimeout, err = time.ParseDuration(e.WaitTimeout); err != nil {
			return ProfileLimits{}, fmt.Errorf("ci profile admission wait_timeout: %w", err)
		}
	}
	// Admission waits and stop grace belong to the window budget, not the CPU exemption.
	limits.shortLight = e.Class == "light" && e.Cores >= 0 && e.Cores <= 1 &&
		limits.Timeout > 0 && limits.Timeout <= 10*time.Second && limits.WaitTimeout > 0
	return limits, nil
}

// requesterConfigDir is the directory of the request's config file in the
// requester's worktree: where relative env_file paths resolved at intake.
func requesterConfigDir(rec QueueRequestRecord) string {
	return filepath.Join(rec.Top, filepath.Dir(filepath.FromSlash(rec.ConfigPath)))
}

// configInsideTop checks that the config file, its override and its modules,
// each when present, resolve inside top: a committed link to a file outside
// the head must not decide the run.
func configInsideTop(top, file string, modules []string) error {
	inputs := []string{file, strings.TrimSuffix(file, ".yml") + config.OverrideExt}
	for _, mod := range modules {
		inputs = append(inputs, filepath.Join(filepath.Dir(file), config.DotDirName, mod+".yml"))
	}
	for _, input := range inputs {
		if _, err := os.Lstat(input); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(input)
		if err != nil {
			return fmt.Errorf("config input %s: %w", input, err)
		}
		if _, err := insideTop(top, resolved); err != nil {
			return fmt.Errorf("config input %s resolves to %s outside the work tree %s", input, resolved, top)
		}
	}
	return nil
}

// sameEnvFiles compares the env files measured again with the record: the
// literal path, location, presence and content digest of every declaration.
func sameEnvFiles(recorded, now []RequestEnvFile) error {
	if len(recorded) != len(now) {
		return fmt.Errorf("the head config declares %d env files, the request had %d", len(now), len(recorded))
	}
	for i := range now {
		if now[i] != recorded[i] {
			return fmt.Errorf("env_file %s changed since the request (present %t, was %t)", now[i].Path, now[i].Present, recorded[i].Present)
		}
	}
	return nil
}

// drainRekey is the key function the drain gives joinFlight: the record's
// values with the env files measured again just before the run. An
// asynchronous request runs a commit, so DirtyDigest stays empty and the key
// matches the record's key exactly when the env files did not change.
func drainRekey(rec QueueRequestRecord, envFiles []EnvFileState) func(Attestation) (RequestKey, error) {
	return func(Attestation) (RequestKey, error) {
		return RequestKey{
			staged: rec.StagedInput, direct: rec.localFederationKey(), CommonDir: rec.CommonDir, RelPath: rec.RelPath, Subproject: rec.Subproject,
			Profile: rec.Profile, Head: rec.Head, Base: rec.Base, ConfigPath: rec.KeyConfigPath,
			EnvFiles: envFiles, Fresh: rec.Fresh,
		}, nil
	}
}

// Bind comparison input identically when fingerprinting and running a profile.
func bindComparisonBase(profile config.CIProfile) error {
	for i, step := range profile.Steps {
		if _, defined := step.Environment["DVA_BASE"]; defined {
			return fmt.Errorf("CI step %q overrides the queued comparison base", step.Name)
		}
		if step.Reuse != nil && !slices.Contains(step.Reuse.Environment, "DVA_BASE") {
			reuse := *step.Reuse
			reuse.Environment = append(slices.Clone(reuse.Environment), "DVA_BASE")
			profile.Steps[i].Reuse = &reuse
		}
	}
	return nil
}
