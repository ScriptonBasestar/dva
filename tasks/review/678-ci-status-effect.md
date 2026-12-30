---
id: TASK-678
title: "Classify CI status without inspecting receipts"
type: feature
priority: P1
effort: S
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Declare the effect of [CI status](../../docs/ci-command-effects.md) for external consumers.

## Completion Criteria

- [x] Share root and mode validation without executing queries. | verify: human — inspect TestCICommandEffects
- [x] Preserve exact argument boundaries. | verify: human — inspect TestStatusEffectPreservesRootArgv
