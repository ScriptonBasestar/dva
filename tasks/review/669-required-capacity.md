---
id: TASK-669
title: "Bound transferable heavy work and guide callers"
type: feature
priority: P1
effort: L
exec-tier: strong
status: review
depends-on: ["668-required-result.md"]
created: 2026-12-30
---

## Summary

Required verification step 4 of 4. Share heavy limits across optional and transferable required work. Admit proven replacements and explain conflicts without automatic retry.

## Completion Criteria

- [x] Share heavy limits across optional and transferable required work. Admit proven replacements and explain conflicts without automatic retry. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredCapacity in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.
