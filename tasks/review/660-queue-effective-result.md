---
id: TASK-660
title: "Resolve superseded verification by original request ID"
type: feature
priority: P0
effort: L
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Queue consolidation step 1 of 6. Expose pending, running, pass, fail and unresolved across A to B to C in result, show, explain and summary. Preserve original state, evidence and actual verified SHA.

## Completion Criteria

- [x] Expose pending, running, pass, fail and unresolved across A to B to C in result, show, explain and summary. Preserve original state, evidence and actual verified SHA. | verify: human — inspect regression cases and CLI output
- [x] Verify scope, ancestry, receipt and links before satisfaction. Reject broken or cyclic chains, retain proof and reuse eligible repeats without replaying execution. | verify: human — check acceptance scenarios against the queue contract

## Verification

27ad3c3f. TestSuccessorFeedback covers chained evidence and replay. Live lookup of a cancelled ID resolved to a pending successor without granting credit.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Held, no verdict. No CLI test shows the effective-result and chain fields
   in result, show, explain and summary, and the live lookup has no recorded request id.
