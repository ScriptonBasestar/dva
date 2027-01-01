---
id: TASK-688
title: "Verify reconnected results and reject partial evidence"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["687-reconnect-cancelled-successor.md"]
created: 2026-12-30
---

## Summary

Test live and terminal result propagation and refusal paths across the cancellation boundary.

## Completion Criteria

- [x] Cover cancellation, mismatched bases, missing steps and wrong receipt bindings. | verify: human — inspect regression fixtures and CI

## Verification

Check live states never satisfy the request.

## Review Attempts

1. 2027-01-01: PASS. `TestReconnectInheritedCancellation` (queue_reconnect_test.go:40) covers
   cancellation, mismatched base, missing steps, wrong fingerprint and wrong receipt ID.
   Pending and running never satisfy the request.
