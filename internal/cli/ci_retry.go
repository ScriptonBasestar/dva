package cli

import (
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/ciretry"
	"github.com/spf13/cobra"
)

var retryMeasurementID = regexp.MustCompile("^[0-9a-f]{32}$")

func init() {
	registerCommands(ciCmd, outputStream, &cobra.Command{
		Use:   "retry-failed <measurement-id>",
		Short: "Retry recorded Go test failures for a fixed candidate",
		Long:  "Use the measurement ID printed by ci-metrics. This focused diagnostic requires private failure evidence from the original check. Its result does not satisfy a CI profile.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().NFlag() != 0 || cmd.InheritedFlags().NFlag() != 0 || !retryMeasurementID.MatchString(args[0]) {
				return errors.New("retry-failed requires one lowercase 32-digit hexadecimal measurement ID and no flags")
			}
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			ctx, cancel := lifecycleSignalContext(cmd)
			defer cancel()
			result, err := ciretry.Run(ctx, args[0], root, cmd.OutOrStdout(), cmd.ErrOrStderr())
			if result.Status != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "focused retry status=%s reused=%t elapsed=%s\n", result.Status, result.Reused, result.Elapsed)
			}
			return err
		},
	})
}
