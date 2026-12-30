---
id: TASK-672
title: "Resolve the integration target for default queue submissions"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["671-queue-default-policy.md"]
created: 2026-12-30
---

## Summary

Queue defaults step 2 of 3. Use a declared target or a verified Git tracking branch across worktrees. Retain independent candidates until coverage is proven and resolve older request IDs.

## Completion Criteria

- [x] Use a declared target or a verified Git tracking branch across worktrees. Retain independent candidates until coverage is proven and resolve older request IDs. | verify: human — inspect queue default regressions and CI evidence

## Verification

TestQueueDefaultTarget in internal/cirun. Verify in CI before integration.
