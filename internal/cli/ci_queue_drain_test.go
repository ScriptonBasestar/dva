package cli

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// No queue subcommand waits for a request
// ID (dva TASK-639 «둘째 기다림 명령이 없다»).
func TestQueueSubcommandsWithoutAWait(t *testing.T) {
	var names []string
	for _, c := range ciQueueCmd.Commands() {
		names = append(names, c.Name())
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"cancel", "classify", "clear", "drain", "explain", "list", "prune", "result", "shadow", "show", "summary", "supersede", "window"}) {
		t.Fatalf("dva ci queue subcommands = %v", names)
	}
	drain, _, err := ciCmd.Find([]string{"queue", "drain"})
	if err != nil || drain.Name() != "drain" {
		t.Fatalf("dva ci queue drain not registered: %v", err)
	}
	for _, name := range []string{"schedule", "policy", "yield-at", "fit-before-yield"} {
		if drain.Flags().Lookup(name) == nil {
			t.Errorf("--%s missing", name)
		}
	}
}

// The drain prints its document and exits with the document's code; the
// flags and --dry-run reach cirun.
func TestQueueDrainPrintsTheDocumentWithItsExit(t *testing.T) {
	oldDrain, oldDry, oldJSON, oldSchedule, oldPolicy := queueDrain, dryRun, jsonOutput, queueDrainSchedule, queueDrainPolicy
	t.Cleanup(func() {
		queueDrain, dryRun, jsonOutput, queueDrainSchedule, queueDrainPolicy = oldDrain, oldDry, oldJSON, oldSchedule, oldPolicy
	})
	t.Setenv("DVA_RESOURCE_POLICY", "")
	for _, tc := range []struct {
		state string
		code  int
	}{
		{cirun.DrainIdle, 0},
		{cirun.DrainWorktreeRetained, 3},
		{cirun.DrainSignaled, 4},
		{cirun.DrainConfigError, 2},
		{cirun.DrainStoreError, 5},
	} {
		var got cirun.DrainOptions
		queueDrain = func(_ context.Context, opts cirun.DrainOptions) cirun.DrainDocument {
			got = opts
			return cirun.DrainDocument{State: tc.state, DryRun: opts.DryRun, ExitCode: cirun.DrainStateExit(tc.state)}
		}
		dryRun, jsonOutput, queueDrainSchedule, queueDrainPolicy = true, false, "/etc/dva/ci-schedule.json", "/etc/dva/policy.json"
		cmd := &cobra.Command{}
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetContext(context.Background())
		err := runQueueDrain(cmd)
		if tc.code == 0 {
			if err != nil {
				t.Fatalf("%s: error %v", tc.state, err)
			}
		} else if exit, ok := errors.AsType[*requestExit](err); !ok || exit.code != tc.code {
			t.Fatalf("%s: error %v, want exit %d", tc.state, err, tc.code)
		}
		if !strings.HasPrefix(out.String(), "drain "+tc.state) || !strings.Contains(out.String(), "dry-run") {
			t.Fatalf("%s: output %q", tc.state, out.String())
		}
		if !got.DryRun || got.SchedulePath != queueDrainSchedule || got.PolicyPath != queueDrainPolicy || got.PolicyError != nil {
			t.Fatalf("%s: options %+v", tc.state, got)
		}
	}
}

// An unresolvable policy path (no --policy, DVA_RESOURCE_POLICY empty) reaches the drain as its error, which the
// drain turns into a config_error document.
func TestQueueDrainPassesThePolicyError(t *testing.T) {
	oldDrain, oldPolicy := queueDrain, queueDrainPolicy
	t.Cleanup(func() { queueDrain, queueDrainPolicy = oldDrain, oldPolicy })
	t.Setenv("DVA_RESOURCE_POLICY", "")
	queueDrainPolicy = ""
	var got cirun.DrainOptions
	queueDrain = func(_ context.Context, opts cirun.DrainOptions) cirun.DrainDocument {
		got = opts
		return cirun.DrainDocument{State: cirun.DrainConfigError, ExitCode: 2}
	}
	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetContext(context.Background())
	_ = runQueueDrain(cmd)
	if got.PolicyError == nil {
		t.Fatalf("options %+v, want the policy path error", got)
	}
}

func TestDrainFitRequiresYield(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().Bool("fit-before-yield", false, "")
	if err := cmd.Flags().Set("fit-before-yield", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runQueueDrain(cmd); err == nil || !strings.Contains(err.Error(), "requires --yield-at") {
		t.Fatalf("validation: %v", err)
	}
}
