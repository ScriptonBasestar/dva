---
id: ISSUE-639
title: "Context rollout findings for DVA coverage CI"
type: bug
priority: P1
origin-key: "dva:agent-contract:coverage-stderr"
status: done
ownership: local
severity: medium
discovered-in: "dva-context-refs develop CI 49750558385"
discovered-at: 2026-12-16
created: 2026-12-16
resolution: fixed
resolved-at: 2026-12-16T10:48:25Z
resolution-summary: "Resolved as fixed."
---

## Summary

### F1 — Coverage warning changes the helper process stderr

The coverage-enabled Linux CI job fails at `internal/cli/agent_contract_test.go:52`.
The test builds a child environment without `GOCOVERDIR` and expects empty stderr on manifest success.
The command exits successfully but Go writes a coverage warning. This blocks the aggregate CI result.
The same failure occurs before and after the context changes. The affected fixture belongs to the CLI package.

## Reproduction

### F1 — Compare two coverage runs

1. Open the Test step of the Linux test job in [63b608ad](https://github.com/ScriptonBasestar/dva/actions/runs/49737927125)
   and [582715ef](https://github.com/ScriptonBasestar/dva/actions/runs/49750558385) on 2026-12-16.
2. Filter for `TestAgentContractProcess` and compare the manifest assertion and child process environment.

## Expected vs Actual

### F1 — Manifest output

- Expected a successful manifest with empty stderr under coverage, with the assertion preserved.
- Both runs reported `warning: GOCOVERDIR not set, no coverage data emitted` despite a nil command error.
  The Test step exited 2. Verify an isolated helper coverage directory under the same CI configuration.

## 소유권 — 이 저장소

DVA 저장소의 CLI 테스트가 자식 프로세스 환경과 stderr 검증을 직접 구성한다. 해당 테스트에서 수정할 수 있다.

## 수정 및 검증 범위

각 자식 실행에 독립적인 임시 디렉터리를 지정했다. 성공 시 빈 stderr와 단일 JSON 문서라는
기존 조건은 유지한다. Linux coverage 작업에서 같은 테스트가 통과한 실행을 확인한 뒤 종료한다.

## Resolution evidence

- `internal/cli/agent_contract_test.go` assigns a fresh `GOCOVERDIR` under `t.TempDir()` to each helper process, preserving the empty-stderr assertion.
- The inherited source fix is present at `e1743fbfa83a601ca3f59c20a5a2dd08c5f61383`; full CI run [49762283641](https://github.com/ScriptonBasestar/dva/actions/runs/49762283641) passed, including the Linux coverage job. Separate Develop checks for the issue-closure candidate passed in run [49778539383](https://github.com/ScriptonBasestar/dva/actions/runs/49778539383); that workflow is not the coverage proof.
- `TASK-639` is a separate task card and was not modified.
