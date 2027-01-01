---
id: TASK-669
title: "Bound transferable heavy work and guide callers"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["668-required-result.md"]
created: 2026-12-30
---

## Summary

Required verification step 4 of 4. Share heavy limits across optional and transferable required work. Admit proven replacements and explain conflicts without automatic retry.

## Completion Criteria

- [x] Share heavy limits across optional and transferable required work. Admit proven replacements and explain conflicts without automatic retry. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredCapacity in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestRequiredCapacity` :209 covers the shared limit, 2 conflicts,
   `AutomaticRetry` false and an admitted replacement.
