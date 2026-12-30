---
id: TASK-674
title: "Prioritize overdue heavy work and explain optional retention"
type: feature
priority: P0
effort: L
exec-tier: strong
status: review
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
