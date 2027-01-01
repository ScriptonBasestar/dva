---
id: TASK-677
title: "Expose explicit replay consolidation and verify safety"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["676-legacy-replay-links.md"]
created: 2026-12-30
---

## Summary

Step 3 of 3. Document the keep operation, exercise rejection and success paths, and check the selected queue after installation.

## Completion Criteria

- [ ] Document the keep operation, exercise rejection and success paths, and check the selected queue after installation. | verify: human — inspect replay tests and queue evidence

## Verification

Verify supersede --keep and queue result after installation.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. FAIL. No queue check after installation is recorded, so the criterion was
   unchecked.
