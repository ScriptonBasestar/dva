---
id: TASK-667
title: "Prove required coverage across worktrees and rebases"
type: feature
priority: P1
effort: L
exec-tier: strong
status: review
depends-on: ["666-required-transfer.md"]
created: 2026-12-30
---

## Summary

Required verification step 2 of 4. Transfer compatible pending obligations only after proving ancestry or a lossless single-commit rebase. Protect distinct inputs and claims.

## Completion Criteria

- [x] Transfer compatible pending obligations only after proving ancestry or a lossless single-commit rebase. Protect distinct inputs and claims. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredTransfer and TestRequiredRebaseProof in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.
