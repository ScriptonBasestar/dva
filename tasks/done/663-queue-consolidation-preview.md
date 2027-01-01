---
id: TASK-663
title: "Preview and reconcile retained queue requests"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["662-queue-heavy-limits.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 4 of 6. Preview existing records with protection reasons, before and after counts and estimated executions saved. Recheck under lock before replacing eligible ancestors.

## Completion Criteria

- [x] Preview existing records with protection reasons, before and after counts and estimated executions saved. Recheck under lock before replacing eligible ancestors. | verify: human — inspect regression cases and CLI output
- [x] Model 155 pending including 13 from one repository. Preserve required, claimed and shared records and successor lookup. Repeated reconciliation is idempotent. | verify: human — check acceptance scenarios against the queue contract

## Verification

8726f020. TestConsolidationPreviewAndIntake covers a read-only preview and repeat resolution. TestPressureAllowsNonGrowingReplacement models 155 pending including 13 from one repository. Host policy blocked live preview.

## Review Attempts

1. 2027-01-01: PASS. `TestConsolidationPreviewAndIntake` and
   `TestPressureAllowsNonGrowingReplacement` (queue_capacity_test.go) cover counts, saved runs,
   read-only preview, repeat runs and the 155/13 model. Correction to my first report: retained
   reasons in the preview are asserted, in uncited queue_target_refresh_test.go:19 and
   queue_integration_ref_test.go:82. The CLI text rendering is not asserted.
