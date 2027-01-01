---
id: TASK-690
title: "Resume verified steps after queue interruption"
type: feature
priority: P1
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Reuse completed steps by default within a verified local retry. Preserve provenance and rerun when evidence is missing.

## Completion Criteria

- [x] Verify same-request success, reject changed inputs and fresh execution | verify: human — inspect regression evidence and queue receipts

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. The tests support
   the criterion, but its `verify` text also asks for queue receipts and none is recorded.
   `TestRetryCompletedLeaves` is the covering test.
