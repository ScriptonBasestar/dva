---
id: TASK-683
title: "Report heavy queue stalls and preview integrated optional checks"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

[Queue progress](../../docs/ci-queue-projection.md) and integrated optional coverage.

## Completion Criteria

- [x] Preserve host and deadline checks across batch refusals. | verify: human — inspect TestHeavyPressureBatchKeepsWindowChecks
- [x] Verify independent bases and preview integrated candidates without submission. | verify: human — inspect TestIntegratedIndependentBases and TestIntegratedBatchPreviewDoesNotSubmit
- [x] Separate cancellations and heavy progress. | verify: human — inspect TestHeavyStallSeparatesSuperseded
