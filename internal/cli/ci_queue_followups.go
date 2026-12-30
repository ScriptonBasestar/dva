package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

type queueFollowupDocument struct {
	SchemaVersion int                   `json:"schema_version"`
	Requests      []cirun.QueueFollowup `json:"requests"`
}

func runQueueFollowups(cmd *cobra.Command) error {
	if !jsonOutput || llmOutput {
		return fmt.Errorf("--followups requires full JSON output")
	}
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("cannot locate current repository")
	}
	store, err := requestStore()
	if err == nil {
		var rows []cirun.QueueFollowup
		rows, err = store.Followups(queueLookupContext(cmd), root)
		if err == nil {
			return output.PrintJSON(queueFollowupDocument{SchemaVersion: 1, Requests: rows})
		}
	}
	// A store error can contain paths belonging to another repository.
	return printRequestDocument(cmd.OutOrStdout(), requestDocument{
		requestFields: requestFields{State: cirun.RequestError, Reason: cirun.ReasonStoreError},
		ExitCode:      5,
	}, "queue followups unavailable", 5)
}
