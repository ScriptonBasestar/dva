package cli

import (
	"errors"
	"flag"
	"os"

	"github.com/ScriptonBasestar/dva/internal/cientrymonitor"
	"github.com/spf13/cobra"
)

var configMonitorCmd = &cobra.Command{
	Use:                "monitor",
	Short:              "Collect a redacted CI entrypoint observation",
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
	configCmd.AddCommand(configMonitorCmd)
}
