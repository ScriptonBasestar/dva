package cli

import (
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/spf13/cobra"
)

func init() {
	var executor, base, subproject string
	cmd := &cobra.Command{Use: "worker PROFILE", Short: "Pull one matching remote verification into the local queue for drain", Long: "Pull one verification for --executor matching this clean checkout, PROFILE, --base and --subproject. Requires DVA_CI_FEDERATION_FILE. The local queue drain verifies the inputs and claims execution. An idle reply means no matching request is pending.", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireLocalQueueOwner(); err != nil {
			return err
		}
		root, err := os.Getwd()
		if err != nil {
			return err
		}
		result, err := cirun.PullVerification(cmd.Context(), root, executor, args[0], base, subproject)
		if err != nil {
			return err
		}
		if result == nil {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), `{"state":"idle"}`)
			return err
		}
		fields := requestFieldsFor(*result)
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, result.ExitCode}, requestLine(fields), result.ExitCode)
	}}
	cmd.Flags().StringVar(&executor, "executor", "", "Authenticated worker name")
	cmd.Flags().StringVar(&base, "base", "", "Allowed comparison commit")
	cmd.Flags().StringVar(&subproject, "subproject", "", "Allowed subproject")
	registerCommands(ciCmd, outputJSONDoc, cmd)
}
