# 대기 요청별 CPU 부하 비교

`dva ci queue summary --json`과 `--llm`의 `current_host_gate.load_projection`은
[장비 조건](ci-queue-schedule.md)의 같은 시각과 표본으로 두 계산을 비교한다.
대기 요청이 있는 load 시간대에 부하와 스왑을 읽었을 때만 제공한다.
실행 정책, FIFO 순서, 재시도 기록과 자원 임대는 바뀌지 않는다.

- 현재 기준은 `load5 / cpus < max_load5_per_cpu`다.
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
