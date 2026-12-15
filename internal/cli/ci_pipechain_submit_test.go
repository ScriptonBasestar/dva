package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestPipechainSubmitExactMissOnly(t *testing.T) {
	old := reuseRun
	t.Cleanup(func() { reuseRun = old })
	opts := reuseOptions{project: "11111111-1111-4111-8111-111111111111", branch: "topic", refType: "branch", repository: "example/repo", provider: "gitlab", managed: true}
	var plan reusePlan
	plan.Scope = "commit"
	i := &plan.Plan.Inputs
	i.Source = strings.Repeat("a", 40)
	i.Target = strings.Repeat("b", 40)
	i.PolicyDigest = strings.Repeat("c", 64)
	profile := strings.Repeat("d", 64)
	build := reuseBuild{ID: "22222222-2222-4222-8222-222222222222", ProjectID: opts.project, Branch: opts.branch, CommitSHA: i.Source, TargetSHA: i.Target, PolicySHA256: "sha256:" + i.PolicyDigest, CheckScope: plan.Scope, InputEvidenceVersion: 1, Status: "queued"}
	encoded, err := json.Marshal(build)
	if err != nil {
		t.Fatal(err)
	}
	key := pipechainSubmissionKey(opts, plan, profile)
	plan.Plan.Owner.BuildID = build.ID
	if pipechainSubmissionKey(opts, plan, profile) != key || pipechainSubmissionKey(opts, plan, "different") == key {
		t.Fatal("unstable submission identity")
	}
	for _, tc := range []struct {
		name, first, want string
		fail              bool
	}{
		{"queued", string(encoded), "lookup", false}, {"missing", "null", "lookup trigger lookup", false},
		{"changed", "null", "lookup", true}, {"timeout", "null", "lookup trigger", true},
		{"foreign", "{}", "lookup", true}, {"lost", "null", "lookup trigger lookup", true}, {"lookup error", "", "lookup", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			reuseRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
				calls = append(calls, args[1])
				if len(calls) == 1 {
					if tc.first == "" {
						return nil, errors.New("lookup failed")
					}
					return []byte(tc.first), nil
				}
				if args[1] == "trigger" {
					line := strings.Join(args, " ")
					if !strings.Contains(line, "--idempotency-key "+key) || !strings.Contains(line, "--require-policy-sha256 "+build.PolicySHA256) ||
						!strings.Contains(line, "--require-repository-url "+opts.repository) ||
						!strings.Contains(line, "--require-provider "+opts.provider) {
						t.Fatal(line)
					}
					if tc.name == "timeout" {
						return nil, context.DeadlineExceeded
					}
				}
				if len(calls) == 3 && tc.name == "lost" {
					return []byte("null"), nil
				}
				return encoded, nil
			}
			cmd := &cobra.Command{}
			var out bytes.Buffer
			cmd.SetOut(&out)
			err := submitPipechain(context.Background(), cmd, opts, plan, profile, func() error {
				if tc.name == "changed" {
					return errors.New("stale checkout")
				}
				return nil
			})
			if (err != nil) != tc.fail || strings.Join(calls, " ") != tc.want || (tc.fail && out.Len() != 0) || (!tc.fail && !strings.Contains(out.String(), build.ID)) {
				t.Fatalf("calls=%v output=%s err=%v", calls, out.String(), err)
			}
		})
	}
}

func TestPipechainSubmitDryRunSkipsRemote(t *testing.T) {
	old, runner := dryRun, reuseRun
	t.Cleanup(func() { dryRun, reuseRun = old, runner })
	dryRun = true
	reuseRun = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("preview launched a child")
		return nil, nil
	}
	cmd := newPipechainSubmitCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"verify"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var preview map[string]string
	if json.Unmarshal(out.Bytes(), &preview) != nil || preview["action"] != "preview" || preview["profile"] != "verify" || preview["build_id"] != "" {
		t.Fatal(out.String())
	}
}
