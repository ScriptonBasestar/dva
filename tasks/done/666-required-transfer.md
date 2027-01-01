---
id: TASK-666
title: "Distinguish transferable required checks from exact commit gates"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
created: 2026-12-30
---

## Summary

Required verification step 1 of 4. Allow explicit latest-pending required intent only for eligible pinned local requests. Preserve exact, user and legacy obligations.

## Completion Criteria

- [x] Allow explicit latest-pending required intent only for eligible pinned local requests. Preserve exact, user and legacy obligations. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredPolicyAndExactJoin in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestRequiredPolicyAndExactJoin` (queue_required_test.go:78) covers
   opt-in, exact pin, join and user refusal. The legacy setting is covered in
   `TestQueueDefaultPolicy`.
