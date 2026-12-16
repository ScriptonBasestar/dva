package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/spf13/cobra"
)

func init() { ciCmd.AddCommand(newPipechainSubmitCommand()) }

func pipechainSubmitAllowedForContract(contract string) bool {
	return contract != config.StandardCIContract
}

func newPipechainSubmitCommand() *cobra.Command {
	var policy string
	cmd := &cobra.Command{
		Use: "submit-pipechain PROFILE", Short: "Find or submit one remote build without running local checks",
		Long: "Use an external trusted policy and a clean branch. Returns a build identity only. Verify the signed result separately with ci reuse.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{
					"action": "preview", "profile": args[0], "plan": "validate policy and Git state, look up exact build, submit only on miss, reconcile identity",
				})
			}
			if os.Getenv("PIPECHAIN_BUILD_ID") != "" {
				return errors.New("nested Pipechain submission is disabled")
			}
			c, err := loadConfig(config.ForCI())
			if err != nil {
				return err
			}
			if !pipechainSubmitAllowedForContract(c.CI.Contract) {
				return errors.New("submit-pipechain does not produce standard CI evidence; run the declared CI entrypoint")
			}
			profile, err := c.ResolveCIProfile(args[0])
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			_, err = withPipechainPolicy(ctx, cmd, policy, c.FileDir(), args[0], profile, true)
			return err
		},
	}
	cmd.Flags().StringVar(&policy, "policy", "", "Absolute path to the external Pipechain policy")
	return cmd
}

// Use only stable execution inputs. Receipt ownership is assigned after admission.
func pipechainSubmissionKey(o reuseOptions, p reusePlan, profile string) string {
	i := p.Plan.Inputs
	data, _ := json.Marshal([]string{o.project, o.branch, o.refType, o.repository, o.provider, profile, p.Scope, i.Source, i.Tree, i.Target, i.Base, i.PolicyDigest})
	return fmt.Sprintf("dva-v1:%x", sha256.Sum256(data))
}

func submitPipechain(ctx context.Context, cmd *cobra.Command, o reuseOptions, p reusePlan, profile string, recheck func() error) error {
	i := p.Plan.Inputs
	if !o.managed || o.repository == "" || o.provider == "" || o.refType != "branch" || !reuseUUID.MatchString(o.project) ||
		o.branch == "" || strings.TrimSpace(o.branch) != o.branch || p.Scope == "" || strings.TrimSpace(p.Scope) != p.Scope ||
		!reuseSHA.MatchString(i.Source) || !reuseSHA.MatchString(i.Target) || !reuseDigest.MatchString(i.PolicyDigest) {
		return errors.New("submission requires a managed branch and a pinned project, scope, commits and policy")
	}
	raw, err := reuseRun(ctx, o.pipechain, pipechainLookupArgs(o, p)...)
	if err != nil {
		return err
	}
	action := "existing"
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := recheck(); err != nil {
			return err
		}
		action = "submitted"
		raw, err = reuseRun(ctx, o.pipechain, "builds", "trigger", o.project,
			"--branch", o.branch, "--ref", i.Source, "--target-sha", i.Target,
			"--check-scope", p.Scope, "--input-evidence-version", "1",
			"--require-repository-url", o.repository, "--require-provider", o.provider,
			"--require-policy-sha256", "sha256:"+i.PolicyDigest,
			"--idempotency-key", pipechainSubmissionKey(o, p, profile), "--json")
		if err != nil {
			return fmt.Errorf("submission unconfirmed; reconcile with unchanged inputs: %w", err)
		}
	}
	var b reuseBuild
	if json.Unmarshal(raw, &b) != nil || !reuseUUID.MatchString(b.ID) || b.ProjectID != o.project || b.Branch != o.branch || b.CommitSHA != i.Source || b.TargetSHA != i.Target || b.CheckScope != p.Scope || b.PolicySHA256 != "sha256:"+i.PolicyDigest || b.InputEvidenceVersion != 1 || b.SupersededBy != nil || b.Status == "" {
		return errors.New("unconfirmed Pipechain build identity; reconcile with unchanged inputs")
	}
	if action == "submitted" {
		// Confirm that the newly admitted build is visible under the same managed inputs.
		confirmed, err := reuseRun(ctx, o.pipechain, pipechainLookupArgs(o, p)...)
		var current reuseBuild
		if err != nil || json.Unmarshal(confirmed, &current) != nil || current.ID != b.ID || current.SupersededBy != nil || current.Status == "" {
			return fmt.Errorf("build %s not confirmed by managed lookup; reconcile with unchanged inputs", b.ID)
		}
		b.Status = current.Status
		if current != b {
			return errors.New("remote Pipechain identity changed after submission")
		}
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"action": action, "build_id": b.ID, "build_status": b.Status})
}
