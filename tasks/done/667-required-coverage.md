---
id: TASK-667
title: "Prove required coverage across worktrees and rebases"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["666-required-transfer.md"]
created: 2026-12-30
---

## Summary

Required verification step 2 of 4. Transfer compatible pending obligations only after proving ancestry or a lossless single-commit rebase. Protect distinct inputs and claims.

## Completion Criteria

- [x] Transfer compatible pending obligations only after proving ancestry or a lossless single-commit rebase. Protect distinct inputs and claims. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredTransfer and TestRequiredRebaseProof in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestRequiredTransfer` :19 and `TestRequiredRebaseProof` :47 cover
   ancestry, lossless rebase, and changed content, profile or base. Claim protection is
   asserted only in uncited tests.
