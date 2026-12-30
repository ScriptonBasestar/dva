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

- [x] Check low space defers work without spending an attempt | verify: human — inspect regression evidence and queue receipts
