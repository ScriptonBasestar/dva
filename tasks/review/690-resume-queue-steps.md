---
id: TASK-690
title: "Resume verified steps after queue interruption"
type: feature
priority: P1
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Reuse completed steps by default within a verified local retry. Preserve provenance and rerun when evidence is missing.

## Completion Criteria

- [x] Verify same-request success, reject changed inputs and fresh execution | verify: human — inspect regression evidence and queue receipts
