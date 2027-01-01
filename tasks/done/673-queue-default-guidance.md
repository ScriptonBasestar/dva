---
id: TASK-673
title: "Align pinning guidance and verify original request lookup"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
depends-on: ["672-queue-default-target.md"]
created: 2026-12-30
---

## Summary

Queue defaults step 3 of 3. Document explicit SHA pinning and default policy precedence. Verify original ID feedback and preserve direct evidence semantics.

## Completion Criteria

- [x] Document explicit SHA pinning and default policy precedence. Verify original ID feedback and preserve direct evidence semantics. | verify: human — inspect queue default regressions and CI evidence

## Verification

TestRequiredOriginalID in internal/cirun. Verify in CI before integration.

## Review Attempts

1. 2027-01-01: PASS. `TestRequiredOriginalID` covers feedback and direct evidence. Pinning and
   default policy are documented in docs/ci-queue-standard-result.md:43 and
   docs/ci-queue-backlog.md:6.
