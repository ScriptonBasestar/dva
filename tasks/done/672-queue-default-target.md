---
id: TASK-672
title: "Resolve the integration target for default queue submissions"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["671-queue-default-policy.md"]
created: 2026-12-30
---

## Summary

Queue defaults step 2 of 3. Use a declared target or a verified Git tracking branch across worktrees. Retain independent candidates until coverage is proven and resolve older request IDs.

## Completion Criteria

- [x] Use a declared target or a verified Git tracking branch across worktrees. Retain independent candidates until coverage is proven and resolve older request IDs. | verify: human — inspect queue default regressions and CI evidence

## Verification

TestQueueDefaultTarget in internal/cirun. Verify in CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestQueueDefaultTarget` (queue_defaults_test.go:68) covers the tracking
   branch, cross-worktree retention until integration, old-ID resolution and a mismatched
   tracking branch. A declared target is covered by the `newTargetFixture` tests.
