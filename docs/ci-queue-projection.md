# 대기 요청별 CPU 부하 비교

`dva ci queue summary --json`과 `--llm`의 `current_host_gate.load_projection`은
[장비 조건](ci-queue-schedule.md)의 같은 시각과 표본으로 두 계산을 비교한다.
대기 요청이 있는 load 시간대에 부하와 스왑을 읽었을 때만 제공한다.
실행 정책, FIFO 순서, 재시도 기록과 자원 임대는 바뀌지 않는다.

- 현재 기준은 [비동기 drain의 시작 판정](ci-queue-schedule.md#시작-판정)이다.
  CPU 예외는 현재 기준에만 적용한다.
- 비교 기준은 `load5 + 요청 코어 수 < queue_core_share`다. 5분 부하 평균은
  실제 사용 코어 수와 다르므로 실행 후 부하를 보장하지 않는다. drain이 읽은
  예상치를 우선하고 코어 선언이 없으면 light는 1, heavy는 큐 몫 전체로 계산한다.
  따라서 기본 heavy는 비교 기준에 들지 않는다.
- 각 후보를 독립적으로 계산한다. 합계는 동시에 실행할 수 있는 개수가 아니다.
  창 경계와 실행 한도는 drain과 같은 계산을 쓴다. 체크아웃, 실제 임대 여유,
  실행 직전 연속 표본과 양보 시각은 확인하지 않는다.

`classes`의 light, heavy, unknown별 `outcomes`는 두 기준 모두 충족(`both`),
현재만 충족(`current_only`), 비교 기준만 충족(`share_only`), 두 기준 모두
부하로 보류(`load`) 또는 보류 사유를 센다. 시간 한도나 등급이 불명확하면
`unknown`, 압력 확인이 안 되거나 스왑 한도 이상이면 비교를 생략한다
(`inconclusive` 또는 현재 보류 사유). 압력 진단 원문은 내보내지 않는다.

`oldest_wait_seconds`는 최초 접수 또는 가장 최근 재대기부터의 최장 시간이다.
시각 누락과 미래 시각은 `unknown_wait`에만 센다. `no_recorded_attempt`는
시도 횟수가 0인 건수로, 과거 실행 기회가 몇 번 있었는지는 알 수 없다.

## 예약량과 장비 부하 구분

기존 `outcomes`는 과거 관측과의 비교를 위해 유지한다. 같은 표본의
`classes.<등급>.host_capacity`는 두 조건을 따로 계산한다.

1. 실행 중인 큐 임대가 예약한 코어 수(`reserved_queue_cores`)와 후보의 요청량을
   합쳐 큐 몫을 초과하면 `queue_busy`다. 대기 중인 임대는 예약량에 포함하지 않는다.
   상태 조회 실패나 격리된 임대가 있으면 예약량은 null이며 여유가 있다고 판정하지 않는다.
2. 5분 부하 평균에 후보의 코어 수를 더한 값이 **장비 전체 논리 CPU 수**보다 작고
   창·압력 조건도 맞으면 `fits_estimate`다. 이미 실행 중인 작업의 예약량을 부하에
   다시 더하지 않는다. 예를 들어 20코어에서 큐 몫이 10이고 예약량이 0이면
   기본 heavy는 부하 평균이 10 미만일 때 이 비교를 통과할 수 있다.

`default_core_requests`는 코어 수를 명시하지 않은 대기 건수다.
실제 CPU 사용률, 포인트 잔여량, 다른 작업의 향후 수요는 이 계산으로 알 수 없다.
임대 정보는 별도 시점의 조회값이며 실제 실행 허가에는 쓰지 않는다.

## 반복 보류와 대체 가능성

`pending_history`는 시간대와 관계없이 대기 요청을 집계한다.
`focus_hold_requests`는 실행 시도와 임대 획득 기록이 없고 집중 시간대 또는 그 경계에서
보류된 기록이 있는 요청 수다. 이 중 여러 차례 보류된 건은
`repeated_focus_hold_requests`에 포함된다. 장비 전체가 멈춘 회차는 요청별 보류로 세지 않는다.

`replacement_checks`는 기존 요청별 대체 보호 사유를 집계한다.
`requires_pair_verification`도 후속 요청과의 일치 확인이 필요하다.
[큐 정리](ci-queue-prune.md)의 연령 조건이나 취소 권한은 이 통계로 판단하지 않는다.

## 최근 두 시간의 요청 흐름

`dva ci queue summary --json`과 `--llm`의 `retained_flow`는 조회 시각을 기준으로
최근 한 시간(`last_hour`)과 그 직전 한 시간(`previous_hour`)을 비교한다.
각 구간은 시작 시각을 제외하고 끝 시각을 포함한다. 보존 중인 요청만 세므로 삭제된
기록은 복원할 수 없으며 0은 해당 사건을 관측하지 못했다는 뜻이다.

- `requested`는 최초 등록, `first_claims`는 처리기가 처음 요청을 가져간 시각으로 센다.
  첫 인수까지의 대기는 유효한 두 시각이 있는 요청의 `first_claim_wait_samples`건에서
  밀리초 단위로 계산한다. `first_claim_wait_p50_ms`와 `first_claim_wait_p95_ms`는
  오름차순으로 표본 수에 비율을 곱해 올린 순번의 값이며 표본이 없으면 null이다.
  인수 후 자원 입장 대기나 재시도는 여기에 포함되지 않는다.
- `passed`, `failed`, `cancelled`, `skipped`, `unknown`은 종료 시각과 최종 상태로 센다.
  검사 결과를 비교할 때는 통과와 실패를 따로 보고, 취소나 건너뜀을 처리 성공으로 세지 않는다.
  시각별 모집단이 다르므로 두 시간의 등록·종료 수 차이만으로 실제 대기열 길이를 추정하지 않는다.

## 대기 요청 누적 원인

일반 출력에도 최근 한 시간의 등록·첫 인수·통과·실패·취소·생략·결과 미상 건수를 표시한다.
대기 시간이 한 시간 이상인 요청이 있고 현재 실행 중인 건이 없으며 최근 한 시간 동안
첫 인수와 통과·실패를 관측하지 못했다면 처리기와 보류 사유를 확인하라는 안내를 표시한다.
취소·생략만 있어도 안내는 유지된다. 이 관측만으로 처리기 장애를 확정하지 않는다.

선택 요청의 비교 기준·시리즈·조상 관계·환경 차이에는 각각 점검 방향을 제시한다.
JSON의 `guidance`는 안내가 있을 때만 나오는 설명문 목록이다.
자동화는 원인별 집계와 `retained_flow`를 사용한다. 안내는 대체·취소 허가가 아니다.

`dva ci queue summary --json`에서 대기 중인 요청의 누적 원인을 확인한다.

- `pending_pressure`는 같은 로컬 저장소·상대 경로·프로필·하위 프로젝트·비교 기준을 한 범위로 센다.
  `multi_head_scopes`는 여러 커밋이 쌓인 범위 수다. 범위마다 HEAD별 첫 요청은
  `distinct_heads_within_scopes`, 나머지는 `additional_same_head_requests`에 집계한다.
  식별 정보가 부족하면 `missing_identity`로 분리한다. 실행 환경과 검사 설정까지 비교하지 않으므로
  같은 HEAD여도 중복 제거 가능 여부는 따로 확인한다.
- `pending_pressure.purpose_audit`는 최초 접수 기록이 없거나 목적이 불일치한 건과 에이전트가
  제출한 사용자 지정 요청을 구분한다. `user_via_agent_unknown_trigger`는 `user_via_agent` 중
  제출 계기가 불명인 건수다. 이 집계로 사용자 의사를 추정하거나 보호를 해제하지 않는다.
- `pending_history.cpu_hold_requests`는 실행 전 CPU 부하 보류가 명시된 요청을 한 번씩 센다.
  그중 `cpu_hold_pair_checks`는 후속 요청과의 비교가 필요한 건수다. 다른 보류 이력이나 합류로
  보호되는 요청은 포함하지 않는다. 두 지표 모두 취소 권한이나 실행 결과를 의미하지 않는다.

## 통합 후보와 실행 정체 확인

`dva ci queue list --consolidation --json`의 `integrated_candidates`는 같은 로컬 저장소의
선택 heavy 요청 둘 이상을 포함하는 통합 후보를 제안한다. 기본 체크아웃의 추적 브랜치와
로컬 origin 참조를 사용한다. 기존 프로필과 기준을 유지해 접수 입력과 검사 범위를 다시 확인한다.
기준이 다르면 양쪽에 독립성 선언이 있고 승계한 기준이 고정되지 않은 경우에만 통합 검사로
대체할 수 있다. 후보끼리 중복될 수 있다. 제출 전 원격과 일치하는지 확인하고 한 건씩
제출한 뒤 다시 조회한다. 후보는 예약이나 절감 실적에 포함하지 않는다.
`integrated_scan_incomplete`는 후보 탐색 시간 초과를 뜻한다.

`list --all --json`의 `wait_start`는 이전 요청에서 승계된 대기 시간을 반영한다.
`superseded_by`는 직접 후속 ID다. `summary`의 `retained_flow.heavy_last_hour`는
heavy만 집계한다. 각 기간의 `worker_claims`는 재시도를 포함한 보존된 워커 인수 기록이며
검사 결과는 `passed`와 `failed`로 확인한다. `superseded`는 `cancelled`의 부분집합이다.
한 시간 이상 기다린 heavy가 있고 실행 중인 heavy가 없으며 지난 한 시간 동안 heavy 최초 인수,
워커 인수와 성공·실패 모두 없으면 `heavy_no_claim_or_result_1h` 경고를 낸다.
장비 압박으로도 발생할 수 있다. 후보 필터는 같은 표본과 시간대에서 heavy 메모리 보류만
재사용할 수 있다. 실행 직전 검사와 개별 시간 경계는 유지한다.
