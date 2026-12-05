# CI 대기열 (`dva ci --queue --wait`)

`dva ci <profile> --queue --wait <max>`는 실행 창(window)이 열리고, 같은 root를 쓰는 다른
실행이 끝날 때까지 최대 `<max>` 동안 기다렸다가 실행한다. 같은 요청이 동시에 여러 개 오면
한 번만 실행하고 모든 요청이 그 결과를 받는다. 같은 저장소의 다른 worktree에서 온 요청도
마찬가지다. 여러 에이전트 세션이 같은 검사를 요청하는 경우를 위한 명시적 opt-in이며, 플래그
없는 `dva ci`는 [CI 프로필](53-ci-profiles.md)대로 기다리지 않는다.

`--wait` 없는 `--queue`는 요청만 맡기고 요청 ID를 받아 끝난다. 실패한 결과를 다시 돌리려면
`--rerun`, 맡긴 요청은 `dva ci queue list`와 `dva ci queue show <요청 ID>`로 본다.
[비동기 CI 요청](ci-queue-requests.md)을 본다.

## 전제

- 프로필이 `admission`과 그 `wait_timeout`을 선언하고 `DVA_RESOURCE_POLICY`가 설정되어
  있어야 한다. 대기열로 실행하는 모든 run은 [로컬 자원 입장](ci-resource-admission.md)의
  host lease도 기다린다. `when-policy-configured` 프로필이라도 정책이 없으면 거부한다.
- 실행 창 파일이 있어야 한다: `--schedule <절대 경로>`, 없으면 `DVA_CI_SCHEDULE`.
- 다른 `dva ci` 실행 안(nested)과 composition child에서는 거부한다. 부모가 자식을 기다리는
  동안 자식이 부모를 기다리는 교착을 막기 위해서다.
- `--lookup`, `--dry-run`, `--plan`, `--static-only`, `--project`와 함께 쓸 수 없다. `--wait`는
  양수 duration(예: `30m`)이어야 하고, `--schedule`은 `--queue --wait`에만 쓴다.

## 실행 창 (schedule)

devenv ADR-0013의 시간대별 실행 규칙을 담은 JSON 파일이다. 자원 정책 파일과 같은 검사를
거친다(절대 경로, symlink 아님, 현재 사용자 소유 일반 파일, 64KiB 이하). 모르는 필드나
값이 둘 이상이면 거부한다.

```json
{
  "version": 1,
  "timezone": "Asia/Seoul",
  "windows": [
    {"start": "02:00", "end": "08:00", "mode": "open"},
    {"start": "08:00", "end": "09:00", "mode": "load"},
    {"start": "09:00", "end": "16:00", "mode": "focus"},
    {"start": "16:00", "end": "02:00", "mode": "load"}
  ],
  "load": {"max_load5_per_cpu": 0.25, "max_swap_used_bytes": 8589934592},
  "grace": "5s",
  "min_wait": "1m",
  "try_wait": "30s",
  "retry_interval": "1m",
  "watchdog_interval": "10s",
  "retention": "168h",
  "max_attempts": 3
}
```

- 창은 하루의 모든 분을 정확히 한 번 덮어야 하고 `focus` 창이 하나 이상 있어야 한다. 시작은
  포함, 끝은 제외이며 끝이 시작보다 이르면 다음 날로 이어진다. 시간대 데이터는 바이너리에
  들어 있다. 일광 절약 시간에 두 번 오는 시각은 앞의 것, 건너뛰는 시각은 건너뛴 구간의 끝이다.
- `grace`는 2.75s 이상, `watchdog_interval`은 30s 이하, `try_wait`는 자원 정책
  `aging_interval`보다 2s 이상 짧아야 한다. `min_wait`·`retry_interval`·`retention`·
  `max_attempts`는 비동기 대기열이 쓰지만 여기서도 같이 검사해 두 경로가 같은 파일만 받는다.

시작 판정(시작 시점에만 본다):

| 조건 | 결과 |
|------|------|
| heavy 요청이 `focus` 창 안 | 보류 |
| heavy 요청의 지금 + 유효 한도가 다음 `focus` 시작을 넘음 | 보류 |
| 호스트 부하를 읽을 수 없음 | 보류 |
| swap 사용량 ≥ `max_swap_used_bytes` (모든 창) | 보류 |
| `load` 창에서 5분 load / CPU 수 ≥ `max_load5_per_cpu` (모든 class) | 보류 |
| 그 밖 | 시작 |

유효 한도는 admission `wait_timeout` + 프로필 `timeout` + `grace`다. heavy 요청은 지금부터
max(`--wait`, 7일) 안의 어느 시작 시각에서도 다음 `focus` 창 전까지 유효 한도를 채울 수 없으면
기다리지 않고 바로 거부한다. 이미 시작된 비-`focus` 구간은 지금부터 센다. 시간은 실제 시간이라
일광 절약 시간이 끝나는 밤은 한 시간 길다. 오류는 "cannot start before its wait ends"다. light 요청은 `focus` 창에서도 시작한다. 보류된 요청은 30초마다 다시 판정하며, root 차례를 받은 직후에도 한 번 더
판정한다.

## 같은 요청의 공유 (single-flight)

요청 키(v2)는 아래 값을 담은 JSON 배열의 sha256이며 출력의 `queue.key`로 보인다.

`["v2", Git common dir, worktree 안 root 상대 경로, subproject, 프로필, HEAD, worktree 안
config 상대 경로, [[env_file 위치, 존재 여부, 내용 sha256], ...], fresh]`

작업 트리가 dirty이면 Git 입력 digest를 `"dirty:<digest>"`로 덧붙여 clean 요청과 섞이지
않게 한다. root의 절대 경로는 키에 없으므로, 같은 저장소·같은 HEAD의 다른 worktree는 같은
키를 갖는다. 키가 같은 요청은 호스트 전체의 flight 락 하나를 두고 줄을 선다.

1. 처음 락을 잡은 요청(leader)이 기록을 `pending`으로 쓰고 실행 창과 root 차례를 기다린 뒤
   프로필을 실행한다.
2. 상태가 `succeeded`나 `failed`이고 receipt `attestation.commit`이 키의 HEAD와 같으면 기록을
   `done`(receipt 절대 경로, 해석된 프로필 digest)으로 바꾸고 락을 놓는다. HEAD가 옮겨가 다른
   커밋을 실행했으면 `pending`으로 둔다. 기록을 못 쓰면 경고만 내고, 기다리던 요청이 직접 실행한다.
3. 기다리던 요청은 락을 잡은 뒤 아래를 모두 만족할 때만 그 결과를 자기 결과로 받는다(joined).
   - 기록이 `done`이고 해석된 프로필 정의 digest가 같다.
   - receipt의 ID·프로필·subproject·fresh가 맞고 상태가 `succeeded`나 `failed`이다.
   - receipt가 이 요청이 도착한 뒤에 끝났다. 먼저 끝난 실행은 이 요청을 위한 것이 아니다.
   - attestation이 있고 실행 전후 digest가 같으며, 받는 시점에 이 root에서 다시 잰 digest와도
     같다.
   - 받는 시점에 이 요청의 키를 다시 만들어도 같다. 기다리는 사이 `env_file` 내용이나 HEAD가
     바뀌었으면 합류하지 않는다.
   - receipt `attestation.commit`이 다시 만든 키의 HEAD와 같다(지문은 root 하위 트리만 잰다).
4. 하나라도 어긋나면(leader가 죽어 `pending`이 남음, timeout·취소·`skipped`·`stale`, 그 사이 입력
   변경) 그 요청이 새 leader가 되어 직접 실행한다. 그래서 모든 step이 건너뛰어진 실행은 공유되지
   않고 요청마다 따로 돈다.

joined 요청은 leader의 report와 같은 종료 코드를 돌려주고 새 receipt를 쓰지 않는다. 출력의
`queue` 필드(`role`: `leader`/`joined`, `waited`, `key`)로 구분한다. 텍스트 출력은 `queue <role>
after <waited> key <key>`, `--json`은 `queue` 객체다. 이 필드는 명령 출력에만 있고 receipt에는 없다. Git 밖 root처럼 attestation을 낼 수 없으면 대기열을 쓸 수 없다.

키의 한계:

- 프로세스 환경 변수는 키에 없다. 같은 키로 합류한 요청은 leader의 환경에서 나온 결과를 받는다.
- gitignore된 파일은 `env_file`로 선언한 것만 키에 들어간다. 그 밖의 무시된 상태(빌드 캐시
  등)는 공유 판단에 쓰이지 않는다.
- Git 입력 digest는 파일 권한 비트 전체를 잰다. Git은 실행 비트만 기록하므로, 권한이 다른
  worktree끼리는 키가 같아도 digest가 달라 합류하지 않고 각자 실행한다.

## root 차례 기다리기

leader만 root별 queue 락을 잡은 뒤 실행한다. 그래서 같은 root의 서로 다른 요청은 host
lease를 쥔 채 root를 기다리지 않고 queue 락에서 차례를 기다린다. 대기열 밖의 `dva ci`가
root나 `locks` 공유 락을 잡고 있으면 `busy`를 받은 뒤 같은 대기 예산 안에서 다시 시도한다.
`nested`·`composition_child` 충돌은 기다리지 않고 그대로 오류다.

## 시나리오

| 상황 | 결과 |
|------|------|
| 같은 root·같은 입력·같은 프로필 요청 5개 | 실행 1회, 5개 모두 같은 결과 |
| 같은 HEAD의 다른 worktree, 같은 내용·권한 | 실행 1회, 같은 결과 |
| 다른 worktree, `.env` 내용이 다름 | 키가 달라 각각 실행 |
| 같은 root, 입력이 바뀜 | 키가 달라 차례로 각각 실행 |
| 10:00 KST에 heavy 요청 | `focus`가 끝날 때까지 보류, 예산이 먼저 끝나면 실행 없이 종료 |
| leader 실행이 timeout·취소 | 기다리던 요청이 직접 실행 |
| 기다리는 사이 이 요청의 `.env`가 바뀜 | 합류하지 않고 직접 실행 |
| 하위 디렉터리 root, leader가 기다리는 사이 HEAD가 옮겨감(하위 트리는 같음) | leader 결과를 공유하지 않고 각자 실행 |
| 모든 step이 `skipped`인 같은 요청 5개 | 공유하지 않고 차례로 5회 실행 |
| heavy 유효 한도가 대기 안 어느 시작 시각에서도 다음 `focus` 전까지 안 들어감 | 기다리지 않고 바로 거부 |
| 일광 절약 시간이 끝나는 밤 16:30(뉴욕)에 유효 한도 17h15m heavy 요청 | 남은 17h30m 안이라 거부하지 않음(부하 조건 충족 시 시작) |

## 대기 예산

`<max>`는 요청 키를 만든 뒤부터 대기열에서 보내는 시간만 제한한다. 실행이 시작되면 프로필
`timeout`과 admission `wait_timeout`이 그대로 적용된다. 예산이 끝나면 그 요청만 실행 없이
"queue wait ended" 오류(종료 코드 1)로 끝나고, 실행 창 때문이었다면 그 이유를 덧붙인다. 이미
시작한 다른 요청의 실행은 계속된다. 대기열 밖 실행에 root가 막힌 뒤 어느 대기에서 예산이 끝나도
그 실행의 보고를 이 요청의 결과로 내지 않는다. `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS`가 먼저 끝나면
대기 예산이 아니라 그 기한 오류로 끝난다.

예산이 끝난 요청은 같은 commit으로 비동기 대기열에 넘긴다. 출력은 `queue_wait_ended`와 넘김 결과
`handoff`(요청 ID 또는 거절 까닭)이고 종료 코드는 1이다([넘김](ci-queue-requests.md#기다림-끝의-넘김)).
