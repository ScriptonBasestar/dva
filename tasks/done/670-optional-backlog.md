---
id: TASK-670
title: "Consolidate optional ancestors and observe queue pressure"
type: feature
priority: P0
effort: L
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
created: 2026-12-30
---

## Summary

Bound host-wide optional intake, retain protected requests and report prolonged waits and sustained growth.

## Completion Criteria

- [x] Recheck eligible optional requests under lock after integration. Preserve explicit policies and independent inputs. | verify: human — inspect TestBacklogReconcilesOnlyVerifiedOptional and compare superseded records with their retained successor IDs
- [x] Bound new optional heavy work without changing resource admission. | verify: human — inspect TestHostOptionalLimit and the non-growing replacement tests
- [x] Validate purpose references and report retained flow with inherited waiting time. | verify: human — inspect TestPurposeReferenceBoundToDeclaration and TestPressureInheritsWaitAndCountsRetainedExits

## Verification

See [queue behavior](../../docs/ci-queue-backlog.md). The development profile covers compilation and static checks. Queue behavior tests run through the affected or hosted suite.

## Review Attempts

1. 2027-01-01: PASS. `TestBacklogReconcilesOnlyVerifiedOptional`, `TestHostOptionalLimit`,
   `TestPurposeReferenceBoundToDeclaration` and
   `TestPressureInheritsWaitAndCountsRetainedExits` cover the three criteria.
