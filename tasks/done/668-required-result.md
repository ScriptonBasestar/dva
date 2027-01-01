---
id: TASK-668
title: "Resolve transferred obligations by original request ID"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["667-required-coverage.md"]
created: 2026-12-30
---

## Summary

Required verification step 3 of 4. Verify bound successor receipts through chains for standard and named profiles. Preserve direct SHA evidence semantics.

## Completion Criteria

- [x] Verify bound successor receipts through chains for standard and named profiles. Preserve direct SHA evidence semantics. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredOriginalID and TestRequiredNamedStandard in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestRequiredOriginalID` :106 covers the three-link chain, wrong receipts
   and no direct receipt for the old SHA. `TestRequiredNamedStandard` :195 covers the
   named-profile pass rule.
