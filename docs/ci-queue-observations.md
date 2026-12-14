# 비동기 CI 요청 조회와 대기시간

기본 조회는 요청 레코드만 읽는다. 프로젝트 설정을 읽지 않고, 상태·lease·작업 트리를 바꾸지 않으며,
기다리지 않는다. 저장소가 아직 없으면 `list`는 빈 목록이다.

`dva ci queue summary`는 보존 중인 요청을 기준으로 대기·실행 수, 대기 프로필과
추정 등급, 마지막 drain 사유별 집계, 대기 연령의 중앙값·95백분위·최댓값을 보여 준다.
시간을 알 수 없거나 미래인 요청은 연령 표본에서 제외하고 별도로 센다. 최근 24시간
접수·종료 수는 삭제되거나 보존 기간이 지난 기록을 포함하지 않는다.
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

`dva ci queue result <요청 ID> --json`은 현재 계정이 제출한 비동기 요청의 단독 실행 결과만 읽는다.
작업을 실행하거나 기다리지 않는다. 성공 응답은 다음 여섯 필드만 제공한다.

| 필드 | 의미 |
|---|---|
| version | 결과 형식 버전 1 |
| request_id, binding | 요청 ID와 저장된 요청 레코드 바이트의 SHA-256 비교값 |
| outcome | succeeded 또는 failed |
| attempt, attempt_id | 완료한 시도 번호와 해당 실행의 영수증 ID |

조회 성공은 종료 코드 0이다. 실패한 실행도 결과를 검증했으면 0이므로 outcome을 확인한다.
알 수 없는 ID는 2(unknown_request), 증거 부족은 2(result_unavailable), 요청 저장소 오류는 5(store_error)다.
결과 조회 실패 시 JSON에는 reason과 exit_code만 남긴다.

상세와 함께 쓰려면 `dva ci queue show <요청 ID> --with-binding --json`의 request_id와 binding을
결과와 대조한다. 동일 레코드를 확인하는 값이며 접근 권한을 부여하지 않는다. 기본 show 출력은 유지한다.
상세에는 계정과 경로 등 로컬 정보가 있으므로 그대로 중계하지 않는다.

macOS와 Linux에서 소유자 전용 디렉터리와 일반 영수증 파일 하나를 확인한다. 요청의 root와
실행 기록의 request.root, head·base, 프로필·하위 프로젝트, 시도 번호와 종료 판정이 일치해야 한다.
대기·실행 중·재대기·합류·건너뜀, 영수증 누락이나 불일치, 시작 전 실패는 확정 결과에서 제외한다.
안전한 영수증 읽기를 제공하지 않는 플랫폼에서도 결과를 반환하지 않는다.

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
