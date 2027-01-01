---
id: TASK-684
title: "Include signed fixture checks in integrated full"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: []
created: 2026-12-30
---

## Summary

Coordinate the ndea-rs profile change with the active owner. Share signed-fixtures between provenance and full with the locked Cargo invocation. Preserve the original optional entrypoint and check resource settings.

## Completion Criteria

- [x] Verify both plans include the same locked check and the full candidate has integrated. | verify: human — inspect ndea-rs dva.yml and the resolved plans

## Verification

The ndea-rs develop tip fe0c0469 contains only the dva.yml change from this task. The commit gate passed all five steps. After an admission timeout and a Clippy timeout, the authorized push passed all 17 dev steps and CE integrated the reviewed candidate.

The integrated plans retain all 44 existing full steps and add signed-fixtures after check-toolchain. Both profiles use the same locked Cargo command for attestation and verify_cli with enterprise-cli, and both set tool_jobs to 4. The coverage plan is unchanged. These are plan comparisons, not execution results.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Held, no verdict. The ndea-rs plans and integration are outside this
   repository and could not be checked here.
