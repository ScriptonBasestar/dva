---
id: TASK-683
title: "Report heavy queue stalls and preview integrated optional checks"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
created: 2026-12-30
---

## Summary

[Queue progress](../../docs/ci-queue-projection.md) and integrated optional coverage.

## Completion Criteria

- [x] Preserve host and deadline checks across batch refusals. | verify: human — inspect TestHeavyPressureBatchKeepsWindowChecks
- [x] Verify independent bases and preview integrated candidates without submission. | verify: human — inspect TestIntegratedIndependentBases and TestIntegratedBatchPreviewDoesNotSubmit
- [x] Separate cancellations and heavy progress. | verify: human — inspect TestHeavyStallSeparatesSuperseded

## Review Attempts

1. 2027-01-01: PASS. The four named tests exist and assert their criteria:
   drain_unix_test.go:655, queue_coverage_test.go (two) and
   internal/cli/ci_queue_flow_test.go:64.
