package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	var keep string
	var running bool
	c := &cobra.Command{
		Use: "supersede --keep REQUEST_ID [--include-running]", Short: "Replace eligible older optional ancestors, optionally requesting cooperative interruption", Args: cobra.NoArgs,
		Long: "Keep the named pending optional request. Replace only unshared older ancestors in the same verification scope. With --include-running, ask the owning drain to interrupt eligible runs and wait for their cleanup before recording cancellation. Protected checks remain intact.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dryRun {
				return fmt.Errorf("supersede does not support dry-run; inspect queue list --review first")
			}
			store, err := requestStore()
			if err != nil {
				return err
			}
			n, err := store.Supersede(cmd.Context(), keep, running)
			if err != nil {
				return err
			}
			return printRequestDocument(cmd.OutOrStdout(), map[string]any{"keep": keep, "interruptions_requested": n}, fmt.Sprintf("kept %s, requested %d interruptions", keep, n), 0)
		},
	}
	c.Flags().StringVar(&keep, "keep", "", "Pending optional request to keep")
	c.Flags().BoolVar(&running, "include-running", false, "Request cooperative interruption of unshared running ancestors")
	if err := c.MarkFlagRequired("keep"); err != nil {
		panic(err)
	}
	ciQueueCmd.AddCommand(c)
}
