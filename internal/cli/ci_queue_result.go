package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func queueResultCommand() *cobra.Command {
	return &cobra.Command{
		Use: "result <request-id>", Short: "Verify the terminal receipt for one queued request", Args: cobra.ExactArgs(1),
		Long: "Read one verified pass or fail result. Exit 0 for a verified outcome, 2 for an unknown request or unavailable proof, 5 for a store error. Compare binding with show --with-binding --json.",
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueResult(cmd, args[0]) },
	}
}

func runQueueResult(cmd *cobra.Command, id string) error {
	var result cirun.QueueResult
	store, err := requestStore()
	if err == nil {
		result, err = store.Result(id)
	}
	if err == nil {
		text := fmt.Sprintf("request %s: %s attempt %d (%s)", id, result.Outcome, result.Attempt, result.AttemptID)
		return printRequestDocument(cmd.OutOrStdout(), result, text, 0)
	}
	// Store errors can include private paths. Never print the wrapped error.
	code, reason := 5, "store_error"
	switch {
	case errors.Is(err, cirun.ErrUnknownRequest):
		code, reason = 2, "unknown_request"
	case errors.Is(err, cirun.ErrResultUnavailable):
		code, reason = 2, "result_unavailable"
	}
	return printRequestDocument(cmd.OutOrStdout(), map[string]any{"exit_code": code, "reason": reason}, reason, code)
}
