package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

// autoReuseConfig is supplied by the operator outside the repository. The
// profile hash attests the mapping between a local profile and the remote plan.
type autoReuseConfig struct {
	Root, Remote, TargetRef, Profile, ProfileSHA256, Scope string
	Project, Branch, RefType, Repository, Provider         string
	Managed                                                bool
	Pipechain, Verifier, Plan, PublicKey, Envelope         string
}

func newReuseProfileDigestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "reuse-profile-digest PROFILE",
		Short: "Print the resolved CI profile digest for a trusted reuse policy",
		Long:  "Resolve one CI profile and print the SHA-256 used to bind an operator-managed Pipechain reuse policy. This command does not run checks.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := loadConfig(config.ForCI())
			if err != nil {
				return err
			}
			p, err := c.ResolveCIProfile(args[0])
			if err != nil {
				return err
			}
			digest, err := profileSHA256(p)
			if err != nil {
				return err
			}
			return output.PrintJSON(struct {
				Profile string `json:"profile"`
				SHA256  string `json:"sha256"`
			}{args[0], digest})
		},
	}
}

func init() { registerCommands(ciCmd, outputJSONDoc, newReuseProfileDigestCommand()) }

func profileSHA256(profile config.CIProfile) (string, error) {
	b, err := json.Marshal(profile)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func gitAuto(ctx context.Context, root string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	c.WaitDelay = time.Second
	var out, diagnostic boundedBuffer
	c.Stdout = &out
	c.Stderr = &diagnostic
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("inspect Git %s: %w", args[0], err)
	}
	return strings.TrimSpace(out.buf.String()), nil
}

// autoGitSnapshot verifies HEAD, worktree cleanliness and target ancestry.
func autoGitSnapshot(ctx context.Context, root string, cfg autoReuseConfig, plan reusePlan) error {
	run := func(args ...string) (string, error) { return gitAuto(ctx, root, args...) }
	top, err := run("rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	top, err = filepath.EvalSymlinks(top)
	if err != nil || top != root {
		return errors.New("CI root is not the configured Git root")
	}
	checks := [][]string{{"status", "--porcelain=v1", "--untracked-files=all"}, {"rev-parse", "--verify", "HEAD"}, {"rev-parse", "--verify", "HEAD^{tree}"}, {"symbolic-ref", "--short", "HEAD"}, {"remote", "get-url", "origin"}, {"rev-parse", "--verify", cfg.TargetRef + "^{commit}"}, {"merge-base", "--all", "HEAD", cfg.TargetRef}}
	expected := []string{"", plan.Plan.Inputs.Source, plan.Plan.Inputs.Tree, cfg.Branch, cfg.Remote, plan.Plan.Inputs.Target, plan.Plan.Inputs.Base}
	for i, args := range checks {
		got, err := run(args...)
		if err != nil {
			return err
		}
		if got != expected[i] {
			return fmt.Errorf("automatic reuse Git identity mismatch for %s", args[0])
		}
	}
	return nil
}

func automaticPipechainReuse(ctx context.Context, cmd *cobra.Command, path, root, name string, profile config.CIProfile) (bool, error) {
	return withPipechainPolicy(ctx, cmd, path, root, name, profile, false)
}

func standardContractAllowsAutomaticReuse(contract string, otherwiseEligible bool) bool {
	return otherwiseEligible && contract != config.StandardCIContract
}

func withPipechainPolicy(ctx context.Context, cmd *cobra.Command, path, root, name string, profile config.CIProfile, submit bool) (bool, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(root) {
		return false, errors.New("automatic reuse requires absolute paths")
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	configPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(canonicalRoot, configPath)
	if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
		return false, errors.New("automatic reuse config must be outside the checkout")
	}
	data, err := readReuseFile(configPath)
	if err != nil {
		return false, err
	}
	var cfg autoReuseConfig
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return false, err
	}
	if len(profile.ExternalGitInputs) != 0 {
		return false, errors.New("automatic reuse does not support external Git inputs")
	}
	for _, p := range []string{cfg.Plan, cfg.PublicKey, cfg.Pipechain, cfg.Verifier, cfg.Envelope} {
		if !filepath.IsAbs(p) {
			return false, errors.New("automatic reuse inputs require absolute paths")
		}
		resolved, e := filepath.EvalSymlinks(p)
		if errors.Is(e, os.ErrNotExist) {
			parent, pe := filepath.EvalSymlinks(filepath.Dir(p))
			if pe == nil {
				resolved = filepath.Join(parent, filepath.Base(p))
				e = nil
			}
		}
		if e != nil {
			return false, e
		}
		r, e := filepath.Rel(canonicalRoot, resolved)
		if e != nil || r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator))) {
			return false, errors.New("automatic reuse inputs must be outside checkout")
		}
	}
	declaredRoot, err := filepath.EvalSymlinks(cfg.Root)
	if err != nil || declaredRoot != canonicalRoot || cfg.Profile != name || cfg.Scope == "" || cfg.Branch == "" || cfg.Remote == "" || !strings.HasPrefix(cfg.TargetRef, "refs/remotes/") {
		return false, errors.New("invalid automatic reuse policy")
	}
	hash, err := profileSHA256(profile)
	if err != nil {
		return false, err
	}
	if !reuseDigest.MatchString(cfg.ProfileSHA256) || cfg.ProfileSHA256 != hash {
		return false, errors.New("resolved profile differs from trusted reuse policy")
	}
	planData, err := readReuseFile(cfg.Plan)
	if err != nil {
		return false, err
	}
	var plan reusePlan
	if err := json.Unmarshal(planData, &plan); err != nil {
		return false, err
	}
	if plan.Scope != cfg.Scope {
		return false, errors.New("plan scope differs from trusted reuse policy")
	}
	if err := autoGitSnapshot(ctx, canonicalRoot, cfg, plan); err != nil {
		return false, err
	}
	var output bytes.Buffer
	child := &cobra.Command{}
	child.SetContext(ctx)
	child.SetOut(&output)
	opts := reuseOptions{project: cfg.Project, branch: cfg.Branch, refType: cfg.RefType, repository: cfg.Repository, provider: cfg.Provider, managed: cfg.Managed, pipechain: cfg.Pipechain, verifier: cfg.Verifier, plan: cfg.Plan, publicKey: cfg.PublicKey, envelope: cfg.Envelope, timeout: 30 * time.Second}
	if submit {
		recheck := func() error {
			for path, snapshot := range map[string][]byte{configPath: data, cfg.Plan: planData} {
				current, err := readReuseFile(path)
				if err != nil || !bytes.Equal(current, snapshot) {
					return errors.New("submission policy or plan changed")
				}
			}
			return autoGitSnapshot(ctx, canonicalRoot, cfg, plan)
		}
		return false, submitPipechain(ctx, cmd, opts, plan, cfg.ProfileSHA256, recheck)
	}
	err = runPipechainReuseWithPlan(child, opts, planData)
	if errors.Is(err, errPipechainMissing) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	current, err := readReuseFile(cfg.Plan)
	if err != nil || !bytes.Equal(planData, current) {
		return false, errors.New("automatic reuse plan changed")
	}
	if err := autoGitSnapshot(ctx, canonicalRoot, cfg, plan); err != nil {
		return false, err
	}
	_, err = cmd.OutOrStdout().Write(output.Bytes())
	return err == nil, err
}
