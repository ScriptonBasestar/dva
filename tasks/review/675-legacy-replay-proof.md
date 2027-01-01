---
id: TASK-675
title: "Prove exact replay of legacy queue candidates"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Step 1 of 3. Check committed profiles, input scope, exact Git deltas and retried receipts before linking legacy pending work.

## Completion Criteria

- [x] Check committed profiles, input scope, exact Git deltas and retried receipts before linking legacy pending work. | verify: human — inspect replay tests and queue evidence

## Verification

TestLegacyReplayScope and TestLegacyReplayRetries.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. The tests support
   the criterion, but its `verify` text also asks for queue evidence and none is recorded.
