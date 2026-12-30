---
id: TASK-664
title: "Trace required dev handoffs and prevent duplicate obligations"
type: feature
priority: P1
effort: L
exec-tier: strong
status: todo
depends-on: ["663-queue-consolidation-preview.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 5 of 6. Trace four required dev requests, timeout handoff and classification in the observed queue. Distinguish retries from independent candidates and explain obligations after task completion.

## Completion Criteria

- [ ] Trace four required dev requests, timeout handoff and classification in the observed queue. Distinguish retries from independent candidates and explain obligations after task completion. | verify: human — inspect regression cases and CLI output
- [ ] Identical active obligations join. Distinct mandatory candidates remain protected. Expose misclassification and retry reasons without reliance on a private task runtime. | verify: human — check acceptance scenarios against the queue contract
