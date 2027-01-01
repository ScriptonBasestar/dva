---
id: TASK-679
title: "Prove coverage across integrated CI profiles"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Step 1 of 4. Compare resolved checks, exact inputs and Git history without relying on profile names.

## Completion Criteria

- [x] Compare resolved checks, exact inputs and Git history without relying on profile names. | verify: human — inspect integration tests and queue evidence

## Verification

TestCoverageRejectsDifferentInputs.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. The tests support
   the criterion, but its `verify` text also asks for queue evidence and none is recorded.
