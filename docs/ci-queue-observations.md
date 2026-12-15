# 비동기 CI 요청 조회와 대기시간

기본 조회는 요청 레코드만 읽는다. 프로젝트 설정을 읽지 않고, 상태·lease·작업 트리를 바꾸지 않으며,
기다리지 않는다. 저장소가 아직 없으면 `list`는 빈 목록이다.

`dva ci queue summary`는 보존 중인 요청을 기준으로 대기·실행 수, 대기 프로필과
추정 등급, 마지막 drain 사유별 집계, 대기 연령의 중앙값·95백분위·최댓값을 보여 준다.
시간을 알 수 없거나 미래인 요청은 연령 표본에서 제외하고 별도로 센다. 최근 24시간
접수·종료 수는 삭제되거나 보존 기간이 지난 기록을 포함하지 않는다.
대기는 1시간 미만, 1시간 이상 24시간 미만, 24시간 이상과 시간 미상으로 구분한다.
24시간 이상 대기한 요청은 프로필과 마지막 drain 사유별로도 집계한다.
대기가 있을 때 24시간 이상 대기하거나 최근 24시간 보존 기록의 접수 수가 종료 수보다
많으면 경고한다. 최근 24시간에 접수·종료 기록이 없을 때는 관측 없음으로 구분한다.
보존 기록은 전체 이력이 아니므로 접수·종료 수 차이만으로 처리량 추세를 확정하지 않는다.
`dva ci queue explain <요청 ID>`는 한 요청의 마지막 drain 결정을 요약한다.
이 사유는 기록된 과거의 판단이다. 현재 실행 가능 여부는 별도로 평가하지 않으며,
시간대 확인은 `dva ci queue window`, 전체 기록은 `dva ci queue show`를 사용한다.
두 명령은 `--json`을 지원하며 요청을 변경하거나 실행하지 않는다.

- `dva ci queue list [--all]`: 살아 있는 요청(`pending`·`running`)을 최초 요청 순서로, 각 요청의
  마지막 drain 까닭과 함께 보인다. `--all`은 끝난 요청도 보인다. 종료 코드 0, 저장소 오류는 5.
- `dva ci queue show <요청 ID>`: 한 요청의 상태, 까닭, receipt, 시도와 drain 기록(까닭과,
  있으면 512바이트까지의 `detail`)을 보인다.
  작업 트리가 회수된 요청도 ID로 찾는다. 요청 결과와 관계없이 0이고, 없는 ID는
  `unknown_request`(2), 저장소 오류는 5다.

JSON 레코드의 `retry_queued_at`으로 [재시도 실행 순서](ci-queue-drain.md#재시도-순서)를 확인한다.

`dva ci queue list --all --json`에서 비동기 큐의 요청 합류와 최초 대기시간을 확인한다.

- `live_joins`는 같은 키의 대기·실행 중 요청에 추가로 합류한 횟수다. 측정값이 있는
  요청만 모아 합류 횟수 합을 (요청 수 + 합류 횟수 합)으로 나누면 해당 요청들의
  합류 비율이다. 종료 결과 조회, 동기 실행 공유, Pipechain 영수증 재사용은 제외한다.
  이 비율만으로 실제 절약한 실행 시간이나 원격 빌드 수를 알 수 없다.
- `first_claim_wait_ms`는 접수부터 첫 lease를 확보해 `running`으로 바뀔 때까지의
  밀리초다. 실행 창 대기도 포함한다. 재대기·재시도 때 갱신하지 않는다. `show`에서는
  `requested_at`과 `first_claimed_at`으로 확인한다. 처음 자원을 받기 전이거나 시계가
  역행하면 대기시간은 생략한다.
- 측정 도입 전 요청은 두 지표가 없다. 누락을 0으로 세지 않는다. 보관된 요청만
  조회하므로 비교할 때 같은 기간과 프로필을 선택하고 아직 대기 중인 수도 함께 본다.


## 한 요청의 종료 결과 확인

`dva ci queue result <요청 ID> --json`은 현재 계정의 단독 실행 결과만 읽는다.
기본 응답은 version(1), request_id, binding(저장된 요청 바이트의 SHA-256), outcome(succeeded/failed),
attempt(시도 번호), attempt_id(영수증 ID) 여섯 필드다. `queue show <요청 ID> --with-binding --json`의
request_id·binding과 대조한다. 비교값은 권한을 부여하지 않는다. 기본 show는 그대로이며 상세의 계정·경로는 중계하지 않는다.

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

`dva ci queue list --review --json`은 대기 요청의 `review.estimated_class`에
마지막으로 확인한 자원 등급을 표시한다. 실행 시점에는 해당 커밋의 설정을 다시 확인한다.
같은 사용자·저장소·작업 트리·상대 경로·설정 경로·프로필·하위 프로젝트·비교 기준에서
아직 처리 이력이 없는 일반 대기 요청끼리 비교한다. `--fresh` 요청은 제외한다.
가장 최근 요청과 커밋이 다르고 환경 파일 기록이 같으면 `newer_request_id`와
로컬 Git 이력에서 확인한 `relation`을 표시한다.

- `ancestor`는 이전 커밋이 새 커밋의 조상이라는 뜻이다. 커밋별 증거가 필요할 수 있어
  조회 자체는 요청을 취소하거나 성공으로 처리하지 않는다.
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
합류·클레임·실행 이력이 없고 drain 판단이 없거나 집중 시간대 대기만 기록된 건에 적용한다.
이 저장소에서는 편집용 `dev`에만 `24h`를 설정한다. 명시적인
`--head`, `--fresh`, `--rerun`, release 프로필과 과거 기록은 유지한다.
취소된 건은 `reason: expired`와 종료 시각을 남기며 성공 증거가 아니다.
만료는 검사 실행 시간 제한이 아니고 `DVA_DEADLINE`과 독립적이다.
설정을 바꿔도 이미 접수된 요청의 기간은 바뀌지 않는다.

`ci.profiles.<이름>.queue_supersede_pending`의 기본값은 `false`다. 이 저장소에서는
편집 중 정적 검사인 `dev`에만 켠다. 각 커밋의 검증 결과가 필요한 프로필은 끈 채로 둔다.

같은 로컬 브랜치에서 `dva ci dev --queue`로 새 요청을 저장한 뒤, 동일한 비교 범위에
있는 이전 요청 중 조상 관계가 확인된 건만 `cancelled`로 바꾼다. 양쪽 모두 접수 시점부터
대체를 허용해야 한다. `queue show`의 `supersede_branch`에서 브랜치를 확인할 수 있다.
취소된 요청은 `reason: superseded`와 `cancel_detail`에 후속 요청 ID를 남기며 통과 증거가
되지 않는다. 이전 커밋의 검사가 필요하면 `--head`로 해당 커밋을 명시한다.

기존 기록, 분리된 HEAD, `--head`, `--fresh`, `--rerun`, 동기 대기 후 넘긴 요청,
다른 요청이 합류한 건과 처리 이력이 있는 건은 보존한다. Git 조회는 잠금 밖에서 하고
취소 직전 잠금 안에서 두 요청을 다시 대조한다. 조회가 불확실하거나 상태가 바뀌면
기존 요청을 유지한다. 이미 저장한 새 요청은 대체 처리에 실패해도 남는다.

## 비동기 요청의 검증 목적과 대체 범위

`--queue-purpose required`(필수)와 `--queue-purpose user`(사용자 지정)는
프로필의 자동 만료와 대체를 막는다. `optional`은 선택 검사다. 목적을 생략하면
기존 프로필 정책을 유지한다. 생략한 과거 요청을 선택 검사로 추정하지 않는다.
접수와 목록·상세 JSON의 `queue_purpose`, `queue_series`는 최초 접수 값을 나타낸다.
실행 키는 바뀌지 않는다. 같은 키로 합류한 요청은 원래 목적과 무관하게 자동 정리하지 않는다.

위의 일반적인 고정 커밋 보존 규칙에는 명시적으로 대체를 요청한 경우만 예외가 있다.
저장소가 `purpose: feedback`과 `queue_supersede_pending: true`를 함께 선언하고
호출자가 `--queue --head <전체 SHA> --queue-purpose optional --queue-series <이름>`을
함께 지정하면 같은 Git 공통 디렉터리의 다른 작업 트리에서도 같은 이름의 선택 검사끼리
대체할 수 있다. 이름은 같은 검증 의무를 공유하는 작업 단위마다 고유하게 정한다.
영문·숫자로 시작하는 1~64자의 영문·숫자·점·밑줄·하이픈만 쓰며 비밀값을 넣지 않는다.

추적 파일은 지정한 커밋과 일치해야 한다. fresh·rerun·동기 대기는 허용하지 않는다.
소유자, 프로필, 하위 프로젝트, 상대 경로, 설정 경로, 비교 기준, 객체 형식과 환경 입력이
같아야 한다. 명시한 시리즈에서만 실행 전 집중 시간대 보류를 미시도로 인정하며 그 밖의
판단 이력은 보존한다. 합류·실행 이력, 조상 관계와 잠금 안 재검사는 그대로 적용한다.
대체된 요청은 성공이 아닌 `cancelled`로 남는다. `list --review`의 비교는 기존대로
작업 트리별이므로 별도 트리 간 대체 결과는 `show`의 취소 사유에서 확인한다.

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
