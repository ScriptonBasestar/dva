---
id: ISSUE-635
title: "CI 대기열 재시도가 다음 예약 실행의 새 요청보다 앞선다"
type: bug
priority: P1
origin-key: "ci-queue/retry-order-across-drains"
status: done
ownership: local
severity: medium
discovered-in: "2026-12-11 mst managed queue 2nd scheduled run"
discovered-at: 2026-12-11
created: 2026-12-11
resolution: fixed
resolved-at: 2026-12-15T14:20:40Z
resolution-summary: "Resolved as fixed."
---

## Summary

2026-12-11 `mst`에서 DVA `e1e41265c398cae065d8af04fa4a1ee214e45baa`의 두 번째 예약은
이전 `full` 요청 `20261206T180554Z-8f63e348`을 21:46:24 KST에 시작했다.
22:16:30 KST에 30분 실행 제한으로 `timed_out`을 기록했고, 해당 요청은 시도 1회인
`pending`으로 돌아갔다. 같은 drain은 `load_high`를 반환했다. 뒤의 Workbook 요청
`20261211T112407Z-f7f1ab88`은 시도 0회인 `pending`이었다. 호스트의 `max_attempts`는 3이다.

`internal/cirun/request_store_drain.go`는 상한까지 같은 ID로 재시도한다.
`internal/cirun/drain_candidate.go`는 같은 drain에서 방금 재대기한 ID를 제외한다.
다음 예약 실행에서는 `internal/cirun/drain.go`가 원래 요청 시각 순서를 다시 사용한다.
drain이 검사 한 개 뒤에 자원 한도로 끝나면 이전 요청이 여러 예약을 연속으로 사용할 수 있다.

재대기 시각을 요청 상태와 함께 기록하고, 실행과 dry-run에서 그 시각을 반영한 FIFO를
사용하는 설계를 검토한다. 최초 요청 시각은 단일 실행 결합과 감사에 계속 사용한다.
재시도 상한, timeout 영수증, 자원 판정, lease 및 quarantine은 기존 계약을 따른다.

## Reproduction

1. 같은 창에서 실행 가능한 두 요청을 차례로 등록한다.
2. 첫 요청이 실행 제한에 도달하고, 부하 한도로 drain이 다음 요청 전에 끝나는 조건을 만든다.
3. 새 drain에서 재대기한 요청과 뒤에 접수된 요청의 실행 순서를 확인한다.

## Expected vs Actual

- Expected: 먼저 대기 중이던 실행 가능 요청 뒤에 재시도 요청을 놓는다.
- Actual: 새 drain은 재시도를 최초 요청 시각으로 정렬하므로 이전 요청이 먼저 선택된다.

## 소유권 — 이 저장소다

DVA가 로컬 요청의 재대기 상태와 다음 실행 순서를 관리한다. 호스트 정책은 실행 기회와
자원 상한을 결정한다.

## 수정 및 검증 근거

`dac43ca9`에서 재대기 시각 기록과 순서 계산을 반영했다. 현재 실행과 dry-run은
`internal/cirun/drain.go`의 `orderPending`을 사용한다. 기존
`TestRetryQueueOrderPersistsAcrossStoreReopen`은 재대기 시각을 저장한 뒤 저장소를
다시 열어 먼저 대기한 요청이 재시도보다 앞서는지 확인한다.
2026-12-15 카드 정리에서는 구현과 시험 코드를 확인했으며 시험은 실행하지 않았다.
