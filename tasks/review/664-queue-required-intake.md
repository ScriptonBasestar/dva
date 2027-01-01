---
id: TASK-664
title: "Trace required dev handoffs and prevent duplicate obligations"
type: feature
priority: P1
effort: L
exec-tier: strong
status: review
depends-on: ["663-queue-consolidation-preview.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 5 of 6. Trace four required dev requests, timeout handoff and classification in the observed queue. Distinguish retries from independent candidates and explain obligations after task completion.

## Completion Criteria

- [x] Trace four required dev requests, timeout handoff and classification in the observed queue. Distinguish retries from independent candidates and explain obligations after task completion. | verify: human — inspect regression cases and CLI output
- [x] Identical active obligations join. Distinct mandatory candidates remain protected. Expose misclassification and retry reasons without reliance on a private task runtime. | verify: human — check acceptance scenarios against the queue contract

## Verification

8e486342. TestRequiredQueueOrigin covers explicit requests and wait handoff. Four observed dev requests had distinct heads and explicit required purpose. Three had timed out and one had no attempt.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Held, no verdict. The trace of four dev requests has no recorded ids or
   output.
