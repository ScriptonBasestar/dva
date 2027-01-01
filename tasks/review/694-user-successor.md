---
id: TASK-694
title: "Link explicitly selected user retries to integrated queue results"
type: feature
priority: P1
exec-tier: strong
status: review
created: 2026-12-31
---

## Summary

Link only a named user retry and its integrated successor. Preserve the original failure and exact result binding. Reject running or shared requests, mismatched scope and missing proof. TASK-693 tracks the live verification separately.

## Completion Criteria

- [ ] Verify a named interrupted user retry and preserve failed direct evidence when following a newer candidate | verify: human — inspect queue result and regression evidence

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. The regression half is covered by `TestLinkedUserRetry`. Open: a recorded
   `queue result` of a named interrupted retry.
