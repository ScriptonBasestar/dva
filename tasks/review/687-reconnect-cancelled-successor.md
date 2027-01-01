---
id: TASK-687
title: "Find integrated checks after an intermediate cancellation"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: []
created: 2026-12-30
---

## Summary

Resolve an interrupted supersession chain against the latest qualifying integrated check, including user-pinned runs. Preserve the original cancellation and never submit work during lookup.

## Completion Criteria

- [x] Require matching pinned scope, environment, integration history and complete receipt evidence. | verify: human — inspect resolution logic and immutable queue records

## Verification

Inspect queue result, show and explain.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. No reconnection
   test varies the environment files, and no queue-record inspection is recorded.
