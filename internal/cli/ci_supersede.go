package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	var keep string
	var running, refresh bool
	c := &cobra.Command{
		Use: "supersede --keep REQUEST_ID [--include-running]", Short: "Replace optional ancestors or explicitly link verified legacy replays", Args: cobra.NoArgs,
		Long: "Keep a pending request. Without --include-running, link matching legacy required or optional replays in the same scope, including verified inconclusive retries. Otherwise optional ancestor rules apply. --include-running only requests cooperative interruption for eligible optional work. Explicit pins stay protected. Verify old IDs with queue result.",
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
	c.Flags().StringVar(&keep, "keep", "", "Pending successor request to keep")
	c.Flags().BoolVar(&running, "include-running", false, "Request cooperative interruption of unshared running ancestors")
	c.Flags().BoolVar(&refresh, "refresh-target", false, "Check origin and fast-forward the optional request's tracking ref in the current clone before replacement")
	if err := c.MarkFlagRequired("keep"); err != nil {
		panic(err)
	}
	registerCommands(ciQueueCmd, outputJSONDoc, c)
}
