package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

type ciEventBudget struct {
	SupervisedWaitMS      int64             `json:"supervised_wait_ms,omitempty"`
	SupervisedAdmissionV2 bool              `json:"supervised_admission_v2,omitempty"`
	BudgetScope           string            `json:"budget_scope"`
	Event                 string            `json:"event"`
	Profile               string            `json:"profile"`
	Timeout               string            `json:"timeout"`
	WarnAfter             string            `json:"warn_after"`
	WaitTimeout           string            `json:"wait_timeout"`
	TimeoutMS             int64             `json:"timeout_ms"`
	WarnAfterMS           int64             `json:"warn_after_ms"`
	WaitTimeoutMS         int64             `json:"wait_timeout_ms"`
	Sources               map[string]string `json:"budget_sources"`
}

func supportsSupervisedAdmission(opts cirun.Options) bool {
	return !opts.Profile.QueueOnly && os.Getenv(cirun.FederationEnv) == "" &&
		!cirun.UseReceiptStore(opts) && cirun.ManagedDirect(opts)
}

func budgetEvent(name string) bool {
	switch name {
	case "quick", "static", "affected", "dev", "commit", "push", "merge", "integrate", "full", "release":
		return true
	}
	return false
}

func printEventBudget(cmd *cobra.Command, args []string) error {
	event, err := cmd.Flags().GetString("budget")
	if err != nil || !budgetEvent(event) {
		return fmt.Errorf("unknown CI budget event %q", event)
	}
	if len(args) > 0 || dryRun {
		return fmt.Errorf("--budget requires a single event without execution options")
	}
	cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && f.Name != "budget" {
			err = fmt.Errorf("--budget cannot be combined with --%s", f.Name)
		}
	})
	if err != nil {
		return err
	}
	var profile config.CIProfile
	var supervised bool
	name := event
	scope := "profile"
	if event == "merge" {
		scope = "publication"
		profile, err = config.MergeBudget()
	} else {
		c, loadErr := loadConfig(config.ForCI())
		if loadErr != nil {
			return loadErr
		}
		name = c.CIProfileName(event)
		profile, err = c.ResolveCIProfile(name)
		if err == nil && event == "push" && jsonOutput {
			owned := newOwnedConfigEnvironment(c)
			supervised = envIncompleteError(owned.report) == nil && supportsSupervisedAdmission(cirun.Options{
				ProfileName: name, Entrypoint: name, Scope: "full", Profile: profile, Contract: c.CI.Contract, Env: owned.env.EnvSlice(),
			})
		}
	}
	if err != nil {
		return err
	}
	// Profiles have already passed duration validation. Keep admission separate
	// from execution so callers need not reconstruct the policy from YAML.
	limit, _ := time.ParseDuration(profile.Timeout)
	warn, _ := time.ParseDuration(profile.WarnAfter)
	var wait, supervisedWait time.Duration
	if supervised {
		supervisedWait, _ = time.ParseDuration(cirun.DirectPlan(name, profile).Wait)
	}
	// Keep the v1 declared wait unchanged for older supervisors.
	if profile.Admission != nil {
		wait, _ = time.ParseDuration(profile.Admission.WaitTimeout)
	}
	if limit < time.Millisecond {
		return fmt.Errorf("CI budget timeout must be at least 1ms")
	}
	return output.PrintJSON(ciEventBudget{SupervisedWaitMS: supervisedWait.Milliseconds(), SupervisedAdmissionV2: supervised, BudgetScope: scope, Event: event, Profile: name, Timeout: profile.Timeout, WarnAfter: profile.WarnAfter,
		WaitTimeout: wait.String(), TimeoutMS: limit.Milliseconds(), WarnAfterMS: warn.Milliseconds(), WaitTimeoutMS: wait.Milliseconds(), Sources: profile.BudgetSources})
}
