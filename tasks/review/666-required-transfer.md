---
id: TASK-666
title: "Distinguish transferable required checks from exact commit gates"
type: feature
priority: P1
effort: L
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Required verification step 1 of 4. Allow explicit latest-pending required intent only for eligible pinned local requests. Preserve exact, user and legacy obligations.

## Completion Criteria

- [x] Allow explicit latest-pending required intent only for eligible pinned local requests. Preserve exact, user and legacy obligations. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredPolicyAndExactJoin in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.
