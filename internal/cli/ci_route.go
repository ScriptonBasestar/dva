package cli

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func init() { registerCommands(ciCmd, outputJSONDoc, newCIRouteCommand()) }

func newCIRouteCommand() *cobra.Command {
	var route cirun.IntegrationRoute
	cmd := &cobra.Command{
		Use:   "route --head <commit> --base <commit>",
		Short: "Reuse a verified integration result or select local queue, remote or wait",
		Long:  "Check the clean root worktree and the pinned standard integrate profile. Record one required local queue request when capacity permits. A remote choice is advisory and requires all three observed capacity flags. No remote submission or merge takes place.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return errors.New("route cannot be combined with --dry-run")
			}
			if err := validateRouteFlags(cmd.Flags(), route); err != nil {
				return err
			}
			if err := requireLocalQueueOwner(); err != nil {
				return err
			}
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			route.Dir = dir
			store, err := requestStore()
			if err != nil {
				return err
			}
			decision, err := store.RouteIntegration(cmd.Context(), route)
			if err != nil {
				return err
			}
			return writeResult(cmd, decision)
		},
	}
	bindRouteFlags(cmd.Flags(), &route)
	return cmd
}

func bindRouteFlags(flags *pflag.FlagSet, route *cirun.IntegrationRoute) {
	flags.StringVar(&route.Head, "head", "", "Full candidate commit at HEAD")
	flags.StringVar(&route.Base, "base", "", "Full comparison commit, a strict ancestor of HEAD")
	flags.StringVar(&route.RequestID, "request-id", "", "Only recheck this existing local request, never submit or select another route")
	flags.StringVar(&route.PolicyPath, "policy", "", "Absolute host policy path (default DVA_RESOURCE_POLICY or ~/.config/dva/resource-policy.json)")
	flags.StringVar(&route.SchedulePath, "schedule", "", "Absolute schedule path (default DVA_CI_SCHEDULE)")
	flags.IntVar(&route.RemoteRunning, "remote-running", 0, "Observed running remote jobs")
	flags.IntVar(&route.RemotePending, "remote-pending", 0, "Observed pending remote jobs")
	flags.IntVar(&route.RemoteLimit, "remote-limit", 0, "Maximum total remote jobs, including pending")
}

func validateRouteFlags(flags *pflag.FlagSet, route cirun.IntegrationRoute) error {
	in := cirun.IntakeRequest{Head: route.Head, Base: route.Base, QueueIntent: cirun.QueueIntent{QueuePurpose: "required"}}
	if route.Base == "" || in.ValidatePinnedIntakeSyntax() != nil {
		return errors.New("route requires full --head and --base commits")
	}
	if flags.Changed("request-id") && !cirun.ValidRequestID(route.RequestID) {
		return errors.New("--request-id must be a valid queue request ID")
	}
	for _, name := range []string{"policy", "schedule"} {
		if flags.Changed(name) && flags.Lookup(name).Value.String() == "" {
			return errors.New("--" + name + " requires a path")
		}
	}
	if flags.Changed("remote-running") || flags.Changed("remote-pending") || flags.Changed("remote-limit") {
		if !flags.Changed("remote-running") || !flags.Changed("remote-pending") || route.RemoteLimit <= 0 || route.RemoteRunning < 0 || route.RemotePending < 0 {
			return errors.New("remote capacity requires nonnegative --remote-running and --remote-pending and positive --remote-limit")
		}
	}
	return nil
}

// The effect classifier owns a separate flag set. It must not mutate the
// live command or grant queue intake to duplicate or unrecognised flags.
func routeIntakeArgs(args []string) bool {
	flags := pflag.NewFlagSet("route", pflag.ContinueOnError)
	var route cirun.IntegrationRoute
	bindRouteFlags(flags, &route)
	flags.Bool("json", false, "JSON")
	seen := make(map[string]bool)
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if strings.HasPrefix(arg, "--") {
			name, _, _ := strings.Cut(arg, "=")
			if seen[name] {
				return false
			}
			seen[name] = true
		}
	}
	return flags.Parse(args) == nil && flags.NArg() == 0 && validateRouteFlags(flags, route) == nil
}
