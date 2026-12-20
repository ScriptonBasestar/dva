# 비동기 CI 요청 drain (`dva ci queue drain`)

`dva ci queue drain`은 [비동기 CI 요청](ci-queue-requests.md)으로 맡긴 `pending` 요청을 한 번
처리하고 멈춘다. 호스트의 예약 실행기(cron, systemd timer 등)가 주기적으로 부르는 명령이다.
요청 ID로 기다리는 명령은 따로 없다. 결과는 `dva ci queue show <요청 ID>`로 본다.

```text
dva ci queue drain [--schedule <절대 경로>] [--policy <절대 경로>] [--yield-at <RFC3339> [--fit-before-yield]] [--dry-run] [--json]
```

- [양보 시각](ci-queue-yield.md)
- `--schedule`이 없으면 `$DVA_CI_SCHEDULE`의 [실행 창 파일](ci-queue-schedule.md)을 읽는다.
- `--policy`가 없으면 `$DVA_RESOURCE_POLICY`의 [자원 정책](ci-resource-admission.md)을 읽는다.
  `max_heavy`가 1보다 작으면 거절한다.
- `DVA_FILE`, `DVA_DEADLINE`, `DVA_TIME_BUDGET_SECONDS`, `DVA_RESOURCE_SUPERVISED`,
  `DVA_CI_PARENT_RUN`은 거절한다. `DVA_CI_SUPERVISOR`는 `--dry-run`에만 허용한다.
  drain은 요청별 한도를 정하고 작업 트리에서만 설정을 읽는다.
- `git cat-file -h`로 `-Z` 지원을 확인한다. 미지원 시 거절한다.

위 거절은 모두 `config_error`(2)이며 아무것도 바꾸지 않는다. 신호가 git 확인을 끊으면
`signaled`(4)로 끝나고 역시 아무것도 바꾸지 않는다. 그 다음 drain은
`HostRoot()/drain/drain.lock`을 기다리지 않고 잡는다. 이미 다른 drain이 잡았으면
`already_running`(0)으로 끝난다.

## 처리 순서

1. 죽은 drain이 `running`으로 남긴 요청을 되돌리고, 이전 drain의 작업 트리를 짝 파일
   (`<h>.claim`)과 lease claim 상태에 따라 지우거나 남긴다. 보존 기간이 지난 끝난 레코드를 지운다.
2. [저장소별 실행 순서](#재시도-순서)에 따라 `pending` 요청을 하나씩 본다. 시작 전마다 호스트 swap·부하를 다시 재고, 한도에
   걸리면 [일시적 부하 재확인](ci-queue-schedule.md#일시적-부하-재확인) 후에도 조건이 맞지 않을 때 `load_high`로 멈춘다. light 압박 확인을 켜면 현재 압박이
   없는 경우 스왑 한도에 걸린 heavy를 보류하고 다음 light를 찾는다.
3. 요청마다 공통 디렉터리로 정한 `HostRoot()/drain/worktrees/<h>`에 head의 작업 트리를 새로
   만든다. 같은 경로에 지우지 못한 트리가 있으면 요청은 `pending`으로 두고 `worktree_retained`를
   기록한다. 그 시도 기록의 `detail`에는 트리를 남긴 까닭(읽지 못한 복구 영수증의 오류 등)이 512바이트
   까지 남는다. head를 찾지 못하면 `unreachable`, sparse-checkout이면 `sparse_checkout`으로
   `skipped`, `worktree add`가 실패하면(LFS 내용을 받지 못한 경우 포함) 시도 횟수 안의 `unknown`
   (`worktree_add_failed`)이다.
4. 작업 트리의 head 설정을 읽는다. 아래 순서로 처음 걸린 규칙 하나로 `skipped`가 된다.
   `config_error`(설정 파일을 찾지 못함), `config_drift`(찾은 설정 파일이 요청 때와 다름, 작업
   트리 밖 조상의 `dva.yml` 포함. 파일을 읽기 전에 본다), `config_error`(읽기 오류. `admission`과
   OCI·`child_ci`·`host_slot` 단계를 함께 쓴 프로필도 설정이 읽히지 않아 여기다),
   `admission_required`(`admission` 블록 없음), `config_outside_head`, `submodules`,
   `env_file_drift`(예약한 env 입력과 불일치), `exceeds_queue_share`.
   요청자 작업 트리 자체가 사라진 경우에만 고정 커밋의 상대 경로를 다시 대조한다.
   모든 파일의 위치·존재 여부·내용 해시가 일치해야 하며, 심볼릭 링크와 커밋에 없는
   로컬 파일은 복구하지 않는다. 남아 있는 작업 트리의 변경은 계속 거부한다.
5. 같은 열쇠의 flight 잠금을 기다리지 않고 잡는다. 동기 `--queue --wait` leader가 잡고 있으면
   `flight_busy`로 두고 다음 요청으로 간다. 그 leader가 끝낸 `done` 기록을 받을 수 있으면 실행하지
   않고 그 결과(`joined`)를 기록한다. 받는 판정이 오류면 `join_check_error`(3)로 멈춘다. flight
   잠금 파일을 열거나 쓰지 못하거나 실행 root(drain의 작업 트리)를 풀지 못하면 `store_error`(5)다.
6. 대기열 몫(`queue` pool) lease를 drain이 직접 잡고, claim ID를 짝 파일과 레코드에 남긴 뒤
   그 lease로 실행한다(`HeldLease`). 실행 안에서 프로필 입장은 다시 하지 않는다. `admission`과
   `host_slot`은 함께 쓸 수 없어 설정을 읽을 때 `config_error`가 되므로(ISSUE-626) drain이 실행하는
   프로필에는 `host_slot` 단계가 없다. held lease 실행에 `host_slot` 단계가 오면 실행 전에 거절한다.
   영수증에는 `request`와 `held` 입장이 남고, 같은 열쇠의 flight 기록에 `done`과 영수증 절대
   경로를 써 동기 요청이 그 결과를 받는다.
7. 실행이 끝나면 lease를 완료하고 작업 트리를 지운 뒤 다시 2로 간다. 실행의 프로세스 정리가
   확인되지 않으면 lease를 quarantine하고 작업 트리를 남긴 채 `self_quarantined`로 멈춘다.

꺼냄 조건, 창을 넘는 heavy의 `exceeds_window`, 입장 대기 한계, 입장 뒤 재확인, heavy 실행의
벽시계 감시와 결과마다의 요청 상태는 [drain의 창 경계와 결과 대응](ci-queue-drain-outcomes.md)을
본다.

### 재시도 순서

한 저장소의 요청이 몰려도 다른 저장소가 실행 기회를 얻도록 Git 공통 디렉터리별로
순서를 정한다. 각 요청의 대기열 시각과 그 저장소의 최근 시도 종료 시각 중 늦은 값을
먼저 비교한다. 값이 같으면 대기열 시각이 빠른 요청부터 본다. 따라서 한 저장소의 실행이
끝나면 이미 대기 중이던 다른 저장소에 차례가 돌아간다. 같은 저장소의 여러 작업 트리는
차례를 공유한다. 실행할 수 없는 후보는 기존처럼 보류하고 다음 후보를 본다.

시도 이력은 보존 기간 안의 성공·실패·미확정 종료와 재대기 시각에서 읽는다.
단순 입장 보류나 결과 합류는 새 차례를 소비하지 않는다. 목록의 접수 순서와 장비
부하·실행 창 제한은 바뀌지 않는다. 매 실행 후 재정렬한다. [짧은 작업 예외](ci-queue-yield.md)도 적용한다.


`open` 창에서 자원이 비어 있고 직전 heavy 검사가 첫 시도에 15분 이상 걸려 성공 또는
실패로 끝났다면 짧은 검사 한 건을 앞당길 수 있다. 직전 검사와 다음 선두의 실행 제한은
모두 15분을 넘어야 한다. 긴급 선두와 양보 시각 예약은 순서를 유지한다.

선두와 같은 실효 우선순위의 연속된 heavy 요청 중 다른 저장소별 첫 요청만 비교한다.
직전 검사 종료 전에 접수돼 15분 이상 기다린 첫 시도 중 실행 제한이 10분 이내인
첫 후보를 고른다. 15분 뒤에도 선두가 같은 창에서 시작 가능해야 한다. 앞당긴 검사는
자원 입장을 최대 1초 기다리고, 고정 커밋의 실행 제한과 종료 유예가 남은 15분 안에
들어야 한다. 이 검사가 끝나면 저장소 순서로 돌아간다.

새 요청의 대기열 시각은 `requested_at`이다. 시도 횟수에 포함된 `unknown`이 상한 미만으로
`pending`에 돌아가면 같은 요청 ID에 재대기 시각(`retry_queued_at`)을 저장한다. 이후에는 그 시각을
사용한다. 시각이 같으면 최초 요청 시각과 요청 ID 순으로 정한다. 기존 레코드는 재대기 시각이 생길
때까지 `requested_at`을 사용한다.
입장 보류로 시도 횟수가 늘지 않으면 순서도 유지한다. `requested_at`은 요청 시점과 결과 결합에 계속 사용한다.

## 멈춤 상태와 종료 코드

drain은 멈출 때 문서 하나를 표준 출력에 낸다(`--json`이면 JSON). 단계 출력과 경고는 표준
오류로 간다. 요청의 실행 결과는 종료 코드에 넣지 않는다.

| 상태 | 종료 | 뜻 |
| --- | --- | --- |
| `idle` | 0 | 처리할 `pending` 요청이 없다 |
| `deferred` | 0 | 남은 요청이 모두 보류됐다(창, `flight_busy`, 시도 횟수 안의 `unknown`) |
| `load_high` | 0 | swap·부하가 한도다(시작 전, 입장 시도 사이, 입장 뒤 재확인) |
| `contended` | 0 | 입장 대기 한계 안에 lease를 잡지 못했거나, 입장 중·뒤에 창이 거절했거나, 첫 단계 전에 B에 닿았다 |
| `already_running` | 0 | 다른 drain이 실행 중이다 |
| `self_quarantined` | 0 | 이 drain이 lease를 quarantine하고 트리를 남겼다 |
| `ready` | 0 | `--dry-run`에서 시도할 후보가 있다 |
| `quarantine_blocked` | 3 | 격리된 claim이 입장을 막는다 |
| `join_check_error` | 3 | 동기 결과를 받는 판정이 실패했다 |
| `worktree_retained` | 3 | 지우지 못한 작업 트리가 남았다 |
| `signaled` | 4 | SIGINT·SIGTERM·SIGHUP을 받았다 |
| `config_error` | 2 | 환경·정책·schedule·git 오류 |
| `store_error` | 5 | 요청 레코드·짝 파일 저장 오류 |

0으로 멈출 상태에서 남긴 트리가 있으면 상태는 `worktree_retained`(3)가 되고 원래 상태는
`stop_reason`에 남는다. 이 drain이 quarantine으로 일부러 남긴 트리만 있으면 `self_quarantined`
그대로다. 1은 루트가 명령 전에 끝내는 오류와 타입 없는 내부 오류뿐이며 이때는 문서를 내지 않는다.

문서 필드는 `state`, `stop_reason`, `detail`, `dry_run`, `processed`(`ran`·`joined`·`skipped`·
`held`), `retained`(경로와 이유), `candidates`(`--dry-run`), `queue_core_share`,
`queue_point_share`, `cpus`, `exit_code`이다. `exit_code`는 종료 코드와 같다.

보류가 발생하면 `hold_reasons`가 사유별 발생 횟수를 표시한다. 합은 `processed.held`와 같다.
한 요청을 여러 번 보류할 수 있으므로 고유 요청 수와 다를 수 있다. `swap_limit`은 스왑
한도, `device_pressure`는 회복 조건 미충족, `focus`는 집중 시간대, `window_boundary`는 남은
시간 부족이다. 후보 순회 전에 중단된 경우에는 `state`와 `detail`을 확인한다.

남은 트리와 `join_check_error`의 운영자 절차는 [운영자 자원 claim 복구](ci-resource-recovery.md#drain이-남긴-작업-트리)를 본다.

## `--dry-run`

`--dry-run`은 drain.lock만 잡고 `HostRoot()/drain/`, `drain/worktrees/`, `drain.lock`만 만든다.
CI 상태 디렉터리는 만들지 않고 레코드·lease·작업 트리·flight를 그대로 둔다.
`retained`와 `stop_reason`은 실제 실행에서 남길 경로와 중단 사유다.
`candidates`는 실행 순서대로 판정과 `estimated`(class·대기·실행 한도·선언한 코어 수)를 담는다.
계산 가능한 `effective_limit`은 대기·실행·grace의 합이며 예상 소요시간이 아니다.
재대기한 후보에는 `retry_queued_at`도 보인다.
