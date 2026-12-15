---
id: ISSUE-638
title: "Fix Windows gopls check for queue prune test helpers"
type: bug
priority: P2
ownership: local
origin-key: "dva:ci:windows-queue-prune-gopls"
status: todo
severity: medium
discovered-in: "DVA CI 49567890487 gopls Windows check"
discovered-at: 2026-12-16
created: 2026-12-16
---

## Summary

DVA CI run 49567890487의 `gopls check`가 Windows 대상에서 실패했다. 확인된 후보
b9c3ca3d의 `internal/cli/ci_queue_prune_test.go`는 14, 28, 41행에서 `stubQueue`,
35행에서 `exitCodeOf`를 참조한다. 두 함수는 Darwin, Linux, BSD에만 빌드되는
`internal/cli/ci_queue_request_test.go`에 정의되어 Windows에서 보이지 않는다.

최신 확인 기준 develop d8133466에서도 두 파일의 빌드 범위 차이가 유지된다.
후속 변경에서 테스트와 공통 helper의 플랫폼 범위를 일치시키고 Windows를 포함한
gopls 검사와 해당 테스트의 적용 범위를 확인한다. 이 발견은 모니터 관측 작업 중
원격 CI에서 확인했다.

## Reproduction

1. CI run 49567890487의 lint 작업에서 `gopls check` 결과를 확인한다.
2. 해당 후보의 queue prune 테스트와 helper 정의 파일의 빌드 조건을 대조한다.

## Expected vs Actual

- Expected: 지원하는 Windows 빌드 범위에서 테스트 파일의 helper 참조가 해석된다.
- Actual: Windows에서 `stubQueue` 세 곳과 `exitCodeOf` 한 곳이 정의되지 않아
  `gopls check`가 실패한다.

## 소유권 — 이 저장소다

두 테스트 파일과 Windows를 포함한 `gopls` 검사는 DVA 저장소가 소유한다.
