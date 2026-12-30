---
id: TASK-660
title: "Resolve superseded verification by original request ID"
type: feature
priority: P0
effort: L
exec-tier: strong
status: todo
created: 2026-12-30
---

## Summary

Queue consolidation step 1 of 6. Expose pending, running, pass, fail and unresolved across A to B to C in result, show, explain and summary. Preserve original state, evidence and actual verified SHA.

## Completion Criteria

- [ ] Expose pending, running, pass, fail and unresolved across A to B to C in result, show, explain and summary. Preserve original state, evidence and actual verified SHA. | verify: human — inspect regression cases and CLI output
- [ ] Verify scope, ancestry, receipt and links before satisfaction. Reject broken or cyclic chains, retain proof and reuse eligible repeats without replaying execution. | verify: human — check acceptance scenarios against the queue contract
