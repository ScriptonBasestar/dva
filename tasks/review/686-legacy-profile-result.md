---
id: TASK-686
title: "Resolve historical optional profile results"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: []
created: 2026-12-30
---

## Summary

Recover a missing profile fingerprint from immutable Git inputs for linked optional checks. Never treat a different or incomplete receipt as successful.

## Completion Criteria

- [x] Resolve the old custom profile key against its verified full receipt and reject inconsistent evidence. | verify: human — inspect TestLegacyNamedSuccessor and queue result

## Verification

The direct result succeeded. The candidate returned pass and satisfied for the predecessor with the successor receipt.
