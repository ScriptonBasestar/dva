---
id: ISSUE-643
title: "CLI contract delivery findings"
type: bug
priority: P3
origin-key: "dva/cli-contract-delivery-findings"
status: done
ownership: local
severity: low
discovered-in: "CLI contract declaration delivery of develop 086adffb"
discovered-at: 2026-12-23
created: 2026-12-23
resolution: fixed
resolved-at: 2026-12-22T18:54:39Z
resolution-summary: "Resolved as fixed."
---

## Summary

Two problems confirmed by reading while the CLI contract declaration was
delivered. Neither was introduced by that delivery and neither was fixed there.

### F1 Read paths can move the state directory

`GroupDir` in `internal/statedir/statedir.go` calls `migrateLegacy` every time a
state path is resolved. When only a legacy directory exists, a command that only
reads state renames it. When both directories exist, the command fails instead. The manifest describes such commands as read-only.

### F2 An installation record contains personal home paths

`docs/local-rust-worker-installation.md` and its `.json` companion commit absolute
paths under one user's home directory. The record needs a home-relative form.

## Reproduction

1. F1: In a Go test, create `<base>/dva` in a temporary base without `<base>/sb/dva`
   and call `RootUnder(base)`. Do not reproduce it with a CI command: `HostRoot`
   ignores `HOME` and `XDG_STATE_HOME`, so that would act on real host state.
2. F2: Search both installation record files for an absolute home path.

## Expected vs Actual

- Expected: Reading state changes nothing, or the manifest declares the migration.
  Committed records contain no personal paths.
- Actual: Both differ, as described above. F1 was not executed.

## 소유권 — 이 저장소다

상태 경로와 설치 기록이 모두 DVA에 있다. 다른 저장소의 변경 없이 고칠 수 있다.

## Resolution

F1: `GroupDir` returns the directory that exists and never renames or links it. Two
real directories are still an error. F2: both record files use `~/`.
