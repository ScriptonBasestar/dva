---
id: TASK-663
title: "Preview and reconcile retained queue requests"
type: feature
priority: P1
effort: L
exec-tier: strong
status: todo
depends-on: ["662-queue-heavy-limits.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 4 of 6. Preview existing records with protection reasons, before and after counts and estimated executions saved. Recheck under lock before replacing eligible ancestors.

## Completion Criteria

- [ ] Preview existing records with protection reasons, before and after counts and estimated executions saved. Recheck under lock before replacing eligible ancestors. | verify: human — inspect regression cases and CLI output
- [ ] Model 155 pending including 13 from one repository. Preserve required, claimed and shared records and successor lookup. Repeated reconciliation is idempotent. | verify: human — check acceptance scenarios against the queue contract
