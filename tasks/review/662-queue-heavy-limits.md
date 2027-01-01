---
id: TASK-662
title: "Bound optional heavy requests and explain conflicts"
type: feature
priority: P0
effort: L
exec-tier: strong
status: review
depends-on: ["661-queue-worktree-coverage.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 3 of 6. Under lock join or replace before enforcing repository limits across sessions. Default to one running and two waiting, one waiting under pressure. Preserve required and user requests.

## Completion Criteria

- [x] Under lock join or replace before enforcing repository limits across sessions. Default to one running and two waiting, one waiting under pressure. Preserve required and user requests. | verify: human — inspect regression cases and CLI output
- [x] Concurrent submissions respect limits. CLI and JSON identify conflicting requests, safe task details, consolidation action and no automatic retry. | verify: human — check acceptance scenarios against the queue contract

## Verification

8726f020. TestHeavyRepositoryCapacity submits ten concurrent requests. TestPressureAllowsNonGrowingReplacement exercises the one-pending limit under pressure. The host drain still serializes execution.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Held, no verdict. No evidence shows the default of one running request or
   the CLI and JSON output; `a8922a4f` later changed the defaults.
