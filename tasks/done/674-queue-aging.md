---
id: TASK-674
title: "Prioritize overdue heavy work and explain optional retention"
type: feature
priority: P0
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
created: 2026-12-30
---

## Summary

Prioritize overdue work under existing device gates and account for optional backlog.

## Completion Criteria

- [x] Preserve the oldest heavy turn and idle safeguards. | verify: human — inspect TestOverdueIdleAndTurn
- [x] Require both pinned profiles to opt into independent bases and preserve successor links. | verify: human — inspect TestIndependentOptionalIntake
- [x] Report optional retention counts and inherited ages. | verify: human — compare TestOptionalRetentionAndBase with the summary fields

## Verification

See [queue aging](../../docs/ci-queue-aging.md). The hosted suite runs the queue regressions.

## Review Attempts

1. 2027-01-01: PASS. `TestOverdueIdleAndTurn`, `TestIndependentOptionalIntake` and
   `TestOptionalRetentionAndBase` (queue_aging_test.go). Inherited ages are asserted in uncited
   queue_pressure_test.go:8, and the summary uses that function.
