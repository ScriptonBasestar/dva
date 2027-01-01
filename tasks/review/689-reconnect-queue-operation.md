---
id: TASK-689
title: "Document and exercise recovered queue keys"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["688-reconnect-receipts.md"]
created: 2026-12-30
---

## Summary

Document the lookup rules and verify the original ndea-rs keys against the two existing requests.

## Completion Criteria

- [ ] Report the full and coverage chains separately from unrelated or unproven requests. | verify: human — inspect lookup examples and live results

## Verification

Check the original request IDs without changing the queue.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. FAIL. The ndea-rs request keys and live results are not recorded, so the
   criterion was unchecked.
