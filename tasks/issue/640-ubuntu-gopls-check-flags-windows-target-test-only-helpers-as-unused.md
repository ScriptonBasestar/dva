---
id: ISSUE-640
title: "Ubuntu gopls check flags Windows-target test-only helpers as unused"
type: bug
priority: P2
origin-key: "dva:ci:gopls-windows-test-only-helpers-2026-12-16"
status: todo
ownership: local
severity: medium
discovered-in: "DVA manifest-freshness automatic CI run 49785866962 on 0101d49"
discovered-at: 2026-12-16
created: 2026-12-16
resolution: fixed
resolved-at: 2026-12-16T12:17:40Z
resolution-summary: "Resolved as fixed."
---

## Summary

The required `lint` job on `ubuntu-latest` fails at `gopls check` because gopls reports two helpers as unused for the `[windows]` target, even though their only call sites are in tests. The declarations and test call sites are unchanged from green baseline `c718545ad2db07d2bacf1f13a2a95f1be37d9f97`, whose full CI run `49779963606` succeeded. This is independent of the manifest-freshness changes.

## Reproduction

1. Inspect CI run `49785866962` for head `0101d49b88205193cdf6366623057605d5b6eeca`.
2. Inspect failed job `153380626977` with `gh run view 49785866962 --job 153380626977 --log-failed`.
3. The `gopls check` step reports `request_store_drain.go:63` method `noteDrainAttempt` and `composition_runtime.go:153` function `finishCompositionChild` as `unused [windows]`.
4. Their call sites are `request_store_drain_test.go` (six calls) and `composition_lifecycle_test.go:60` (one call) respectively. No local reproduction was attempted.

## Expected vs Actual

- Expected: gopls recognizes the test call sites for the Windows target, or the project resolves the test-only helper diagnostics without failing the required lint job.
- Actual: the Ubuntu `lint` job fails at `gopls check`; the run's `test` job succeeds and `ci-ok` fails because lint failed. The diagnostics carry `[windows]` despite the runner being `ubuntu-latest`.

## 소유권 — 이 저장소다

The declarations, tests and CI lint workflow are in DVA. The two declarations are unchanged between the green baseline and the failing head; this card records the unresolved diagnostic only and does not claim the manifest-freshness change caused it.
