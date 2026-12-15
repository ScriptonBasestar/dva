package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const reuseLimit = 1 << 20

var errPipechainMissing = errors.New("no matching Pipechain build")

var reuseUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var reuseSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
var reuseDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type reusePlan struct {
	Scope string
	Plan  struct {
		Owner struct {
			BuildID        string
			Attempt        int
			AgentID, RunID string
		}
		Inputs struct {
			Source, Tree, Target, Base, PipelineSHA256, PolicyDigest string
			Checkouts, Images                                        map[string]string
		}
		Required map[string]string
	}
	MaxAgeSeconds int64
}

type reuseBuild struct {
	ID                   string  `json:"id"`
	ProjectID            string  `json:"project_id"`
	Branch               string  `json:"branch"`
	CommitSHA            string  `json:"commit_sha"`
	TargetSHA            string  `json:"target_sha"`
	CheckScope           string  `json:"check_scope"`
	PolicySHA256         string  `json:"policy_sha256"`
	InputEvidenceVersion int     `json:"input_evidence_version"`
	Status               string  `json:"status"`
	SupersededBy         *string `json:"superseded_by_build_id"`
}

type reuseOptions struct {
	project, branch, refType, repository, provider, pipechain, verifier, plan, publicKey, envelope string
	managed                                                                                        bool
	timeout                                                                                        time.Duration
}

func readReuseFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, reuseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > reuseLimit {
		return nil, errors.New("reuse input exceeds 1 MiB")
	}
	return b, nil
}

// boundedBuffer limits child output without allowing unbounded memory growth.
type boundedBuffer struct {
	buf      bytes.Buffer
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > reuseLimit-b.buf.Len() {
		b.exceeded = true
		return 0, errors.New("child output exceeds limit")
	}
	return b.buf.Write(p)
}

var reuseRun = func(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = time.Second
	var stdout, stderr boundedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s failed: %w", filepath.Base(binary), err)
	}
	if stdout.exceeded || stderr.exceeded {
		return nil, errors.New("child output exceeds limit")
	}
	return stdout.buf.Bytes(), nil
}

func runPipechainReuse(cmd *cobra.Command, o reuseOptions) error {
	planBytes, err := readReuseFile(o.plan)
	if err != nil {
		return err
	}
	return runPipechainReuseWithPlan(cmd, o, planBytes)
}

// runPipechainReuseWithPlan uses the caller's pinned bytes for both lookup and
// verification. It never reloads the plan from its mutable original path.
func runPipechainReuseWithPlan(cmd *cobra.Command, o reuseOptions, planBytes []byte) error {
	if !filepath.IsAbs(o.pipechain) || !filepath.IsAbs(o.verifier) {
		return errors.New("--pipechain and --verifier must be absolute trusted executable paths")
	}
	if !reuseUUID.MatchString(o.project) || strings.TrimSpace(o.branch) != o.branch || o.branch == "" || (o.refType != "branch" && o.refType != "tag") || o.timeout <= 0 || o.timeout > 5*time.Minute {
		return errors.New("invalid project, branch, ref type or timeout")
	}
	if o.managed != (o.repository != "" && o.provider != "") || (!o.managed && (o.repository != "" || o.provider != "")) {
		return errors.New("managed lookup requires repository URL and provider together")
	}
	var plan reusePlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return fmt.Errorf("invalid plan: %w", err)
	}
	input := plan.Plan.Inputs
	if plan.Scope == "" || strings.TrimSpace(plan.Scope) != plan.Scope || !reuseUUID.MatchString(plan.Plan.Owner.BuildID) || !reuseSHA.MatchString(input.Source) || !reuseSHA.MatchString(input.Target) || !reuseDigest.MatchString(input.PolicyDigest) {
		return errors.New("invalid plan identity")
	}
	keyBytes, err := readReuseFile(o.publicKey)
	if err != nil {
		return err
	}
	// Freeze the same bytes for the entire operation. Files are private and removed on return.
	dir, err := os.MkdirTemp("", "dva-pipechain-reuse-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for name, data := range map[string][]byte{"plan": planBytes, "key": keyBytes} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), o.timeout)
	defer cancel()
	args := pipechainLookupArgs(o, plan)
	raw, err := reuseRun(ctx, o.pipechain, args...)
	if err != nil {
		return err
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errPipechainMissing
	}
	var b reuseBuild
	if err := json.Unmarshal(raw, &b); err != nil {
		return errors.New("invalid Pipechain build response")
	}
	if b.ID != plan.Plan.Owner.BuildID || b.ProjectID != o.project || b.Branch != o.branch || b.CommitSHA != input.Source || b.TargetSHA != input.Target || b.CheckScope != plan.Scope || b.PolicySHA256 != "sha256:"+input.PolicyDigest || b.InputEvidenceVersion != 1 || b.SupersededBy != nil {
		return errors.New("remote Pipechain build does not match the pinned plan")
	}
	if b.Status != "success" {
		return fmt.Errorf("remote Pipechain build is %q and cannot be reused", b.Status)
	}
	envelopeBytes, err := readReuseFile(o.envelope)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "envelope"), envelopeBytes, 0600); err != nil {
		return err
	}
	receipt, err := reuseRun(ctx, o.verifier, "verify", filepath.Join(dir, "plan"), filepath.Join(dir, "key"), filepath.Join(dir, "envelope"))
	if err != nil {
		return err
	}
	// Confirm that a newer build did not replace the selected one while the
	// signed receipt was being verified.
	current, err := reuseRun(ctx, o.pipechain, args...)
	if err != nil {
		return err
	}
	var after reuseBuild
	if json.Unmarshal(current, &after) != nil || after != b {
		return errors.New("remote Pipechain build changed during verification")
	}
	// A successful process exit alone is not proof of a matching receipt.
	var verified reusePlan
	var result struct {
		Results []struct{ ID, Verdict, InvocationDigest string }
	}
	if json.Unmarshal(receipt, &verified.Plan) != nil || verified.Plan.Owner != plan.Plan.Owner ||
		!reflect.DeepEqual(verified.Plan.Inputs, input) || json.Unmarshal(receipt, &result) != nil ||
		len(result.Results) == 0 || len(result.Results) != len(plan.Plan.Required) {
		return errors.New("verifier returned an incomplete or foreign receipt")
	}
	for _, check := range result.Results {
		if check.Verdict != "PASS" || check.InvocationDigest == "" || plan.Plan.Required[check.ID] != check.InvocationDigest {
			return errors.New("verifier returned unexpected or unsuccessful checks")
		}
		delete(plan.Plan.Required, check.ID)
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
		Status  string          `json:"status"`
		BuildID string          `json:"build_id"`
		Receipt json.RawMessage `json:"receipt"`
	}{"reused", b.ID, receipt})
}

func newCIPipechainReuseCommand() *cobra.Command {
	var o reuseOptions
	cmd := &cobra.Command{
		Use: "reuse", Short: "Reuse a verified existing Pipechain result",
		Long: `Look up the latest Pipechain build for the project, branch and pinned plan.
Supply trusted absolute paths for --pipechain and --verifier, the independent
--plan and --public-key, and the signed --envelope. Managed checkouts also
require --managed, --repository-url and --provider.

Only a matching, successful build with a valid receipt returns reused JSON.
Missing, pending, failed or changed builds return an error without submitting
work to either queue.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runPipechainReuse(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.project, "project", "", "Pipechain project UUID")
	f.StringVar(&o.branch, "branch", "", "Exact source branch")
	f.StringVar(&o.refType, "ref-type", "branch", "Source ref type")
	f.BoolVar(&o.managed, "managed", false, "Match a managed checkout")
	f.StringVar(&o.repository, "repository-url", "", "Managed checkout repository URL")
	f.StringVar(&o.provider, "provider", "", "Managed checkout provider")
	f.StringVar(&o.pipechain, "pipechain", "", "Absolute path to trusted Pipechain CLI")
	f.StringVar(&o.verifier, "verifier", "", "Absolute path to trusted receipt verifier")
	f.StringVar(&o.plan, "plan", "", "Pinned verification plan JSON")
	f.StringVar(&o.publicKey, "public-key", "", "Pinned Ed25519 public key")
	f.StringVar(&o.envelope, "envelope", "", "Signed receipt envelope JSON")
	f.DurationVar(&o.timeout, "timeout", 30*time.Second, "Maximum total lookup and verification duration")
	return cmd
}

func init() { ciCmd.AddCommand(newCIPipechainReuseCommand()) }

func pipechainLookupArgs(o reuseOptions, plan reusePlan) []string {
	input := plan.Plan.Inputs
	args := []string{"builds", "lookup", o.project, "--branch", o.branch, "--ref-type", o.refType, fmt.Sprintf("--managed=%t", o.managed), "--commit-sha", input.Source, "--target-sha", input.Target, "--check-scope", plan.Scope, "--policy-sha256", "sha256:" + input.PolicyDigest, "--input-evidence-version", "1", "--allow-empty"}
	if o.managed {
		args = append(args, "--repository-url", o.repository, "--provider", o.provider)
	}
	return args
}
