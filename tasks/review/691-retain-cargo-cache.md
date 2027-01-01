---
id: TASK-691
title: "Retain isolated Cargo build cache for queue retries"
type: feature
priority: P1
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Keep Cargo build artifacts isolated to the interrupted request while the drain replaces its worktree.

## Completion Criteria

- [x] Check cache isolation and retention across checkout cleanup | verify: human — inspect regression evidence and queue receipts

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. No test runs the
   sequence of parking a slot, removing its worktree and restoring the slot.
