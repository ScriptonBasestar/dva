# 비동기 CI 요청 조회와 대기시간

조회는 대기나 변경 없이 동작한다. 저장소가 없으면 `list`는 빈 목록이다.

`dva ci queue summary`는 보존된 요청의 대기·실행 수, 대기 프로필·추정 등급·마지막 drain 사유별 수,
[장비 조건과 요청 목적](ci-queue-schedule.md#현재-장비-조건-조회)을 표시한다.
대기 시간은 중앙값·95백분위·최댓값과 1시간 미만·1~24시간 미만·24시간 이상으로 집계한다.
미래·미상 시각은 별도 집계한다. 24시간 이상이면 프로필·마지막 사유별로도 센다.
대기 중 24시간 이상인 건이 있거나 대기 중이고 최근 24시간 접수가 종료보다 많으면 경고한다.
삭제·만료분은 제외하며 접수·종료가 모두 없으면 관측 없음이다. 차이만으로 처리량 추세를 단정하지 않는다.

`dva ci queue explain <요청 ID>`는 마지막 drain 판단과 대기 요청의 현재 시간대 관측
(`current_window`, 저장된 추정치 기준)을 구분한다. 정책·추정치 미상은 `unavailable`,
`open`도 입장을 보장하지 않는다. `current_eligibility`는 평가하지 않는다.
보류(`held`)일 때만 `current_window.reason_group`에 현재 사유를 이력과 같은 분류로 표시한다.
`mode`는 시간대 정책이다. 예를 들어 `load` 시간대에도 스왑 한도로 보류될 수 있다.
시간대는 `dva ci queue window`, 전체 기록은 `dva ci queue show`로 본다.

JSON의 `drain_history`는 최근 20행을 연속된 사유 분류별로 묶는다.
`debounce`는 변경을 묶기 위해 실행을 보류한 기록이다. 현재 장비 부하나 남은 대기 시간을 뜻하지 않는다.
`count`는 관측 횟수, `observed_span_ms`는 공백을 포함한 첫·끝 관측 간격으로 차단 시간이 아니다.
단일 관측·시작 미상·시계 역행은 간격을, 기록이 없으면 배열을 생략한다.

- `dva ci queue list`: `pending`·`running`을 접수순으로 표시한다. `--all`은 종료 건도 포함한다.
  JSON의 `last_drain_group`은 마지막 drain 사유의 summary 분류다(사유 없음은 `unobserved`).
  성공 0, 저장소 오류 5.
- `dva ci queue show <요청 ID>`: 한 요청의 상태, 까닭, receipt, 시도와 drain 기록(까닭과,
  있으면 512바이트까지의 `detail`)을 보인다.
  작업 트리가 회수된 요청도 ID로 찾는다. 요청 결과와 관계없이 0이고, 없는 ID는
  `unknown_request`(2), 저장소 오류는 5다.

JSON 레코드의 `retry_queued_at`으로 [재시도 실행 순서](ci-queue-drain.md#재시도-순서)를 확인한다.

`list --all --json`의 대기 지표

- `live_joins`는 같은 키의 대기·실행 요청에 추가 합류한 횟수다. 측정된 요청의 합류 비율은
  합류 수 / (요청 수 + 합류 수)다. 종료 결과 조회·동기 공유·Pipechain 영수증 재사용은 제외한다.
  절약한 시간이나 원격 빌드 수는 알 수 없다.
- `first_claim_wait_ms`는 접수부터 첫 lease 확보(`running`)까지 실행 창 대기를 포함한 밀리초다.
  재시도·재대기에도 유지하며 첫 확보 전이나 시계 역행 시 생략한다.
  `show`의 `requested_at`과 `first_claimed_at`으로 확인한다.
- 도입 전 두 지표의 누락을 0으로 세지 않는다. 같은 기간·프로필의 보존분과 대기 수도 함께 비교한다.

## 한 요청의 종료 결과 확인

보존 기록이 있는 요청의 진단에는 [JUnit 원본 대조와 사례 수 요약](ci-queue-junit.md)도 포함된다.

`dva ci queue result <요청 ID> --json`은 현재 계정의 단독 실행 결과만 읽는다.
기본 응답은 version(1), request_id, binding(저장된 요청 바이트의 SHA-256), outcome(succeeded/failed),
attempt(시도 번호), attempt_id(영수증 ID) 여섯 필드다. `queue show <요청 ID> --with-binding --json`의
request_id·binding과 대조한다. 비교값은 권한을 부여하지 않는다. 기본 show는 그대로이며 상세의 계정·경로는 중계하지 않는다.

[표준 CI 증거 조회](ci-queue-standard-result.md)는 선택형 버전 3 응답이다.

`--diagnostics`는 버전 2로 미검증 단계 수(`unverified_steps`)와 그 외 실패·시간 초과 수(`other_failed_steps`)를
추가한다. 두 수 모두 양수일 수 있다. 네이티브 단계에 `unverified_exit_codes: [3, 4]`처럼 1~123의
서로 다른 정수를 선언한다(OCI·`child_ci` 제외). 해당 종료만 영수증에 `unverified_exit_code`를 남기며
실패 판정은 유지한다. 과거 기록에서 추정하지 않는다.

조회 성공은 0이며 실행 판정은 outcome으로 확인한다. 오류는 reason·exit_code만 반환한다.
알 수 없는 ID(unknown_request)와 증거 부족(result_unavailable)은 2, 저장소 오류(store_error)는 5다.

macOS·Linux에서 소유자 전용 디렉터리의 일반 영수증 하나와 요청의 ID·root·head·base·프로필·하위 프로젝트·
시도 번호·판정이 일치해야 한다. 대기·실행 중·재대기·합류·건너뜀·시작 전 실패, 영수증 누락·불일치,
안전한 읽기를 지원하지 않는 플랫폼은 제외한다.

## 대기 중인 커밋 비교

`dva ci queue list --review --json`의 `review`는 대기 건의 복제본 ID(`repository_local_id`)와
추정 등급(`estimated_class`), `--all` 시 종료 건의 `finished_at`을 제공한다.
미기록 값은 생략하며 등급은 실행할 커밋에서 재확인한다.
같은 사용자·저장소·작업 트리([target 묶음](ci-queue-target.md) 제외)·상대 경로·설정 경로·프로필·하위 프로젝트·비교 기준에서
아직 처리 이력이 없는 일반 대기 요청끼리 비교한다. `--fresh` 요청은 제외한다.
가장 최근 요청과 커밋이 다르고 환경 파일 기록이 같으면 `newer_request_id`와
로컬 Git 이력에서 확인한 `relation`을 표시한다.

- `ancestor`는 이전 커밋이 새 커밋의 조상이라는 뜻이다. 커밋별 증거가 필요할 수 있어
  조회는 요청 상태를 바꾸지 않는다.
- `not_proven`은 현재 이력에서 조상 관계를 확인하지 못한 경우다. 얕은 복제도 확인한다.
- `unknown`은 객체가 없거나 Git 조회가 실패한 경우다. 전체 조회 시간 한도 5초를 넘긴
  비교도 여기에 포함한다. 원격에서 객체를 받아오지 않는다.

큐 처리기가 자원을 확보하기 전에 `load_high`로 멈추면 개별 대기 요청에 시도 기록이
없을 수 있다. 처리 결과의 `detail`에서 스왑 사용량, 부하 한도 또는 측정 오류를 확인한다.
모든 창에서 스왑 한도를 확인한다. [장치 압박 확인 옵션](ci-queue-schedule.md)을 켜면
현재 압박이 없는 light는 한도 이상에서도 진행할 수 있다. CPU 부하 한도는 `load` 창에 적용한다.

## 프로필별 이전 요청 대체

### 대기 시간 만료

`ci.profiles.<이름>.queue_expire_after`는 기본적으로 설정하지 않는다.
`purpose: feedback`이고 fresh가 아닌 프로필에 양수 Go duration을 최대
`720h`까지 지정하면 접수 시점에 값을 요청에 고정한다. 만료는 별도의
`dva ci queue drain`이 실행될 때 처리하며 호스트 부하로 작업을 시작할 수 없는
경우에도 처리한다. 요청의 접수 시간과 고정된 기간을 비교한다.

작업 트리의 로컬 브랜치 HEAD를 암묵적으로 요청한 건 중 소유자가 같고,
합류·클레임·실행 이력이 없고 drain 판단이 없거나 집중 시간대·경계·묶음 대기만 기록된 건에 적용한다.
명시적 로컬 `optional` 요청은 [정리 기준](ci-queue-prune.md)의 실행 전 자원 보류도 허용한다.
별도 만료 기간을 선언하지 않은 요청은 자동으로 취소하지 않는다.
이 저장소에서는 편집용 `dev`에만 `24h`를 설정한다. 명시적인
`--head`, `--fresh`, `--rerun`, release 프로필과 과거 기록은 유지한다.
취소된 건은 `reason: expired`와 종료 시각을 남기며 성공 증거가 아니다.
만료는 검사 실행 시간 제한이 아니고 `DVA_DEADLINE`과 독립적이다.
설정을 바꿔도 이미 접수된 요청의 기간은 바뀌지 않는다.

`ci.profiles.<이름>.queue_supersede_pending`의 기본값은 `false`다. 이 저장소에서는
편집 중 정적 검사인 `dev`에만 켠다. 각 커밋의 검증 결과가 필요한 프로필은 끈 채로 둔다.

같은 로컬 브랜치에서 `dva ci dev --queue`로 새 요청을 저장한 뒤, 동일한 비교 범위에
있는 이전 요청 중 조상 관계가 확인된 건만 `cancelled`로 바꾼다. 양쪽 모두 접수 시점부터
대체를 허용해야 한다. `queue show`의 `replacement`를 본다.
취소된 요청은 `reason: superseded`와 `cancel_detail`에 후속 요청 ID를 남기며 통과 증거가
되지 않는다. 이전 SHA 고정은 `--queue-purpose required --policy all`로 제출한다.

target 묶음 밖의 분리된 HEAD와 `--head`, 기존 기록, `--fresh`, `--rerun`, 동기 대기 후 넘긴 요청,
합류·처리 이력은 보존한다. 양쪽 모두 optional이면 실행 전 집중 시간대 보류만 예외다. Git 조회는 잠금 밖에서 하고
취소 직전 잠금 안에서 두 요청을 다시 대조한다. 조회가 불확실하거나 상태가 바뀌면
기존 요청을 유지한다. 이미 저장한 새 요청은 대체 처리에 실패해도 남는다.

필수·사용자 지정 검사의 보호와 작업 트리 간 선택 검사 대체는
[검증 목적과 대체 범위](ci-queue-purpose.md)를 따른다.

## 프로필별 측정 범위

아래 명령은 같은 프로필에 대해 보관 중인 요청 수, 합류 횟수가 기록된 요청 수,
합류 횟수 합, 첫 자원 확보까지의 대기시간 표본 수와 평균을 보여준다.
표본이 없으면 해당 합계나 평균은 `null`이다.

```sh
dva ci queue list --all --json | jq '
  .requests | group_by(.profile) | map(
    [.[].live_joins | numbers] as $joins |
    [.[].first_claim_wait_ms | numbers] as $waits |
    {profile: .[0].profile, requests: length,
     pending: map(select(.state == "pending")) | length,
     observed: $joins | length, joins: $joins | add,
     claimed: $waits | length,
     mean_wait_ms: ($waits | if length > 0 then add / length else null end)})'
```
