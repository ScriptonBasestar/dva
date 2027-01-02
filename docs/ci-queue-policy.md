# 비동기 대기열 정책

각 CI 프로필에서 검증 의무에 맞춰 설정한다. [기본 대체 조건](ci-queue-backlog.md)을 적용하며
명시한 정책이 우선한다.

```yaml
queue_policy: latest-pending
queue_priority: low
queue_debounce: 10m
queue_max_wait: 1h
```

- `latest-pending`은 실행 중인 a1을 유지하고 아직 시작하지 않은 a2~a4를 a5로 대체한다.
- `latest-only`는 실행 중인 선택 검사에도 중단을 요청한다. 중단해도 안전한 검사에만 쓴다.
- `all`은 서로 다른 커밋을 보존한다. 동일 실행 키는 항상 기존 요청과 결과를 공유한다.

새 정책과 기존 `queue_supersede_pending`은 함께 지정하지 않는다. 교체 정책의 기본 목적은
optional이다. required도 [후속 검증](ci-queue-successor.md)으로 대체할 수 있다. user는 유지한다. [`ci.queue_target`](ci-queue-target.md)을 선언하면
통합 브랜치에 든 커밋을 모든 작업 트리에서 한 묶음으로 본다. 통합 대상이 확인되지 않으면 요청한 커밋이 현재 브랜치
끝일 때 같은 작업 트리에서 같은 브랜치의 조상끼리 묶는다. 통합 전 커밋을 여러 작업 트리에서
묶으려면 명시적 선택 시리즈를 지정한다. 비교 기준, 환경, 프로필, 검사 범위가 다르거나 다른 의무가 합류한 요청은 보존한다.

제출별 `purpose_source`는 호출자가 목적을 지정한 `explicit`, 정책이 채운 `policy`,
둘 다 없는 `unspecified`를 구분한다. 필드가 없는 과거 기록은 미확인이다.
AI가 비동기 제출에서 목적을 생략하면 `agent_queue_purpose_omitted` 경고를 표시한다.
동기 대기 만료 후 인계는 제외한다. 이 경고는 재제출 사유가 아니다.
다음 제출부터 필수 검사는 `--queue-purpose required`, 사용자가 특정한 검사는
`--queue-purpose user`, 대체 가능한 피드백은 `--queue-purpose optional`로 지정한다.
실행 주체와 [제출 계기](ci-queue-purpose.md)는 검증 의무를 결정하지 않는다.

`dva ci full --queue --policy latest-pending`처럼 요청별로 재정의할 수 있다.
`dva ci queue supersede --keep REQUEST_ID --include-running`은 같은 범위의 교체 가능한 조상만 처리한다.
실행 중단은 drain에 요청하며 정리가 끝나야 취소가 확정된다. 이미 끝난 결과는 유지한다.
취소는 성공 증거가 아니다. `--include-running` 생략 시 대기 중인 조상만 처리한다.

우선순위는 urgent, high, normal(기본), low 순이다. 대기 15분마다 high까지만 한 단계 올라가며
같은 등급은 저장소별 실행 기회를 고려한다. `--priority urgent`와 `--no-debounce`는
신규 요청의 묶음 대기를 건너뛴다. 실행 창과 자원 제한은 유지한다.
마지막 변경 후 queue_debounce와 첫 요청 후 queue_max_wait 중 이른 시각부터 검사 대상이다.
두 값을 함께 지정하고 최대 대기는 24시간 이내로 설정한다. 재시도에는 묶음 대기를 적용하지 않는다.

[긴급 실행](ci-queue-aging.md#긴급-실행)에서 중단 여부를 선택한다.

### 집중 시간대의 비동기 heavy 검사

시간표에 `"focus_heavy_workers": 2`를 지정하면 비동기 drain은 집중 시간대에도
heavy 검사 한 건을 자원 입장 정책에 따라 처리한다. 해당 시간대에 시작된 heavy
검사의 전체 worker 수는 이 값으로 제한한다. 값은 0부터 64까지이며 생략하거나
0이면 기존 집중 시간대 heavy 차단을 유지한다. CPU 부하, 스왑 및 메모리 압력
검사는 계속 적용된다. 집중 시간대 이전에 시작한 heavy 검사는 기존 경계를 넘지
않는다. 동기 대기와 직접 실행의 시간표 동작은 바뀌지 않는다.

## CI 환경 파일

기본적으로 Git에서 무시한 파일까지 모든 `env_file` 선언을 CI에 포함한다.
로컬 실행에서만 필요한 선택 파일은 다음처럼 제외할 수 있다.

```yaml
env_file:
  files:
    - {path: .env.example, required: true}
    - {path: .env, include_in_ci: false}
```

`include_in_ci`는 파일별 불리언이다. 필수 파일은 제외할 수 없다.
직접 실행과 하위 프로젝트, 큐 접수와 실행 모두 제외한 파일을 읽거나 요청 키에 넣지 않는다.
일반 실행과 SOPS 선언은 유지한다. OS 환경이나 단계가 직접 여는 파일에는 적용되지 않는다.
구버전은 이 필드를 무시할 수 있으므로 설정을 채택하기 전에 제출기와 실행기를 함께 갱신한다.

## 선택 검사 접수 시 CPU 부하 확인

호출 환경에서 `DVA_CI_OPTIONAL_LOAD_POLICY=skip`을 설정하면 명시적으로
`--queue-purpose optional`을 지정한 새 로컬 heavy 요청에만 `DVA_CI_SCHEDULE`의
비동기 CPU 부하 기준을 적용한다. 기본값은 `queue`다. 기존 요청 합류와 완료 결과가
우선한다. CPU 부하로 생략하면 ID 없이 `state: skipped`, `reason: optional_cpu_load`,
종료 코드 1을 반환한다. 검사 성공이나 추후 실행 예약을 뜻하지 않는다.

필수·사용자 요청, 목적 생략, light, 재실행, 원격 공유 및 동기 대기 인계에는 적용하지 않는다.
설정 오류는 거부한다. CPU 측정 불가, 다른 자원 제약과 시간대 제한은 기존 drain이 판단한다.

## 검사 목적별 우선순위

`DVA_CI_QUEUE_PRIORITY_POLICY=purpose`를 지정한 셸에서 새 요청에 다음 순서를 적용한다.
미설정 시 통합 후 검사는 normal, 그 외 필수 검사는 high, 선택 검사는 low다. 프로필 지정이 우선한다.
`standard`는 기존 [저장소 기본값](#장비별-저장소-기본값)을 따른다.

1. 명시한 `--priority`가 최우선이다. 생략한 로컬 `user` 요청은 모든 모드에서 `high`로 접수한다.
2. `required` 요청은 최소 `high`다. 통합 후 `integrate`는 기본 `normal`이다.
3. 프로필이 선언한 `queue_priority`를 적용한다.
4. `optional`인 `full`과 `audit`은 `low`다. 그 외에는 저장소 기본값을 사용한다.

2·4번의 출처는 `purpose`다. 이 모드에서 CPU 과부하 생략을 켜도 `high`와 `urgent`는
큐에 보존한다. 실행 창과 자원 제한은 그대로 적용한다. 원격 요청은 기존 실행기 지정과
공유 정책을 따른다. 이미 접수한 요청에 합류해도 최초 등급을 유지한다. 직접 urgent로 합류한 대기 요청만 승급한다.

`purpose`로 접수한 요청끼리는 대기 시간에 따라 승급한 뒤 high·normal·low에
각각 4·2·1개의 실행 기회를 배정한다. 비어 있는 등급은 건너뛴다. 보관 기간 내
첫 실행권 획득 시각으로 요청마다 한 번만 집계하며 합류와 재시도는 추가로 세지 않는다.
긴급 등급과 기존 정책 요청의 순번은 유지한다. 이 비율은 세 등급에 모두 대기 요청이
있을 때의 기본 순서다. CPU 시간 할당량은 아니며 자원 입장 조건이 실제 실행을 제한한다.

## 장비별 저장소 기본값

이전 단계에서 등급이 정해지지 않으면 장비의 저장소 설정, normal 순으로 적용한다.

선택 환경 변수 `DVA_CI_QUEUE_POLICY`에 다음 형식의 UTF-8 JSON 파일 절대 경로를 지정한다.

```json
{"version":1,"repositories":{"/work/tools":"high","/work/sandbox":"low"}}
```

키는 심볼릭 링크를 해소한 기본 체크아웃의 절대 경로다. Git 공통 디렉터리가
해당 경로의 `.git`인 연결 작업 트리도 같은 값을 쓴다. 다른 복제본은 별도 지정한다.
값은 `high`, `normal`, `low` 중 하나다. 변수를 설정하면 요청별 우선순위가 있어도
파일 전체를 검증한다. 읽기 오류, 잘못된 버전이나 값, 중복 키, 미지원 필드는 접수를 거절한다.
같은 폴더에 [필수 검사 누적 기본값](ci-queue-backlog.md#장비-기본값)을 따로 둘 수 있다.

`queue list`, `show`, `explain`의 JSON에서 `priority.base`는 시작 등급,
`source`는 request, purpose, profile, repository, default 중 하나다. 출처가 없는 기존 기록은
unknown으로 표시한다. `effective`는 대기 중인 경우에만 조회 시점의 등급을 표시한다.
`queue summary --json`은 대기 건수를 시작 등급(`pending_priorities`), 현재 등급
(`pending_effective_priorities`), 로컬 복제본 ID(`pending_repositories`,
`priority.repository_local_id`와 대응)별로 집계한다.

## 메모리 경고 중 제한 실행

macOS에서 비동기 큐의 light 작업 한 건을 제한적으로 시작하려면 [실행 창](ci-queue-schedule.md)의
`load.allow_light_pressure_recovery`를 켜고 `load.max_warning_light_swap_bytes`를
`max_swap_used_bytes`보다 큰 정수로 지정한다. 새 필드를 지원하는 DVA를 먼저 설치한다.
생략하면 경고 중 스왑 한도 초과 예외는 없다. heavy와 동기 실행에는 적용하지 않는다.

- 실제 drain이 재확인할 때 기본 스왑 한도 이상, 경고 상한 미만에서 메모리 경고만
  관측돼야 한다. 모든 창에서 5분 부하가 light 기준 미만이고 디스크 여유가 30 GiB 이상이어야 한다.
- 같은 창에서 최소 20초에 걸친 세 표본 이상에서 스왑 사용량이 늘지 않고
  `vm_stat`의 누적 Swapouts가 같아야 한다. 측정 실패, 창 전환, 재확인 간격의 두 배를
  넘는 공백은 연속성을 끊는다. 조회와 모의 실행은 이 조건을 미리 충족하지 않는다.
- 조건을 충족하면 다시 후보를 고른다. 임대를 받을 때 실행 중인 다른 자원 작업이 없어야 하며
  작업자 수는 1로 제한한다. 시작 직전에도 다시 확인한다. 정상 상태로 회복하면
  일반 판정이 적용된다. 한 번 실행에 넘긴 관측값은 재사용하지 않는다.
- drain JSON의 `warning_light_request`는 이 예외로 실행을 시도한 요청 ID다.
  상한은 시작 조건이며 실행 도중의 메모리 사용량이나 장비 독점을 보장하지 않는다.
  실행 중 위험 단계 중단과 결과 판정은 기존 규칙을 따른다.
