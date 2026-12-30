package cli

import (
	"errors"
	"flag"
	"os"

	"github.com/ScriptonBasestar/dva/internal/cientrymonitor"
	"github.com/spf13/cobra"
)

var configMonitorCmd = &cobra.Command{
	Use:   "monitor",
	Short: "Collect a redacted CI entrypoint observation",
	Long: "Inspect a clean checkout with --repo, --device and --checkout. " +
		"Pass --previous FILE (or - for stdin) to reconcile prior findings and --events FILE for local guard counts. " +
		"An incomplete observation emits JSON and exits with status 1.",
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		err = cientrymonitor.Run(args, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), executable)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	},
}

func init() {
	registerCommands(configCmd, outputProtocol, configMonitorCmd)
}
