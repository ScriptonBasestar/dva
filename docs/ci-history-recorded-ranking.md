# 기록된 단계 시간 순위

`dva ci history`의 `recorded_duration_ranking`은 한 실행에서 종료된 단계의
기록 시간 상위 다섯 개를 내림차순으로 표시한다. 동률은 기록 순서를 유지한다.
이 시간은 단계 배정부터 완료까지의 경과이며,
`reuse_disposition`이 `reused`면 검사 실행이 아닌 재사용 조회 시간이다. `unknown`은
실제 실행 여부를 증명하지 않는다. 원본 실행 ID가 있으면 함께 표시한다.

미완료 단계는 순위에 넣지 않는다. 성공·실패 등 상태를 유지하며, 서로 다른 실행의
시간을 비교하거나 단계 시간의 합을 전체 경과 시간이라고 주장하지 않는다.
`slowest_steps`는 실제 실행으로 명시된 단계만 포함하는 기존 순위다.

## 하위 검사 비용과 목표 시간

`dva ci stats --profile commit --since 7d --limit 100 --target-duration 30s --summary --max-rows 3`으로
성공 시간 표본에서 목표를 초과한 건수와 분모를 확인한다. 양수인 조회 기준을 지정할 때만
`duration_goal`이 생긴다. 목표와 같은 값은 초과에 포함하지 않는다. `warn_after`,
실행 제한, 검사 결과와 큐 정책은 바뀌지 않는다. 시작하지 못한 요청은 입장 결과에서 확인한다.

성공한 실행에서 조건 판정이 명시적으로 거짓인 단계는 별도 구성으로 묶고 해당 단계 실행 시간은
집계하지 않는다. 전체 경과에는 판정 시간이 포함된다. 실행된 단계가 없거나 선행 실패로
건너뛴 단계가 있으면 성공 시간 표본에서 제외한다.

[Native 단계](ci-native-stages.md)를 기록한 실행은 기존 성공 통계 대상 안에서 다음과 같이 집계한다.

- `native_stage_costs.ranking`은 상위 단계와 하위 검사 이름별 누적 시간순이다. `count`는
  호출 수, `runs`는 해당 검사가 관측된 실행 수다. `peak_run_id`로 가장 오래 걸린 호출을 추적한다.
  누적 시간이 표현 범위를 넘으면 `overflow`를 표시한다. 중첩·병렬 실행은 시간이 겹칠 수 있다.
- `observed_groups[].observed_stage_mixes`는 같은 구성 안에서 상위 단계별 worker 예산과
  관측된 하위 검사 이름·횟수가 같은 표본을 묶는다. 호출 순서는 무시하고 실행 전체의
  경과 시간 분포를 표시한다. 실제 선택 목록과 입력의 동일성은 별도로 확인한다.
- `native_stage_costs.excluded_runs`는 이벤트 부재·부분 수집·불완전한 호출 등으로
  하위 비용을 계산할 수 없는 실행을 센다. 상위 통계는 유지한다. 계측이 전혀 없는 검사는
  관측할 수 없다. 실패·취소는 실행 상태 및 개별 기록에서 확인한다.

## 통계 요약과 필드 선택

에이전트 기본값과 `--llm`은 `dva-ci-stats-summary/1`을 한 줄로 출력한다.
`--summary`도 같은 정보를 제공한다. `--max-rows`는 하위 검사 순위만 제한하고
집계 표본은 유지한다. `native_stage_costs.omitted_ranking`은 생략된 순위 수다.
`admission_counts`는 입장 결과별 시도 수이며 `omitted`에는 생략한 상세 그룹 수가 있다.
구성별 시간 분포와 자원 상세가 필요할 때만 `--json --compact`로 전체 통계를 읽는다.

`dva ci stats --profile commit --target-duration 30s --fields selected,status_counts,duration_goal`
은 지정한 키만 JSON으로 반환한다. `--help`에 있는 최상위 이름만 중복 없이 지정한다.
목표가 없을 때 요청한 `duration_goal`은 null이다. 필드 선택은 누락된 상태나 성공을
증명하지 않는다. 순위를 선택하면 현재 요약 한도를 따르며 전체 순위는 `--full`로 요청한다.
