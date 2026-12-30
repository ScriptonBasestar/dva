---
id: TASK-662
title: "Bound optional heavy requests and explain conflicts"
type: feature
priority: P0
effort: L
exec-tier: strong
status: todo
depends-on: ["661-queue-worktree-coverage.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 3 of 6. Under lock join or replace before enforcing repository limits across sessions. Default to one running and two waiting, one waiting under pressure. Preserve required and user requests.

## Completion Criteria

- [ ] Under lock join or replace before enforcing repository limits across sessions. Default to one running and two waiting, one waiting under pressure. Preserve required and user requests. | verify: human — inspect regression cases and CLI output
- [ ] Concurrent submissions respect limits. CLI and JSON identify conflicting requests, safe task details, consolidation action and no automatic retry. | verify: human — check acceptance scenarios against the queue contract
