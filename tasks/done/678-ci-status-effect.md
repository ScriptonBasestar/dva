---
id: TASK-678
title: "Classify CI status without inspecting receipts"
type: feature
priority: P1
effort: S
exec-tier: strong
status: done
quality-review: pass
quality-reviewed-at: 2027-01-01
quality-review-evidence: "Independent review PASS on develop e94954b5, read at 60a7e1dd with the same card code. Full develop CI passed in GitHub Actions run 53135282207 (e94954b5)."
created: 2026-12-30
---

## Summary

Declare the effect of [CI status](../../docs/ci-command-effects.md) for external consumers.

## Completion Criteria

- [x] Share root and mode validation without executing queries. | verify: human — inspect TestCICommandEffects
- [x] Preserve exact argument boundaries. | verify: human — inspect TestStatusEffectPreservesRootArgv

## Review Attempts

1. 2027-01-01: PASS. `TestCICommandEffects` and `TestStatusEffectPreservesRootArgv`
   (internal/cli/ci_effect_test.go:11, :154) cover root and mode validation and exact
   arguments.
