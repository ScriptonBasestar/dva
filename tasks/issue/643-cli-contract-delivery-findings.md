---
id: ISSUE-643
title: "CLI contract delivery findings"
type: bug
priority: P3
origin-key: "dva/cli-contract-delivery-findings"
status: todo
ownership: local
severity: low
discovered-in: "CLI contract declaration delivery of develop 086adffb"
discovered-at: 2026-12-23
created: 2026-12-23
---

## Summary

Three problems confirmed by reading while the CLI contract declaration was
delivered. None was introduced by that delivery and none was fixed there.

### F1 Read paths can move the state directory

`GroupDir` in `internal/statedir/statedir.go` calls `migrateLegacy` every time a
state path is resolved. When a legacy directory exists, a command that only reads
state renames it. The manifest describes such commands as read-only.

### F2 The drain manifest omits its Git worktree

`internal/cli/manifest.go` lists queue request writes, receipt writes and process
starts for `drain`. `addTree` in `internal/cirun/drain_worktree.go` also runs
`git worktree add`, which writes to the requesting repository's Git directory.

### F3 An installation record contains personal home paths

`docs/local-rust-worker-installation.md` and its `.json` companion commit absolute
paths under one user's home directory. The record needs a home-relative form.

## Reproduction

1. F1: In a disposable state base, create `<base>/dva` without `<base>/sb/dva`, then
   run a command that only reads CI state. By reading, the directory is renamed.
2. F2: Compare the `drain` effects in `internal/cli/manifest.go` with `addTree`.
3. F3: Search both installation record files for an absolute home path.

## Expected vs Actual

- Expected: Reading state changes nothing, or the manifest declares the migration.
  `drain` declares its Git write. Committed records contain no personal paths.
- Actual: All three differ, as described above. F1 was not executed.

## 소유권 — 이 저장소다

상태 경로, 명령 manifest, 설치 기록이 모두 DVA에 있다. 다른 저장소의 변경 없이 고칠 수 있다.
