package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	var keep string
	var running, refresh bool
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
			var ref string
			if refresh {
				if running {
					return fmt.Errorf("--refresh-target cannot be combined with --include-running")
				}
				ref, err = store.RefreshQueueTarget(cmd.Context(), ".", keep)
				if err != nil {
					return err
				}
			}
			n, err := store.Supersede(cmd.Context(), keep, running)
			if err != nil {
				return err
			}
			doc := map[string]any{"keep": keep, "interruptions_requested": n}
			text := fmt.Sprintf("kept %s, requested %d interruptions", keep, n)
			if refresh {
				doc["refreshed_target"] = ref
				text += ", checked " + ref
			}
			return printRequestDocument(cmd.OutOrStdout(), doc, text, 0)
		},
	}
	c.Flags().StringVar(&keep, "keep", "", "Pending optional request to keep")
	c.Flags().BoolVar(&running, "include-running", false, "Request cooperative interruption of unshared running ancestors")
	c.Flags().BoolVar(&refresh, "refresh-target", false, "Check origin and fast-forward the optional request's tracking ref in the current clone before replacement")
	if err := c.MarkFlagRequired("keep"); err != nil {
		panic(err)
	}
	ciQueueCmd.AddCommand(c)
}
