package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestPipechainReuseOnlyMatchingVerifiedResult(t *testing.T) {
	dir := t.TempDir()
	project := "11111111-1111-4111-8111-111111111111"
	buildID := "22222222-2222-4222-8222-222222222222"
	var plan reusePlan
	plan.Scope = "commit"
	plan.Plan.Owner.BuildID = buildID
	plan.Plan.Required = map[string]string{"lint": strings.Repeat("d", 64)}
	plan.Plan.Inputs.Source = strings.Repeat("a", 40)
	plan.Plan.Inputs.Target = strings.Repeat("b", 40)
	plan.Plan.Inputs.PolicyDigest = strings.Repeat("c", 64)
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"plan": data, "key": []byte("key"), "envelope": []byte("envelope")} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	o := reuseOptions{project: project, branch: "feature", refType: "branch", pipechain: "/trusted/pipechain", verifier: "/trusted/verifier", plan: filepath.Join(dir, "plan"), publicKey: filepath.Join(dir, "key"), envelope: filepath.Join(dir, "envelope"), timeout: time.Second}
	build := reuseBuild{ID: buildID, ProjectID: project, Branch: o.branch, CommitSHA: plan.Plan.Inputs.Source, TargetSHA: plan.Plan.Inputs.Target, CheckScope: plan.Scope, PolicySHA256: "sha256:" + plan.Plan.Inputs.PolicyDigest, InputEvidenceVersion: 1, Status: "success"}
	previous := reuseRun
	t.Cleanup(func() { reuseRun = previous })
	run := func(buildResponses []string, verifyErr error) error {
		var output bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(&output)
		calls := 0
		reuseRun = func(_ context.Context, binary string, args ...string) ([]byte, error) {
			if binary == o.verifier {
				if verifyErr != nil {
					return nil, verifyErr
				}
				return json.Marshal(map[string]any{"Owner": plan.Plan.Owner, "Inputs": plan.Plan.Inputs,
					"Results": []map[string]string{{"ID": "lint", "Verdict": "PASS", "InvocationDigest": plan.Plan.Required["lint"]}}})
			}
			if calls >= len(buildResponses) {
				t.Fatal("unexpected lookup")
			}
			s := buildResponses[calls]
			calls++
			return []byte(s), nil
		}
		err := runPipechainReuse(cmd, o)
		if err == nil && !strings.Contains(output.String(), `"status":"reused"`) {
			t.Fatal(output.String())
		}
		return err
	}
	response := func(b reuseBuild) string { x, _ := json.Marshal(b); return string(x) }
	good := response(build)
	if err := run([]string{good, good}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "envelope")); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"null"}, nil); !errors.Is(err, errPipechainMissing) {
		t.Fatalf("missing build with no envelope: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "envelope"), []byte("envelope"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"null"}, nil); err == nil {
		t.Fatal("accepted missing build")
	}
	pending := build
	pending.Status = "running"
	if err := run([]string{response(pending)}, nil); err == nil {
		t.Fatal("accepted running build")
	}
	wrong := build
	wrong.TargetSHA = strings.Repeat("d", 40)
	if err := run([]string{response(wrong)}, nil); err == nil {
		t.Fatal("accepted different target")
	}
	if err := run([]string{good}, errors.New("bad signature")); err == nil {
		t.Fatal("accepted verifier failure")
	}
	if err := run([]string{good, response(pending)}, nil); err == nil {
		t.Fatal("accepted changing build")
	}
}

func TestPipechainReuseUsesPinnedPlanBytes(t *testing.T) {
	dir := t.TempDir()
	var plan reusePlan
	plan.Scope = "commit"
	plan.Plan.Owner.BuildID = "22222222-2222-4222-8222-222222222222"
	plan.Plan.Inputs.Source = strings.Repeat("a", 40)
	plan.Plan.Inputs.Target = strings.Repeat("b", 40)
	plan.Plan.Inputs.PolicyDigest = strings.Repeat("c", 64)
	pinned, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.Plan.Inputs.Source = strings.Repeat("d", 40)
	changed, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan"), changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	old := reuseRun
	t.Cleanup(func() { reuseRun = old })
	reuseRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		for i, arg := range args {
			if arg == "--commit-sha" && i+1 < len(args) && args[i+1] == strings.Repeat("a", 40) {
				return []byte("null"), nil
			}
		}
		return nil, errors.New("lookup did not use pinned source")
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	o := reuseOptions{project: "11111111-1111-4111-8111-111111111111", branch: "feature", refType: "branch", pipechain: "/trusted/pipechain", verifier: "/trusted/verifier", plan: filepath.Join(dir, "plan"), publicKey: filepath.Join(dir, "key"), envelope: filepath.Join(dir, "envelope"), timeout: time.Second}
	if err := runPipechainReuseWithPlan(cmd, o, pinned); !errors.Is(err, errPipechainMissing) {
		t.Fatalf("pinned lookup: %v", err)
	}
}
