---
id: TASK-680
title: "Consolidate covered candidates during admission and drain"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["679-integrated-check-coverage.md"]
created: 2026-12-30
---

## Summary

Step 2 of 4. Admit net-neutral replacements under pressure and recheck after integration without discarding independent obligations.

## Completion Criteria

- [x] Admit net-neutral replacements under pressure and recheck after integration without discarding independent obligations. | verify: human — inspect integration tests and queue evidence

## Verification

TestIntegratedCoverageAdmission and TestIntegratedCoverageRecheck.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. The tests support
   the criterion, but its `verify` text also asks for queue evidence and none is recorded.
