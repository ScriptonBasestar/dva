---
id: TASK-692
title: "Check disk headroom before queue execution"
type: feature
priority: P1
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Defer work when disk space is insufficient and reassess before retrying a pressure cancellation.

## Completion Criteria

- [ ] Check low space defers work without spending an attempt | verify: human — inspect regression evidence and queue receipts

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. FAIL. Only the `retrySpace` arithmetic is tested. The disk hold, the check
   before the run, and that no attempt is spent have no test or receipt, so the criterion was
   unchecked.
