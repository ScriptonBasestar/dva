---
id: TASK-681
title: "Verify covered results through original request IDs"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["680-integrated-queue-recheck.md"]
created: 2026-12-30
---

## Summary

Step 3 of 4. Revalidate coverage links and reject missing, partial, skipped or unrelated successor evidence.

## Completion Criteria

- [x] Revalidate coverage links and reject missing, partial, skipped or unrelated successor evidence. | verify: human — inspect integration tests and queue evidence

## Verification

TestIntegratedCoverageRecheck including terminal receipt validation.
