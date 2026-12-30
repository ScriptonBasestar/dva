---
id: ISSUE-695
title: "Staged queue accepts an index-dependent commit profile that cannot run in its checkout"
type: bug
priority: P2
origin-key: "dva:ci:staged-queue-index-only-commit"
status: done
ownership: local
severity: medium
discovered-in: "ci-history-read: required staged commit request 20261230T160827Z-b7fcd5f4"
discovered-at: 2026-12-31
created: 2026-12-31
resolution: fixed
resolved-at: 2026-12-30T16:55:39Z
resolution-summary: "Resolved as fixed."
---

## Summary

### F1. 분리된 체크아웃에서 스테이징 변경을 찾지 못한다

DVA가 필수 `commit` 요청을 접수해도 실행 시 인덱스와 HEAD가 같아 검사가 실패한다.
사용자는 대기한 뒤에야 해당 경로로 검증할 수 없음을 알게 된다.
[예약 계약](../../../docs/ci-queue-staged.md)은 검사용 커밋을 별도 작업 트리에 체크아웃하고
[commit 입력 계약](../../../docs/ci-commit-pilot.md)은 원본 인덱스의 변경을 요구한다.
`dva.yml`의 `integrity` 단계는 `tools/commitverify`에서 빈 변경을 거부한다.

## Reproduction

### F1. 관측 기록

1. `ci-history-read`에서 `dva ci commit --queue --staged --queue-purpose required`를
   요청했다. 2026-12-31 01:08:27 KST에 접수된 요청은 `20261230T160827Z-b7fcd5f4`다.
   검사용 커밋은 `4e4a1669ccda977c9e8fdebf4dfaa91da8427853`, 인덱스 트리는
   `5ce56a3f880d04ba867cd99f6b9c4db03aa3f704`다.
2. 별도 체크아웃에서 실행한 `02b5667b59a9481c6567825a728de1fc`의
   `integrity` 단계가 `commitverify: no staged changes`로 실패했다.
3. 같은 인덱스에서 직접 실행한 `dva ci commit`은
   `3a4e59b1a435df3d3a3db01901e3ac73`로 2.14초에 통과했다.
   기존 요청과 두 실행 기록을 대조했다. 별도 재현은 하지 않았다.

## Expected vs Actual

### F1. 접수와 실행의 입력 계약

- 기대 동작은 인덱스가 필요한 프로필을 접수 전에 식별해 지원 여부와 직접 실행 방법을
  안내하는 것이다. 예약을 지원하려면 격리된 작업 트리에서 고정한 부모와 인덱스 트리의
  차이를 검증할 수 있어야 한다.
- 실제로는 예약을 접수한 뒤 체크아웃에서 변경이 사라져 실패했다. 제출 당시의 인덱스에는
  변경이 있었고 직접 실행으로 검사할 수 있었다.
- 해결 시 지원하지 않는 프로필은 실행 전에 명확히 거절하고 지원하는 프로필은 동일한
  입력에서 직접 실행과 같은 판정을 내리는지 확인한다. 빈 인덱스, 공백 오류, Go 형식
  오류와 원본 작업 트리의 변경 보존을 회귀 사례에 포함한다. 기존 무결성 검사를 유지한다.

## 소유권 — 이 저장소다

DVA가 예약 접수와 격리된 체크아웃, 자체 `commit` 프로필의 입력 계약을 관리한다.
