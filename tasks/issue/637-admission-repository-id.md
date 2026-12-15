---
id: ISSUE-637
title: "슬롯 대기 중 종료된 CI 기록에 저장소 ID 누락"
type: bug
priority: P1
origin-key: "dva:admission:repository-id"
status: todo
ownership: local
severity: medium
discovered-in: "admission-stats f877a66e"
discovered-at: 2026-12-15
created: 2026-12-15
resolution: fixed
resolved-at: 2026-12-15T13:08:35Z
resolution-summary: "Resolved as fixed."
---

## Summary

장비 잠금·자원 대기 전에 저장하는 최초 기록에는 저장소 ID가 없다.
`internal/cirun/cirun.go`의 Run이 입장 후에만 RepositoryLocalID를 설정한다.
같은 파일을 수정 중인 step-granular-admission 실행과 소유 범위를 조정한 뒤
DVA 실행기 담당자가 대기 기록 생성 시점에 공통 Git 디렉터리의 ID를 기록해야 한다.
기존 기록을 경로로 추측해 귀속하거나 소급 변경하지 않는다.

## Reproduction

1. 연결된 작업 트리에서 자원 배정 전에 시간 초과한 commit 기록을 확인한다.
2. 같은 프로필의 기본 저장소 조회와 기록된 경로를 지정한 `--root` 조회를 비교한다.
   2026-12-15의 45bbfb15, 6ef6d981은 경로 조회로만 집계됐다.

## Expected vs Actual

- Expected: 저장소 ID를 확인할 수 있는 Git 작업 트리의 대기·취소·시간 초과 기록을
  작업 트리 회수 후에도 같은 저장소에서 찾을 수 있다. 별도 복제본과 비 Git 기록은 섞지 않는다.
- Actual: 슬롯을 얻기 전의 기록은 저장소 ID가 없어 기본 조회에서 제외된다.

## 소유권 — 이 저장소다

DVA 실행기가 대기 기록을 생성하고 동일한 로컬 복제본의 실행을 식별한다.
저장소 ID를 언제 기록할지는 이 저장소의 책임이다.
