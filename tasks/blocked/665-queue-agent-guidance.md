---
id: TASK-665
title: "Align queue policy documentation, skills and adoption"
type: feature
priority: P2
effort: L
exec-tier: strong
status: blocked
depends-on: ["664-queue-required-intake.md"]
created: 2026-12-30
blocked-reason: "Another active execution owns ndea-rs dva.yml."
unblock-condition: "Confirm ownership release and verify queue target and provenance policy in ndea-rs."
---

## Summary

Queue consolidation step 6 of 6. Document result resolution, rejection, integration timing and optional versus mandatory submission in DVA and dva-ci. Keep generated guidance in sync.

## Completion Criteria

- [x] Document result resolution, rejection, integration timing and optional versus mandatory submission in DVA and dva-ci. Keep generated guidance in sync. | verify: human — inspect regression cases and CLI output
- [ ] Verify examples against CLI and coordinate ndea-rs target configuration and shared agent guidance in their own repositories. Preserve standalone use. | verify: human — check acceptance scenarios against the queue contract

## Verification

8e486342. DVA queue guidance and dva-ci updated. Shared agent guidance integrated in dv-oj00 at 4cf599b8. Target adoption requires ownership of the downstream configuration.
