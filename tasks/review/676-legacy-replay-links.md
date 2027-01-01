---
id: TASK-676
title: "Preserve old request IDs across manual replay links"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["675-legacy-replay-proof.md"]
created: 2026-12-30
---

## Summary

Step 2 of 3. Recheck locked snapshots, keep retries and verify old-key feedback through exact replays and existing successors.

## Completion Criteria

- [x] Recheck locked snapshots, keep retries and verify old-key feedback through exact replays and existing successors. | verify: human — inspect replay tests and queue evidence

## Verification

TestLegacyReplayViaIntegratedRecord and TestLegacyReplayRetries.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. The tests support
   the criterion, but its `verify` text also asks for queue evidence and none is recorded.
