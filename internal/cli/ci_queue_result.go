package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

func resolutionText(r *cirun.QueueResolution) string {
	if r == nil {
		return ""
	}
	text := fmt.Sprintf("request %s: %s via replacement %s (head %s, satisfied %t)", r.RequestID, r.EffectiveResult, r.ResolvedRequestID, r.ResolvedHead, r.Satisfied)
	text += fmt.Sprintf("\noriginal state %s\nreplacement chain %s", r.State, strings.Join(r.Chain, " -> "))
	if r.ReconnectedFrom != "" {
		text += "\nreconnected from " + r.ReconnectedFrom
	}
	if e := r.Evidence; e != nil {
		text += fmt.Sprintf("\nevidence request %s: %s attempt %d (%s)", e.RequestID, e.Outcome, e.Attempt, e.AttemptID)
	}
	return text
}

func queueResultCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use: "result <request-id>", Short: "Verify the terminal receipt for one queued request", Args: cobra.ExactArgs(1),
		Long: "Read a verified outcome or follow an optional supersession chain (version 4). --standard and --diagnostics require direct evidence. Exit 0 for a verified outcome (with --require-standard-pass, only for a matching full standard success), 2 for an unknown request or unavailable proof, 5 for a store error. Compare binding with show --with-binding --json.",
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueResult(cmd, args[0]) },
	}
	cmd.Flags().Bool("diagnostics", false, "Include unverified and other failed step counts plus available JUnit diagnostics (version 2)")
	cmd.Flags().Bool("standard", false, "Include available bound standard CI evidence (version 3)")
	cmd.Flags().String("require-standard-pass", "", "Require a current full standard PASS for the exact binding from queue show --with-binding (version 3, exit 2 if unmet)")
	cmd.MarkFlagsMutuallyExclusive("diagnostics", "standard", "require-standard-pass")
	return cmd
}

func runQueueResult(cmd *cobra.Command, id string) error {
	var result cirun.QueueResult
	var detail cirun.QueueDiagnostics
	var standard cirun.QueueStandardResult
	diagnostics, err := cmd.Flags().GetBool("diagnostics")
	if err != nil {
		return err
	}
	withStandard, err := cmd.Flags().GetBool("standard")
	if err != nil {
		return err
	}
	gate := cmd.Flags().Changed("require-standard-pass")
	binding, err := cmd.Flags().GetString("require-standard-pass")
	if err != nil {
		return err
	}
	if gate {
		withStandard = true
	}
	if diagnostics && withStandard {
		return fmt.Errorf("--diagnostics and --standard cannot be combined")
	}
	store, err := requestStore()
	if err == nil && diagnostics {
		detail, err = store.ResultDiagnostics(id)
		result = detail.QueueResult
	} else if err == nil && withStandard {
		standard, err = store.ResultStandard(id)
		result = standard.QueueResult
	} else if err == nil {
		result, err = store.Result(id)
		if err == nil && result.Outcome == "failed" {
			if resolved := store.ResolveSuccessor(queueLookupContext(cmd), id); resolved != nil {
				code := 2
				if resolved.Evidence != nil {
					code = 0
				}
				return printRequestDocument(cmd.OutOrStdout(), resolved, resolutionText(resolved), code)
			}
		}
	}
	if err == nil && gate {
		proof := standard.Standard
		if result.Binding != binding || result.Outcome != "succeeded" || proof == nil ||
			proof.ContractRevision != config.StandardCIContractRevision || proof.Scope != "full" || !proof.Satisfied {
			const reason = "standard_pass_required"
			return printRequestDocument(cmd.OutOrStdout(), map[string]any{"exit_code": 2, "reason": reason}, reason, 2)
		}
	}
	if err == nil {
		text := fmt.Sprintf("request %s: %s attempt %d (%s)", id, result.Outcome, result.Attempt, result.AttemptID)
		if diagnostics {
			text += fmt.Sprintf(" unverified_steps=%d other_failed_steps=%d", detail.UnverifiedSteps, detail.OtherFailedSteps)
			if j := detail.JUnit; j != nil {
				text += " junit=" + j.Status
				if c := j.Totals; c != nil {
					text += fmt.Sprintf(" tests=%d failures=%d errors=%d skipped=%d", c.Tests, c.Failures, c.Errors, c.Skipped)
				}
			}
			return printRequestDocument(cmd.OutOrStdout(), detail, text, 0)
		}
		if withStandard {
			return printRequestDocument(cmd.OutOrStdout(), standard, text, 0)
		}
		return printRequestDocument(cmd.OutOrStdout(), result, text, 0)
	}
	if errors.Is(err, cirun.ErrResultUnavailable) && !diagnostics && !withStandard {
		if resolved := store.ResolveSuccessor(queueLookupContext(cmd), id); resolved != nil {
			code := 2
			if resolved.Evidence != nil {
				code = 0
			}
			return printRequestDocument(cmd.OutOrStdout(), resolved, resolutionText(resolved), code)
		}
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
