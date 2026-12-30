---
id: TASK-688
title: "Verify reconnected results and reject partial evidence"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: ["687-reconnect-cancelled-successor.md"]
created: 2026-12-30
---

## Summary

Test live and terminal result propagation and refusal paths across the cancellation boundary.

## Completion Criteria

- [x] Cover cancellation, mismatched bases, missing steps and wrong receipt bindings. | verify: human — inspect regression fixtures and CI

## Verification

Check live states never satisfy the request.
