---
id: ISSUE-696
title: "로컬 dev·commit 대기가 30초 상한을 넘어 ci-ok 실패"
type: bug
priority: P1
origin-key: "dva:interactive-budget:851c7c1b"
status: todo
severity: high
ownership: local
discovered-in: "develop-pr-automerge 통합 검증, GitHub CI 53245522034"
discovered-at: 2027-01-02
created: 2027-01-02
---

## Summary

`851c7c1b`가 `dva.yml`의 dev와 commit 대기 한도를 각각 5분으로 늘렸다.
실행 한도까지 더하면 각각 320초와 315초다. 두 프로필의 대기와 실행 시간은 합계 30초 이하여야 한다.

[GitHub Actions 실패](https://github.com/ScriptonBasestar/dva/actions/runs/53245522034/job/164890887526)에서
`tools/cimetrics/wiring_test.go`의 `TestNativeLintDependencyChainPreservesBothAnalyzers`가
두 프로필 모두에 대해 `exceeds the local interactive budget`을 기록했다.
이 상태를 포함하는 PR은 필수 검사 `ci-ok`가 통과하지 못한다.
시간 예산과 대기 정책을 일치시킨 뒤 GitHub에서 해당 단위 검사와 전체 `ci-ok`를 확인한다.

## 소유권 — 이 저장소

DVA가 `dva.yml`의 시간 한도와 `tools/cimetrics` 검사 모두를 관리한다. GitHub는 이 설정대로 검사를 실행했다.

## Reproduction

1. `851c7c1b`의 GitHub Actions에서 `unit-test (rest)` 출력을 확인한다.
2. `dva ci dev --plan`과 `dva ci commit --plan`의 대기 한도와 실행 한도를 대조한다.

## Expected vs Actual

- 각 프로필의 전체 상한은 30초다.
- 대기만 최대 300초로 설정되어 두 프로필의 계약 검사가 실패한다.
