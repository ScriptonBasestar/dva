---
id: TASK-673
title: "Align pinning guidance and verify original request lookup"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["672-queue-default-target.md"]
created: 2026-12-30
---

## Summary

Queue defaults step 3 of 3. Document explicit SHA pinning and default policy precedence. Verify original ID feedback and preserve direct evidence semantics.

## Completion Criteria

- [x] Document explicit SHA pinning and default policy precedence. Verify original ID feedback and preserve direct evidence semantics. | verify: human — inspect queue default regressions and CI evidence

## Verification

TestRequiredOriginalID in internal/cirun. Verify in CI before integration.
