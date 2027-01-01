package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	registerCommands(ciQueueCmd, outputJSONDoc, &cobra.Command{
		Use: "shadow", Short: "Compare retained queue waits with a read-only resource-cost replay",
		Long: "Replay local single-attempt results at observed claim times. No work is submitted or executed. Use --json for per-request waits and cost estimates. These projections are not CI evidence.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runQueueShadow(cmd) },
	})
}

func runQueueShadow(cmd *cobra.Command) error {
	store, err := requestStore()
	if err == nil {
		doc, e := store.QueueShadow(queueLookupContext(cmd))
		if e == nil {
			line := fmt.Sprintf("shadow only: %d compared, %d excluded (%d unverified receipts); %d slots, %d points", len(doc.Rows), doc.Excluded, doc.Missing, doc.Slots, doc.Budget)
			if len(doc.Rows) > 0 {
				line += fmt.Sprintf("\nwait actual -> shadow: mean %.1fs -> %.1fs, p95 %.1fs -> %.1fs; %d earlier, %d later", doc.ActualMean/1000, doc.ShadowMean/1000, float64(doc.ActualP95)/1000, float64(doc.ShadowP95)/1000, doc.Earlier, doc.Later)
			}
			return printRequestDocument(cmd.OutOrStdout(), doc, line, 0)
		}
		err = e
	}
	fields := storeErrorFields(err)
	return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
}
