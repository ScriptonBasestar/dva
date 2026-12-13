# 비동기 CI 요청 조회와 대기시간

둘 다 요청 레코드만 읽는다. 프로젝트 설정을 읽지 않고, 상태·lease·작업 트리를 바꾸지 않으며,
기다리지 않는다. 저장소가 아직 없으면 `list`는 빈 목록이다.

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
