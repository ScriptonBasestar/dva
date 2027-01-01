---
id: TASK-682
title: "Document and exercise integrated queue consolidation"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["681-covered-result-lookup.md"]
created: 2026-12-30
---

## Summary

Step 4 of 4. Document the automatic checks and verify the requested backlog without rewriting pinned or unmatched requests.

## Completion Criteria

- [ ] Document the automatic checks and verify the requested backlog without rewriting pinned or unmatched requests. | verify: human — inspect integration tests and queue evidence

## Verification

Verify retained and covered IDs on the local queue after installation.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. FAIL. No request ids or results of the backlog check are recorded, so the
   criterion was unchecked.
