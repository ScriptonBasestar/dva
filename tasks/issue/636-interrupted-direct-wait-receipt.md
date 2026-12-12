---
id: ISSUE-636
title: "Interrupted direct admission can leave a waiting receipt past its deadline"
type: bug
priority: P1
origin-key: "dva:direct-wait:abandoned-receipt"
status: todo
severity: medium
discovered-in: "split-ci-budgets: supervised dva ci dev before installation"
discovered-at: 2026-12-12
created: 2026-12-12
---

## Summary

DVA 0.5.3 managed dev on macOS waited under memory and swap pressure. The supervising command exited with context deadline exceeded. More than seven minutes after the 20:25:43 KST start on 2026-12-12, dva ci status --json still showed cb2fc4d3e4e2915b9c7855b8a712b554 as waiting with no finish time, despite the five-minute total limit. An operator cannot distinguish this receipt from an active waiter. Detect abandoned pre-admission receipts without marking live waiters stale. Observed once, termination mechanism unconfirmed.

## Reproduction

1. Observe a supervised managed direct dev request waiting for device pressure to clear.
2. After the supervisor exits at its external deadline, inspect the receipt after the profile deadline.
3. Compare with an uninterrupted waiter. Independent reproduction is pending.

## Expected vs Actual

- Expected: A terminated request is distinguishable from a live waiter.
- Actual: Both the receipt and its admission outcome still said waiting.
