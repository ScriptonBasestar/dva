package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

type ciEventBudget struct {
	BudgetScope   string            `json:"budget_scope"`
	Event         string            `json:"event"`
	Profile       string            `json:"profile"`
	Timeout       string            `json:"timeout"`
	WarnAfter     string            `json:"warn_after"`
	WaitTimeout   string            `json:"wait_timeout"`
	TimeoutMS     int64             `json:"timeout_ms"`
	WarnAfterMS   int64             `json:"warn_after_ms"`
	WaitTimeoutMS int64             `json:"wait_timeout_ms"`
	Sources       map[string]string `json:"budget_sources"`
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
	}
	if err != nil {
		return err
	}
	// Profiles have already passed duration validation. Keep admission separate
	// from execution so callers need not reconstruct the policy from YAML.
	limit, _ := time.ParseDuration(profile.Timeout)
	warn, _ := time.ParseDuration(profile.WarnAfter)
	var wait time.Duration
	if profile.Admission != nil {
		wait, _ = time.ParseDuration(profile.Admission.WaitTimeout)
	}
	if limit < time.Millisecond {
		return fmt.Errorf("CI budget timeout must be at least 1ms")
	}
	return output.PrintJSON(ciEventBudget{BudgetScope: scope, Event: event, Profile: name, Timeout: profile.Timeout, WarnAfter: profile.WarnAfter,
		WaitTimeout: wait.String(), TimeoutMS: limit.Milliseconds(), WarnAfterMS: warn.Milliseconds(), WaitTimeoutMS: wait.Milliseconds(), Sources: profile.BudgetSources})
}
