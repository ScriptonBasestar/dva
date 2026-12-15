# Changelog
<!-- size-limit: exempt, ceiling: 87296 bytes, 1000 lines -- append-only changelog은 분할 시 히스토리가 아니라 미래가 바뀐다 (DECISION-001). 문서화된 트리거: 릴리스에서 바이트가 87296 이상이거나 물리 줄이 1000 이상이면 v0.2.x 이하를 아카이브한다. -->

All notable changes to DVA are documented here.

## [Unreleased]

### Added

- CI 프로필에 `queue_prepare`를 선언하면 비동기 drain이 새 작업 트리에서 검사 전에 준비 명령을 실행합니다. [사용법](docs/ci-queue-requests.md)

- `dva ci <profile> --plan --json`은 `budget_kind`(`kind`, `source`)를 함께 보입니다. 예산 조회에
  쓰는 kind가 선언(`project`)에서 왔는지 표준 프로필 이름(`name`, `audit`은 `full`)에서 왔는지,
  적용되는 kind가 없는지(빈 값)를 실행 없이 확인합니다. 실행 프로필과 대기열 키는 바뀌지
  않습니다(TASK-645).
- `dva ci [profile] --queue`(`--wait` 없음)는 CI 요청을 호스트 요청 저장소에 맡기고 요청 ID를 받아
  바로 끝납니다. 단계를 시작하지 않고 `DVA_CI_SUPERVISOR`로 넘기지 않습니다. 같은 저장소·commit·
  프로필·입력의 요청은 다른 worktree에서 왔어도 한 요청이 되고, 끝난 요청은 그 결과를 돌려줍니다.
  `--head <commit>`은 HEAD 대신 그 commit을, `--rerun`은 통과하지 못한 결과를 한 번 더 요청합니다.
  `admission` 블록이 없는 프로필, 더러운 작업 트리, commit에 없거나 꼭대기 밖인 설정 입력은
  거절합니다([비동기 CI 요청](docs/ci-queue-requests.md), TASK-637).
- `dva ci queue drain [--schedule <경로>] [--policy <경로>]`은 맡긴 `pending` 요청을 대기열 순서대로
  한 번 처리합니다. 요청마다 `HostRoot()/drain/worktrees`에 head의 작업 트리를 새로 만들어 그 설정을
  읽고, 같은 열쇠의 동기 `--queue --wait` 결과가 있으면 받고(`joined`), 아니면 대기열 몫의 `queue`
  lease를 직접 잡아 실행합니다. `admission` 없는 head(`admission_required`), 읽히지 않는
  설정(`config_error`, `admission`과 OCI·`child_ci`·`host_slot` 단계를 함께 쓴 프로필 포함),
  submodule, 바뀐 설정 위치나 env 파일은 `skipped`입니다. 멈춤 문서 하나를 내고 0·2·3·4·5로
  끝나며, 요청의 결과는 종료 코드가 아닙니다. `--dry-run`은 레코드·lease·작업 트리·flight
  기록을 바꾸지 않고 후보마다 판정을 보입니다(`drain/`, `drain/worktrees/`, `drain.lock`은
  만듭니다). 지우지 못한 작업 트리는 `worktree_retained`(3)로 남깁니다
  ([비동기 CI 요청 drain](docs/ci-queue-drain.md),
  [남긴 작업 트리](docs/ci-resource-recovery.md#drain이-남긴-작업-트리), TASK-639).
- CI 영수증은 drain이 실행한 요청(`request`: ID·root·head·시도)과 drain이 잡은 lease(`held` 입장)를
  남깁니다. 실행의 프로세스 정리가 확인되지 않으면 영수증에 그렇게 적고 drain은 lease를 quarantine합니다.
- drain은 heavy 요청을 다음 `focus` 창 시작(B) 전에 끝나도록만 꺼냅니다.
  L(`EffectiveLimit` = `wait_timeout` + 실행 제한 + `grace`)로 본 창 판정(`dva ci queue window`)이
  거절하면 그 이유로, 그것은 통과했지만 지금 + 입장 대기 한계 + 실행 제한 + `grace`가 B를 넘으면
  `window_boundary`로 보류하고, 7일 안 어느 시각에도 맞지 않으면 `exceeds_window`로 `skipped`입니다.
  열린 창의 heavy는 B 직전까지 한 번 기다리고, lease를 잡은 직후 창·부하를 다시 봐
  `contended`·`load_high`로 되돌립니다. `watchdog_interval`마다 벽시계를 읽어 B에 닿은 heavy
  실행을 끊고 `unknown`(`window_boundary`)으로 셉니다(첫 단계 전이면 `contended`).
  영수증 `failed`는 실패 단계가 있을 때만 `fail`이고, 모든 실패 단계가 프로세스를 띄우기 전에
  실패했으면 `unknown`(`launch_failed`)입니다. `skipped` 영수증은 시도에 세지 않습니다. 시도 기록에
  `mode`(감시가 끊은 때의 창)가 남고, 단계 환경에는 drain의 정책 경로가 `DVA_RESOURCE_POLICY`로
  들어갑니다([drain의 창 경계와 결과 대응](docs/ci-queue-drain-outcomes.md), TASK-640).
- `dva ci` 영수증의 단계에 선택 필드 `launch_failed`가 생깁니다. lease의 실행 기록이나 시작 자체가
  실패해 프로세스를 띄우지 못한 단계에만 `true`로 남고, 단계의 오류 문구는 그대로입니다
  ([CI 프로필](docs/53-ci-profiles.md), TASK-640).
- `dva ci queue list [--all]`과 `dva ci queue show <요청 ID>`는 요청 레코드만 읽어 보입니다. 없는 ID는
  `unknown_request`(2), 저장소 오류는 5로 끝납니다. `list`는 요청마다 drain의 마지막 시도 이유를,
  `show`는 시도 기록(`drain_attempts[]`, 512바이트 이하의 `detail` 포함)을 보입니다.
- `dva ci queue window --class <class> --wait-timeout <기간> --execution-timeout <기간>`은 호스트
  예약 실행기에게 지금 시작해도 되는지 실행 창으로 답합니다. 읽기 전용이며 시작 가능 0, 보류 6,
  설정·인자 오류 2로 끝납니다([실행 창과 창 질의](docs/ci-queue-schedule.md), TASK-638).
- `dva resource run --queue-share [--cpu <코어>]`는 대기열의 CPU 몫(`QueueCoreShare` 코어,
  `QueuePointShare` 점수) 안에서 lease를 잡고 자식 worker를 코어 수로 제한합니다. 몫보다 큰 작업은
  `exceeds_queue_share`로 2를 내고 시작하지 않습니다. 한 호스트의 dva는 같은 버전이어야 합니다. 예전 dva는 몫에 막힌 `queue` 요청을
  건너뛰지 않아 그 요청을 자기 요청보다 먼저 골라 뒤를 막고, 오래 기다린 `queue` heavy의 용량 확보도 합니다.
- CI 프로필 `admission.cores`(양의 정수, 선택)로 코어 수를 선언합니다
  ([대기열 몫](docs/ci-resource-admission.md#대기열-몫)).

### Changed

- Pipechain 실행 단계에서 DVA 로컬 큐에 다시 접수하거나 대기 중인 요청을 실행하는 동작을
  거절합니다. [직접 실행과 조회 범위](docs/ci-queue.md)를 참고하세요.

- **Breaking.** 프로필 이름 없는 `dva ci`(`--plan`·`--dry-run`·`--lookup`·`--queue` 포함)의 기본
  프로필이 `commit`에서 `dev`로 바뀝니다. 빠른 편집 루프 검사가 기본이라는 이식 계약과 맞춥니다.
  `dev`를 선언하지 않은 프로젝트에서는 실패하고, 오류가 선언된 프로필 이름을 보입니다.
  기존 동작은 `dva ci commit`처럼 프로필을 적어 유지하십시오. 정의되지 않은 프로필 오류는 이제
  선언된 프로필 이름을 함께 보입니다. `commit`의 예산 상한(경고 5분·종료 10분)과
  `--static-only`는 그대로입니다(TASK-644).
- **Breaking.** 프로필 이름 `queue`는 `status`·`logs`처럼 `dva ci` 하위 명령 이름으로 예약되어
  검증 오류가 됩니다. 이 이름의 프로필은 다른 이름으로 바꾸십시오.
- **Breaking.** `--queue --wait`가 기다림 한계에 닿으면 요청을 비동기 대기열에 넘기고
  `queue_wait_ended`와 넘김 결과(`handoff`: 요청 ID 또는 거절 까닭)를 보입니다. 종료 코드는 그대로
  1이지만, `--json` 출력은 0.5.3의 실행 보고서와 실패 envelope 대신 넘김 문서 하나입니다. 그 출력을
  읽는 자동화는 `reason`·`handoff`를 읽도록 바꾸십시오.
- **Breaking.** `--queue`는 `--project`와 함께 쓸 수 없습니다. 0.5.3에서 동작하던
  `--queue --wait --project`는 이제 플래그 오류(1)입니다. subproject 자신의 디렉터리에서
  실행하십시오. `--schedule`은 `--queue --wait`에만 씁니다.
- **Breaking.** `--queue --wait`의 leader는 프로필 lease를 대기열 몫의 `queue` pool로 잡습니다.
  실행 중인 다른 `queue` lease와 합쳐 max(1, ⌊CPU 수/2⌋) 코어, ⌊`capacity`/2⌋ 점수 안에서만 입장하므로 0.5.3보다
  늦게 시작할 수 있고, 자식 worker도 그 코어 수로 제한됩니다. 몫보다 큰 프로필은 기다리기 전에
  `exceeds_queue_share` 오류(1)로 끝납니다. 그런 프로필은 `admission.cores`를 줄이거나 `--queue` 없이
  실행하십시오([대기열 몫](docs/ci-resource-admission.md#대기열-몫)).
- 읽지 못하는 요청 레코드로 생긴 저장소 오류(5)는 그 파일 경로와 복구 방법을 적습니다
  ([레코드 복구](docs/ci-queue-requests.md#레코드-복구)).
- `dva manifest`의 `schema_version`은 1.14입니다. 프로필 `admission`에 선언한 `cores`가 manifest와
  `--dry-run` 출력에 보이고, 비동기 요청 레코드의 추정치에도 `cores`가 남습니다.
- `dva resource status`는 `--queue-share` claim에 `pool`·`cores`를 보입니다. 다른 claim의 출력은
  그대로입니다.
- 단계 `timeout`은 이제 step command에만 걸립니다. 조건 평가는 `condition.timeout`이, 재사용 키
  계산·조회·실행 후 입력 검증·저장과 `host_slot` 대기는 프로필 `timeout`·호출자 기한
  (`DVA_DEADLINE`)·상위 CI가 준 composition 기한·취소가 제한합니다. 전에는 재사용이나 조건을
  선언한 단계에서 DVA의 준비 작업이 단계 `timeout`을 먼저 써서, 명령이 제때 끝나도 부하가 큰
  호스트에서는 `timed_out`이 될 수 있었습니다. 새 상한은 추가하지 않았고, probe·`mise which`의
  10초와 resource provider 대기 5분 같은 기존 상한은 그대로입니다 (ISSUE-628).
- `condition.timeout`이 단계 `timeout`보다 길어도 이제 설정 검증을 통과합니다. 두 값은 서로 다른
  명령을 제한하므로 비교하지 않고, 각각 프로필 `timeout`만 넘지 않으면 됩니다 (ISSUE-628).

### Fixed

- 예약 실행이 다시 시작돼도 재시도 요청은 재대기 시각을 기준으로 순서를 잡습니다. 앞서 대기 중인
  요청이 먼저 실행 기회를 받으며, 실제 실행과 `--dry-run`의 순서가 같아집니다(ISSUE-635).

- `retry-failed`가 예약된 CI 하위 명령 이름으로 검증됩니다. 같은 이름의 프로필은 다른 이름으로 바꿉니다.

- 재사용 단계의 실행 후 입력 검증이 프로필·호출자 기한이나 취소, 또는 probe·`mise which`의
  10초 상한으로 중단되면 이제 `timed_out` 또는 `canceled`로 보고합니다. 전에는 입력이 바뀐
  것처럼 재사용 무결성 실패(`failed`)로 보고했습니다. `mise which`가 자기 상한에 걸려 종료된
  경우도 이제 종료 신호가 아니라 기한 초과로 보고합니다 (ISSUE-628).

## [0.5.3] - 2026-12-05

### Added

- `dva ci <profile> --queue --wait <max>`는 실행 창이 열리고 root가 빌 때까지 최대 `<max>` 동안
  기다렸다가 실행합니다. 같은 저장소·HEAD·프로필·입력의 요청은 다른 worktree에서 왔어도 한 번만
  실행하고 모든 요청이 같은 결과와 종료 코드를 받습니다(출력 `queue.role`: `leader`/`joined`,
  `queue.key`). 실행 창 파일(`--schedule` 또는 `DVA_CI_SCHEDULE`)이 heavy 요청을 집중 시간에
  보류하고 부하·swap 조건을 봅니다. 대기 시간(최소 7일) 안 어느 시작 시각에서도 다음 집중
  시간 전까지 유효 한도가 들어가지 않는 heavy 프로필은 기다리지 않고 거부합니다. 기다리는 사이
  HEAD가 옮겨가 다른 커밋을 실행한 결과는 공유하지 않습니다. admission을 선언하고 `DVA_RESOURCE_POLICY`가 있는 프로필에서만
  쓸 수 있고, nested·composition child에서는 거부합니다. `--wait` 없는 `--queue`는 비동기
  대기열(TASK-635) 자리라 거부합니다. 예산이 끝나면 실행 없이 "queue wait ended"로 끝나며 요청 ID는
  아직 없습니다. 플래그 없는 `dva ci`는 그대로 기다리지 않습니다([CI 대기열](docs/ci-queue.md),
  TASK-636).

## [0.5.2] - 2026-12-04

### Added

- `dva ci retry-failed`는 기존 측정의 비공개 실패 기록에서 허용된 Go 테스트 하나를 확인한다.
  수정 후보당 한 번 실행하며 실패 기록당 누적 5분을 적용한다.
- CI는 선언된 정적 검사와 OCI 결과 재사용을 지원한다. OCI 재사용은 측정된 실행 환경에 연결한다.

### Fixed

- CI와 수명주기 명령의 작업 시작과 프로세스 종료에 호출자의 시간 제한을 적용한다.
- 로컬 명령의 작업 디렉터리를 호출 프로세스와 분리한다.

### Changed

- `dva stop`으로 멈춘 process 엔트리의 헬스 포트를 다른 프로세스가 쓰면, `status`가 더 이상 "escaped"로
  잘못 보고하지 않고 `stopped`로 표시합니다. stop 없이 스스로 백그라운드로 빠져나간 서버는 그대로
  `error`/escaped로 보고합니다(TASK-632).
- `dva-ci` 스킬은 에이전트가 `dva ci --dry-run`·manifest의 유효 `timeout`이 10분 이하인 프로필(예: `commit`)만
  실행하도록 안내합니다. `full`·`audit`처럼 더 긴 프로필은 idle 예약 실행·CI·사용자만 실행하며,
  필수 full 게이트는 그 영수증으로 충족하고 미실행이면 "not verified (long run, deferred to idle/CI)"로
  보고합니다. 관련 문서의 긴 실행 줄에 표시를 붙였습니다.
- 헬스체크에 `owner: external`을 선언하면 그 주소의 소유자 확인을 건너뛰고 `status`에 선언 사실을
  표시합니다. 포그라운드 `docker run -p` 엔트리처럼 다른 프로세스가 포트를 여는 경우에 씁니다. 원격 호스트
  주소는 더 이상 `up`마다 "owner unverified" 경고를 내지 않습니다(`status`에는 남음)(TASK-633).
- 실행 중인 process 엔트리의 로컬 헬스 포트를 다른 프로세스 그룹이 listen하면(macOS `lsof`, Linux `/proc`로
  확인) `up`은 "health port owner mismatch"로 실패하고 `status`는 `error`와 주소·pid를 표시합니다. 조회할 수
  없으면 "owner unverified"로 알립니다(TASK-631).
- process 엔트리의 추적 pid가 끝났는데 헬스체크 주소가 계속 응답하면(스스로 daemonize한 dev 서버),
  `up`은 ready 대신 "escaped from tracking" 오류로 실패하고 `status`는 `error`와 주소를 표시합니다.
  dva는 그 프로세스를 멈추지 않습니다(TASK-629).
- `dva validate`는 process 엔트리의 `http`/`tcp` 헬스체크 포트가 다른 엔트리의 헬스체크나 dva.yml docker
  `ports:` host 포트와 겹치면 경고합니다. 그런 엔트리는 상대가 실행 중일 때 `up`이 거부됩니다(TASK-628).
- `status`(`dva target <id> status` 포함)는 실행 중인 process 엔트리의 브랜치·커밋이 시작 때와 달라지면
  표시합니다. 텍스트는 `!` 줄, `--json`은 서비스 행 `drift`(TASK-630).
- process 엔트리 `up`은 `http`/`tcp` 헬스체크 주소가 시작 전에 이미 연결을 받으면 시작하지 않고
  실패합니다. 다른 worktree가 같은 포트를 쓰는 동안 못 뜬 프로세스가 남의 서버로 ready 보고되던 문제(TASK-538).
- DVA 상태 루트를 ScriptonBasestar 그룹 경로 `<state>/sb/dva`로 옮깁니다
  (`<state>` = `$XDG_STATE_HOME` 또는 `~/.local/state`, ci·resource-admission은 UID 홈 고정).
  첫 실행 때 기존 `<state>/dva`를 자동 이전하고 그 자리에 `sb/dva` 상대 symlink를 남겨 이전
  바이너리와 데이터를 공유합니다. 두 경로가 모두 실제 디렉토리면 병합하지 않고 오류로 멈춥니다.
  CI 지표 저장소도 같은 방식으로 `<state>/sb/dva-project-ci-metrics`로 옮깁니다.
- health check의 `url:`·`address:`를 확인할 때마다 엔트리 vars(plan vars, 그다음 OS 환경)로 치환합니다.
  러너와 같은 `${WEB_PORT:-…}`를 쓰면 compare 비교안마다 자기 포트를 확인해 READY가 맞게 나옵니다.
  전에는 글자 그대로 확인해 포트 변수를 쓴 check가 항상 not ready였습니다.

### Added

- 호출자가 RFC 3339 절대 시각 `DVA_DEADLINE`을 주면 CI step·`dva resource run`·lifecycle 하위 명령이
  min(자기 예산, `DVA_DEADLINE`) 안에서 실행됩니다. 지난 값은 시작 전에, 잘못된 값은 즉시 거부하고,
  도달하면 오류와 영수증(`external_deadline`)이 `DVA_DEADLINE`을 binding limit으로 기록합니다.
  `dva ci --dry-run`은 `budget_sources.deadline`을 보여 줍니다. 이 값이 있으면 `exec`로 바꿔 실행하던
  비대화형 명령은 감독되는 자식으로 실행됩니다. 터미널 stdin을 쓰는 대화형 명령은 감독하지 않고, 지난
  값은 작업을 시작하는 경로만 거부하므로 읽기 전용 명령은 계속 동작합니다. `dva up`·`stop`·`restart`의 대기도
  이 시각에 끝나며, 아무것도 시작하지 않는 `--dry-run`에는 적용하지 않습니다. 상대 예산 `DVA_TIME_BUDGET_SECONDS`(양의 정수 초)는 가장 바깥
  dva가 시작할 때 절대 시각으로 바꿔 `DVA_DEADLINE`과 min으로 합치고 자식 환경에서는 지웁니다. 외부
  deadline이 거부하거나 끝낸 실행은 종료 코드 124로 끝나고, 영수증과 dry-run은 `source`로 어느 입력이
  binding이었는지 기록합니다.
- `dva target`: 현재 저장소의 worktree 후보(default·task·snapshot, dirty·locked)를 표 또는 `--json`으로
  보여 줍니다. 저장하는 것은 없습니다. `target`은 예약 명령 이름이 되어 같은 이름의 interaction은 거부됩니다.
- `dva target <id> up|down|status|stop [args...]`: 그 worktree에서 해당 동사를 실행합니다. 실행 직전 경로·저장소·
  브랜치를 재검증하고, 모르는 ID나 실패한 조회는 현재 체크아웃으로 대신하지 않고 실패합니다.
- 백그라운드 엔트리의 신원 파일(`.sb/dva/pids/<name>.identity.json`): 시작 주체 `started_by`(`cwd`·`target:<id>`·
  `compare:<name>`)와 경로·저장소·브랜치·커밋. pid 파일과 함께 생기고 지워지며 읽을 때 pid·경로와 대조합니다.
  `dva compare down`은 worktree 비교안에서 자기가 시작한 엔트리만 멈추고 나머지는 `kept`로 보고합니다.
  Git 2.36 이상 필요. 사라진 경로가 아닌 stat 오류는 "gone"이 아닌 원래 오류로 보고합니다.
- 자원 복구에 명시적인 미확인 workload 위험 수용 경로를 추가합니다. 원본·승인 근거를
  보존하고 특정 claim의 회계만 반환하며, 기존 종료 확인 경로는 유지합니다.

- 격리된 로컬 자원 claim을 운영자가 원본 digest와 작업 종료 확인 근거에 결속해
  복구하는 경로를 추가합니다. 기본 계획은 읽기 전용이며, 실제 복구는 대화형 확인과
  원본·근거 보존 뒤 특정 claim만 처리합니다. 프로세스 종료나 CI 성공 판정은 하지 않습니다.

- DVA 자체 검사에서 Go 테스트의 완료·미완료·소요 시간을 제한된 로컬 요약으로
  수집하고 hosted JSONL artifact에도 요약을 추가합니다. native 린트는 도구별
  단계 시간으로 구분하며 부가 수집 오류가 실제 검사 결과를 덮어쓰지 않습니다.
- native CI 단계에 옵트인 `host_slot` 마커를 추가합니다. 표시한 단계는 실행 내내
  호스트 전체 advisory 슬롯을 잡아 서로 다른 저장소·워크트리의 무거운 `dva` 실행을
  직렬화하며, 점유자 신원·대기·획득·해제를 로그로 남깁니다. 슬롯 대기는 단계
  `timeout` 예산에서 제외되고 profile `timeout`만 대기를 제한합니다.

- native CI 단계에 읽기 전용 JSON `condition`을 추가합니다. 선택된 검사만 실행·재사용하며
  조건 오류는 실패, 조건 거짓은 skipped로 구분합니다. lookup과 dry-run은 조건을 실행하지 않습니다.

- macOS 플랫폼 검사를 명시적 로컬 `macos-platform` 프로필로 분리합니다.
  준비된 SOPS floor/latest 도구로 검사하며 원격 CI는 Linux 두 조합을 유지합니다.

- 원격 CI에 merge queue 이벤트와 checkout SHA 검증을 연결합니다. 기존 push·PR·수동
  검사는 유지하고 이벤트별 동시성 키로 다른 입력의 실행을 취소하지 않습니다.
- `dva ci <profile> --lookup`으로 검사를 실행하지 않고 현재 단계별 증거 상태를 조회합니다.
  명시적 `reuse.scope: repository`는 경로 독립 조건을 만족하는 같은 Git 저장소의
  worktree 간 성공 재사용을 허용하며, 기본 checkout 격리와 fresh는 유지합니다.
- DVA 자체 저장소에 staged 입력과 작업 트리의 일치를 확인하는 빠른 commit 검사를
  추가합니다. `make ci`는 경고 60초·전체 제한 2분의 검사이며, 기존 전체 core 검사는
  `make ci-core`에 보존하고 최종 `full`·`audit`의 범위를 유지합니다.
- `dva secret edit/reseal <source>`로 이름 붙인 SOPS source를 편집하거나 현재 규칙으로
  재암호화합니다. `format:`과 `project:`로 파일 형식과 하위 프로젝트를 선택하며,
  기존 `--project`로 child가 소유한 source도 선택할 수 있습니다.
- native CI step에 명시적 입력·도구·환경·산출물 기반 `reuse`를 추가합니다.
  `fresh: true`와 `dva ci --fresh`는 결과 재사용을 우회하며 프로젝트에
  `DVA_CI_FRESH`를 전달해 언어 테스트 결과 캐시도 우회할 수 있습니다.

### Changed

- `reuse.scope: repository`가 존재하지 않거나 디렉터리가 아닌 PATH 항목에서 실패하지 않고
  항목 문자열과 상태(존재 항목은 정규 경로 포함, 부재 항목은 부재 표시)를 PATH 순서대로 key에 기록합니다. 기본 macOS PATH에서도 opt-in이 동작하며, 항목이
  생기거나 종류가 바뀌면 재사용하지 않습니다. 도구 조회도 execvp처럼 비디렉터리 하위 항목을 건너뜁니다.
  `.`·`..` 구성 요소가 있는 부재 항목은 거부합니다.
  checkout 내부 여부는 경로 문자열이 아니라 파일 식별자(`os.SameFile`)로 판정해, 대소문자만 다른
  경로(macOS 기본 APFS)도 checkout 내부로 거부합니다. 판정 중 stat이 실패하면 원인을 담아 재사용을 거부합니다.

- CI 결과 재사용 키에서 `DVA_CI_JOBS`를 제외합니다. 단계 환경의 이 값은 항상
  DVA가 계산한 worker 예산이며(앰비언트 값은 실행·키 산정 전에 덮어쓴다), 그
  예산이 실제로 반영되는 도구 변수(`CARGO_BUILD_JOBS` 기본값, `GOMAXPROCS`,
  `GOFLAGS`, `RUST_TEST_THREADS`)는 이미 키에 별도로 남는다. 실측(18-CPU 호스트,
  dev·commit=4, core·full·audit=2, 반복 실행마다 안정, 앰비언트 `DVA_CI_JOBS=17`
  무시)에서 이 항목은 행동 차이 없이 호스트 CPU 수와 무관한 프로필 편집으로
  캐시 키만 바꾸므로 제외한다. 단계가 이 변수를 직접 읽는다면
  `reuse.environment`로 그 단계의 판별을 복원할 수 있다.

### Removed

- v0.5.0 개발 소스에서 `modes`·`default_mode`·`--mode/-M`를 제거합니다. 기존 설정은 `dva config migrate`로 변환한 뒤 named plans로 실행하세요. 자동 변환할 수 없는 mode는
  수동 안내를 확인해야 하며, 불완전한 preview는 비0으로 종료하고 `--write`는 원본을 보존합니다.
- mode 전용 health-start 프로세스 실행·중지 경로를 제거합니다. 이를 사용 중인 경우 업그레이드
  전에 현재 0.4.x 실행 파일로 해당 mode를 중지하고, 프로세스를 native stack entry로 이관하세요.

### Fixed

- 정책을 지정하지 않으면 `dva resource run`·`status`·`recover`와 admission이 필수인 `dva ci`가
  "resource policy path must be absolute" 대신 정책이 없다는 원인과 지정 방법을 알립니다.
  `DVA_RESOURCE_POLICY`가 빈 값으로 설정된 경우는 따로 구분해 알립니다.

- 활성 claim이 없는 기존 상태 디렉터리에서도 `resource status --json`이 `null` 대신
  빈 배열을 반환하도록 수정합니다.

- 측정 도구 테스트가 writer와 metadata 수집의 완료를 모두 기다린 뒤 임시 디렉터리를
  정리하도록 보완합니다. 운영의 100ms 종료 대기 예산은 유지합니다.

- `resource recover --apply`도 전역 `--dry-run`을 유지해 실제 복구와 터미널 확인으로
  넘어가지 않도록 합니다.

- CI 재사용 probe 실패의 숫자 종료 코드와 출력 한도 초과를 구분하며 stdout·stderr 원문은 계속 숨깁니다.

- `dva ci history`의 기존 프로필 호출을 유지하고 명시적 `--root`·`--profile` 이력 조회와 구분합니다.

- `secret reseal`에서 encrypt의 creation-rule 오류 진단이 있으면 하위 프로세스의
  종료 결과 관측 순서와 관계없이 해당 고정 오류 코드를 보존합니다.

- DVA 자체 commit 검사에서 `_test.go`만 바뀐 패키지는 직접 테스트하고, 일반 Go 변경은
  기존 역의존 검사를 유지합니다. 혼합·미매핑·공유 변경의 보수적 경계는 유지합니다.
- 비교 fake-host 테스트의 포트 점유 조회를 host 경계로 격리하고 실제 운영 점유 검사는
  유지합니다. 외부 포트 상태가 오류 응답 검증을 바꾸는 테스트 의존성을 제거합니다.
- 제거된 설정 키는 null·YAML alias/merge·인코딩된 키도 로딩 단계에서 거부합니다.
  존재하지만 잘못된 root/child override는 조용히 건너뛰지 않고 오류로 보고합니다.

## [0.4.5] - 2026-11-05

미공개 릴리스 후보다. 날짜는 후보 정리일이며 공개일이 아니다. 범위와 검증 경계는
[ROADMAP](ROADMAP.md#v045-후보-준비), 업그레이드 안내는 [후보 노트](release-notes/v0.4.5.md)를 따른다.

### Changed

- 이 저장소의 개발 반복 검증에 `DVA_BASE=<source-ref> dva ci dev` 프로필을 추가했습니다.
  변경 Go 패키지와 역방향 테스트 의존성을 선택하며, 삭제·이름 변경·공유·불명확 입력은
  전체 Go 테스트로 넓힙니다. 선택 오류·빈 입력은 실패하며 commit/full 검증을 대체하지 않습니다.

- `make install` now installs one copy into `~/.local/share/ce/bin` (override with `LOCAL_BIN_DIR`). Existing `~/.local/bin/dva` and `~/go/bin/dva` copies are left in place; `GO_BIN_DIR=` restores the second GOBIN/GOPATH copy.

- **명시적 validate 예외·연결**: literal interaction key가 declared subproject route를 의도적으로
  가릴 때 `intentional_shadow: true`로 acknowledgement할 수 있습니다. `suggestion_ignore`는 기존
  문자열 glob과 호환되며 reason·`max_matches` 객체형 rule을 추가했고, `suggestion_aliases.makefile`은
  runnable root interaction과 문서화된 Makefile target의 validation-only 연결을 선언합니다. 객체형
  glob의 cap 초과는 `--strict`에서 실패합니다.

- **CI 계속 실행 선택**: `ci.profiles.<name>.fail_fast: false`는 독립적 ready step을 첫 실패 뒤에도
  계속 실행합니다. 의존성이 막힌 step은 계속 건너뜁니다.

### Fixed

- `restart`의 whole-stack·plan·composition 경로가 실행 소유자의 누락 encrypted env target을
  경고합니다. `up`·`restart`의 대상·플래그 오류는 경고 전에 거부합니다. `doctor`는 직접 선언된
  child의 effective config로 암호화 env target을 검사하며, 읽지 못한 child 설정은 검사 불가로
  표시합니다. 중첩 child나 child의 backend·사용자 doctor 명령은 실행하지 않습니다.

- `config env unseal`과 `seal`의 평문 target은 env loader와 같은 변수·환경 범위로
  경로를 해석합니다. selector·출력은 선언 문자열을 유지하며, 해석한 대상에 Git·경로·symlink·
  source 충돌 검사를 적용합니다. 경고와 edit 안내는 selector를 셸에서 보존하도록 인용합니다.
  `sops_source`와 source-only 명령의 의미는 바꾸지 않습니다.

- `status`의 전체 스택·plan·composition 조회와 health·endpoint probe, 터널 준비가
  호출자·신호 취소를 전달합니다. 취소 시 부분 결과를 보존하고 이후 조회를 중단하며
  실패로 종료합니다. 정상 출력과 일반 조회 오류 처리, 기존 probe API는 유지합니다.

- `stop`의 전체 스택·plan·composition 경로에 호출자·신호 취소를 연결해 취소 후
  나머지 대상을 중지하지 않습니다. 이미 중지한 대상은 그대로 유지합니다.
- validate의 strict 판정은 `ℹ` 접두사 대신 생산자가 선언한 심각도를 사용합니다.
  기존 경고 문구·순서와 JSON 형식은 유지합니다.
- 스킬 설치·상태 조회의 번들 해시 의존성을 호출별로 격리해 동시 작업의 상태가
  서로 섞이지 않도록 했습니다. 기존 영수증과 기본 해시 계산은 유지합니다.

- 하위 프로젝트의 설정 파일 누락을 경고하고, stack compose의 잘못된 `profiles`에는
  plan entry의 수정 위치를 안내합니다. 부모가 명시적으로 소유한 Compose 파일은
  child의 미등록 파일 drift로 보고하지 않습니다.

- legacy 전체 스택 `up`과 모든 `restart` 경로가 호출자 context 및
  SIGINT·SIGTERM·SIGHUP 취소를 전달합니다. 취소된 native 시작·종료 작업은
  실행 경계에서 중단하며, 이미 시작된 장기 실행 서비스를 임의로 종료하지 않습니다.

- **readiness probe의 취소 전파**: HTTP·TCP·command probe가 준비 대기의 취소와
  deadline을 따릅니다. composition plan의 `dva up`도 호출자 context와
  SIGINT·SIGTERM·SIGHUP을 전달합니다.

- **readiness 대기의 실패 전달**: 공통 대기 경로가 `ready_timeout` 초과, native PID 종료,
  호출자 취소를 실패로 전달합니다. `dva up <plan>`은 물론 legacy 전체 스택 `dva up`과
  `dva restart`(스택·plan 양쪽)도 같은 게이트를 지나므로, 준비되지 않은 채 경고만 내고
  0으로 끝나던 명령이 이제 0이 아닌 코드로 끝납니다. `dva up <plan>`은
  SIGINT·SIGTERM·SIGHUP도 대기에 연결합니다.

- `dva up` warns and `dva doctor` reports when an `env_file` entry declares `sops_source` but its target is missing; `dva doctor --strict` now fails in that case.
- `make install` warns when another `dva` earlier on PATH hides the install or no destination is on PATH.

## [0.4.4] - 2026-11-02

### Fixed

- **`env_file` 경로의 미지원 문법과 빈 경로**: `${A:?x}`, `${A:+x}`가 검증을 통과해 문자
  그대로 열리던 문제와, 경로 전체가 빈 값이면 config 디렉터리를 열던 문제를 고쳤습니다. 둘 다
  이제 `unresolved_path` 오류이며 `dva validate`가 미리 경고합니다. 변수 값에 든 `${`도
  `required: false` 항목까지 같은 오류로 멈추므로, 그런 값을 경로에 쓰던 설정은 바꿔야 합니다.
  맨 앞 변수가 비어 절대 경로가 되는 `${E}/.env`, `${PREFIX}/etc/app/.env`도 `required`와
  관계없이 같은 오류입니다. `.`, `/`로 확장되는 경로도 마찬가지이며, 값에서 비롯된 오류는 값 대신
  선언한 경로 문자열만 표시합니다. 빈 `PREFIX`로 루트 기준 경로를 쓰던 설정은 절대 경로를 직접 적거나 `${PREFIX:-/}/etc/app/.env`처럼 기본값을 지정해야 합니다.

- **`dva provision`이 `env_file` 실패에도 실행되던 문제**: 이제 다른 실행 명령처럼 첫 step 전에
  멈추고 0이 아닌 코드로 끝납니다. `--dry-run`도 같습니다.

## [0.4.3] - 2026-11-01

### Changed

- **호환성 변경 — 선언되지 않은 plan environment 거부**: plan이 소유자가 선언하지 않은
  environment를 가리키면 `dva validate`가 실패합니다.

- **호환성 변경 — `env_file` 경로 변수 확장**: 경로의 `${VAR}`, `${VAR:-default}`를 `vars`,
  `environment:`, OS 환경 변수로 확장합니다. 이전에는 문자 그대로 열어 없는 선택 파일이면
  조용히 건너뛰었습니다. 이제 해석되지 않는 참조는 `required`와 무관하게 오류입니다.
  실행·정리·관찰 명령이 멈추고(`unresolved variable reference ${X} in path`, JSON
  `kind: unresolved_path`), `dva doctor`와 `dva validate`가 보고하며 각 `--strict`에서
  실패합니다. 해당 변수가 없는 환경에서는 기본값을 넣거나 변수를 정의하세요. 값에 남은
  `${X}`는 런타임 동작이 그대로이며 `dva doctor --strict`에서만 실패합니다.

### Deprecated

- **`modes`/`default_mode` 제거 예정**: v0.5.0부터 스키마가 거부합니다. 그전까지 동작하며
  `dva config migrate`로 `plans`로 이관하세요.

### Added

- `dva status --all`: `default_plan`과 무관하게 선언된 전체 stack을 조회합니다.

- **패키지 경계 검사**: `tools/archcheck`가 `internal/` 패키지별 허용 import를 검사하고
  `make lint`에서 실패시킵니다. 의존 방향이 문서 설명에서 기계 검증 규칙이 됩니다.

- **독립 root의 native child CI 구성**: native step에 `child_ci: independent-root`를
  선언하면 하위 프로젝트의 고유 CI를 부모 deadline·협력적 worker 예산 안에서 실행합니다.
  전체 ancestor lock과 순환을 검사하며 취소·receipt·정리를 연결합니다. 생략 시 기존 중첩
  거절을 유지하고 OCI step에는 선언할 수 없습니다. Manifest schema는 새 optional 필드를
  반영해 1.9 → 1.10입니다. [구성 계약](docs/ci-child-composition-proposal.md)을 따릅니다.

- **유한 OCI CI 단계**: `run` 대신 `oci`를 선언해 digest로 고정한 로컬 Docker image에서
  fixture를 실행합니다. Linux cgroup-v2의 실제 PID·memory·swap·CPU 제한을 실행 전에 확인하며
  설정·환경·입력을 격리하고 출력·시간·CID 기반 정리 결과를 구분합니다.
  지원 범위와 강제 종료 한계는 [OCI 단계](docs/ci-oci-steps.md)를 따릅니다.

### Fixed

- **`dva config validate --strict`**: `plans` 미정의 안내(ℹ)만으로는 실패하지 않습니다. `plans` 없는
  bare lifecycle은 `dva init`이 생성하는 지원 구성입니다.
- **`dva init` 스캐폴드**: Compose에 `app` 서비스가 없으면 없는 서비스를 가리키는 interaction을 만들지
  않고, `package.json`에 없는 npm 스크립트를 넣지 않으며, 섹션을 표준 순서로 출력합니다.
- **스킬 다운그레이드 방지**: `dva skill status`가 `outdated`·`newer`·`differs`를 구분하고,
  `dva skill install`은 더 새로운 릴리스가 설치한 스킬을 `--allow-downgrade` 없이 교체하지 않습니다.
- **`make test`**: 상속된 `GOFLAGS`에 `-trimpath`가 섞여 경로 기반 테스트가 깨지던 문제를 고쳤습니다.
- `dva down <plan>`, `dva stop <plan>`이 plan의 compose profile을 넘기지 않아 profile 서비스가
  계속 실행되던 문제를 고쳤습니다.
- plan 경로의 `dva status --json`이 JSON을 출력합니다.
- **알 수 없는 interaction runner 거부**: `runner:` 오타가 조용히 compose로 실행되던 동작을
  없앴습니다. `dva config validate`, `dva run`, `--dry-run` 모두 오류로 거부합니다. 허용값은
  `compose`, `docker-compose`, `docker_compose`, `kubectl`, `local`이며, 기존에 조용히 compose로
  실행되던 `runner: native`도 이제 거부됩니다.

- **설치된 스킬의 초기화 경로**: `dva skill status`가 바이너리보다 뒤처진 설치를 `outdated`로
  표시합니다. `dva-config`에 `dva init` 절차를 추가하고 `dva init` 안내에서 `am`을 선택 사항으로
  분리했습니다. 스킬의 저장소 전용 경로와 Claude 전용 명령 주입을 제거해 모든 런타임에서 동일하게
  동작합니다.

- **CI의 불필요한 하위 프로젝트·실행 설정 검증**: root CI는 root 환경과 CI 프로필만 사용하므로
  child import 및 stack·remote·plan·endpoint 최종화를 생략합니다. `--project`는 선택 child를
  읽고, 기본 설정 로드와 전체 검증은 모든 import를 계속 확인합니다 (ISSUE-534).

## [0.4.2] - 2026-10-24

### Fixed

- **ldflags 없는 빌드의 `dva version` commit**: ldflags가 commit을 넣지 않은 빌드가 `dev` 대신
  build info로 무엇을 설치했는지 보고합니다. checkout 안의 빌드(`go install ./cmd/dva`)는 VCS
  revision에 `(vcs)`를 붙여, 변경이 있던 tree면 revision 뒤에 `-dirty`도 붙여 보고하고, module
  설치(`go install …@vX.Y.Z`)는 SHA로 오인하지 않도록 `unknown (module vX.Y.Z)`를 보고합니다.
  `--json`은 출처를 `commit_source`(`ldflags`·`vcs`·`module`·`default`)로, module 설치의 버전을
  `module_version`으로 함께 줍니다. GoReleaser·`make build`의 stamp는 그대로 우선해 맨 SHA로
  출력되고, VCS 정보가 없는 빌드(`-buildvcs=false` 등)는 계속 `dev`를 보고합니다 (ISSUE-533).

## [0.4.1] - 2026-10-23

v0.4.0 tag는 GitHub Release와 배포 산출물 없이 남았습니다. Release 생성 요청이
Workflows 권한이 없어 거부됐고, 그 권한을 받는 대신 공개 방식을 바꿨기
때문입니다(아래 Changed). v0.4.1은 아래 변경과 함께 0.4.0 섹션의 변경을 처음으로 공개하는
릴리스입니다.

### Added

- **`dva ci --subproject <name>`**: root의 CI 프로필을 그대로 실행하면서, root가 선언한
  subproject 이름을 `DVA_CI_SUBPROJECT`로 단계에 내보냅니다. DevBox가 사이트 배포 전에
  `ce task gate --bindings-root "$DVA_CI_SUBPROJECT"`로 그 사이트 카드의 binding만 돌리는
  진입점입니다. 선언되지 않은 이름과 `--project` 조합은 실행 전에 거부합니다 (ISSUE-523).
  receipt의 `subproject`가 단계가 받은 이름을 기록하므로, 같은 root 프로필의 사이트별
  receipt를 receipt만으로 구분할 수 있습니다. 플래그 없는 실행은 이 필드를 생략합니다.

- **CI receipt의 측정 commit**: Git 입력 attestation이 있으면 `dva ci` receipt의
  `attestation.commit`에 실행 시작 시점의 `HEAD` SHA를, `attestation.dirty`에 root 아래
  입력이 그 commit과 달랐는지를 기록합니다. 마지막으로 통과한 commit을 receipt만으로
  찾을 수 있습니다. Git이 아니거나 commit이 없는 root는 생략하며, 기존 receipt도
  그대로 읽습니다. 상위 저장소의 ignored 경로 아래 root(예: `tmp/develop-view/...`)는
  의도적으로 commit을 기록하지 않으므로, 그런 소비자는 디렉터리 이름 우회를 유지합니다(ISSUE-521).

### Changed

- **공개 릴리스는 tag를 먼저 push합니다**: GoReleaser 설정이 `target_commitish`를 더 이상
  보내지 않아 Release API가 tag를 만들지 않고, 사람이 push한 tag에 Release만 만듭니다.
  `.github/workflows/`를 바꾼 commit에 Release API로 tag를 만들면 GitHub가 Workflows write를
  요구하므로, 릴리스 자격은 Contents 권한만으로 충분해집니다. `release-preflight`는 remote
  tag 부재 대신 remote tag가 release commit을 가리키는지(annotated tag는 peel)를 요구하고,
  `release-postflight`는 Release의 `targetCommitish`가 아니라 remote tag로 commit identity를
  판정합니다 (TASK-532).

### Fixed

- **doctor command의 종료 신호**: 사용자 `type: command` 검사가 신호로 종료되면 JSON
  `command.signal`이 `SIGTERM`처럼 신호 이름을 기록하고, finding은 "command exited
  non-zero" 대신 `command terminated by SIGTERM: <command>`로 실제 종료 원인을
  표시합니다. `exit_code: -1`과 `error_classification: "signal"`은 그대로입니다(ISSUE-530).

- **입력 0개 CI attestation**: 상위 저장소의 ignored 경로처럼 Git 입력을 하나도 읽지 못한
  root는 빈 입력의 sha256으로 `available: true`를 보고하지 않고, `available: false`와
  `reason`을 기록합니다. Git이 아닌 root도 같은 `reason` 필드로 이유를 남깁니다(ISSUE-531).

## [0.4.0] - 2026-10-21

### Changed

- **CI Rust worker 기본값**: `ci.profiles.<name>.tool_jobs`를 지정하면 단계별 도구
  worker를 고정하고, 생략하면 논리 CPU 4개 상한과 단계 병렬도에서 계산합니다.
  기본 `RUST_TEST_THREADS=1`과 Go 실행 정책은 유지하며 기존 빌드는 `tool_jobs: 1`로
  재현할 수 있습니다.

- **제품 목적과 에이전트 문맥 정리**: 일관된 개발 환경 구성, 암호화된 환경 입력,
  가상환경·네이티브 실행과 테스트를 기능 채택 기준으로 명시했습니다. 제품 설명과
  설정 생성 안내를 같은 목적으로 정렬하고 저장소 운영 정보와 분리했습니다.

- **검증 스킬 책임 분리**: `dva-ci`는 프로필·시간 제한·잠금·로그·receipt 계약에
  집중하고, 검사 선택과 기술별 방법은 quality의 verification 스킬로 연결합니다.
  좁은 검사와 전체 게이트의 증거 범위 및 통합 전 중복 실행 방지 규칙을 명시했습니다.

- **개발·검증 내부 정리**: config·CLI·lifecycle·CI·스킬 설치 등의 소스를 책임 단위로
  분리하고, native 테스트의 호스트 상태 격리와 미사용 오류 검사 호출을 보완했습니다.
  새 사용자 명령과 지원 범위는 아래 기능 항목과 USAGE.md의 지원표를 따릅니다.

- **현재 상태 문서 정합화**: 공개 v0.3.0과 최신 소스의 기능을 사용법의 지원표로 구분하고,
  빠른 시작을 named plan으로 통일했습니다. 다음 릴리스의 인수 기준은 ROADMAP.md가
  소유합니다. 런타임 동작 변경은 없습니다.

- **구성 발견 진단 보완**: Make include의 trailing comment와 pattern rule도 discovery가
  해석합니다. interaction에 이미 가려져 아무 효과가 없는 `suggestion_ignore`는
  warning으로 보고하되 validation을 실패시키지 않습니다.

### Fixed

- **doctor command 진단**: 설정 디렉터리에서 사용자 명령을 실행하고 자식 종료 코드와
  timeout을 구분하는 증거를 제공합니다. 도구 준비와 품질 검사를 구분하는 기존 DVA
  스킬 안내를 추가했으며, 도구 버전·설치 계약은 소유 프로젝트에 유지합니다.

- **커밋 메시지 문단 검사 정합성**: 일반 메시지의 제목·본문 사이 빈 줄이 없으면
  commit-msg hook이 거부해, Git subject 이력 검사에서 뒤늦게 실패하는 재발을 막습니다.
  생성된 merge/revert 예외와 정상 메시지 동작은 유지하며 기존 공개 이력은 수정하지 않습니다.

- **실행 중 CI 단계 증거 보존**: step 배정·완료 때 receipt를 atomic checkpoint로
  기록해 supervisor 강제 종료 뒤에도 마지막 단계와 배정 시각을 확인할 수 있습니다.
  허용된 숫자 worker 설정만 선택적 `worker_budget`으로 기록합니다. 미완료 stale
  상태를 성공으로 바꾸거나 종료 시각을 추정하지 않습니다.

- **Kubernetes Secret 전송 전 검증 보완**: null 값과 잘못된 Secret 이름을 전송 전에
  거부하며, 명시한 kubeconfig·context만 사용하도록 preflight를 보강했습니다.

- **만료 Access 토큰 판정 (TASK-495)**: 성공 종료만으로 인증됨으로 판정하지 않고,
  `access token --app`의 stdout이 비어 있으면 인증되지 않은 것으로 처리합니다.

- **dva 스킬의 build 설명**: 번들 `dva` 스킬이 `dva build`를 `dva run build`의 생략형으로
  설명하던 오류를 고쳤습니다. `dva build`는 hook을 실행하는 lifecycle 내장 명령이고,
  `dva run build`는 hook을 건너뛰는 interaction runner입니다(ISSUE-516).

- **composition child의 Compose 대기**: `dva up`/`dva restart <composition>`에서 DVA
  `health_checks`가 없는 compose entry도 Compose `--wait`를 유지해, 다음 wave가 준비되지
  않은 서비스 위에서 시작하지 않습니다. health check가 있는 entry는 기존처럼 wave
  경계에서 기다리며, `--no-wait`는 둘 다 끕니다(ISSUE-527).

- **손상된 pidfile의 신호 차단**: native·tilt·sam·serverless 백그라운드 프로세스의 pidfile이
  1이나 DVA 자신의 프로세스 그룹을 가리키면 `dva down`/`stop`/`status`가, mode health check의
  pidfile이 그러면 `dva down`/`stop`이 `kill(-1)`처럼 사용자의 다른 프로세스에 신호를 보내지
  않고 오류로 멈춥니다.
  오류는 확인하고 지울 pidfile 경로를 함께 표시하며, pidfile은 그대로 남습니다(ISSUE-525).


### Added

- **`dva config env reseal`**: `.sops.yaml`의 생성 규칙이 바뀌었을 때 선언된
  `env_file`의 기존 `sops_source`를 같은 경로에 재암호화합니다. 평문 target은
  읽거나 쓰지 않으며 실패하면 원래 암호화 source를 유지합니다.

- **Cloudflare Access 터널 선언 (TASK-459)**: kubectl/helm 엔트리에 `tunnel:`을
  선언하면 docs/68의 접속 선행조건을 DVA가 관리합니다. 실행 동사가 엔트리 전에
  인증(interactive 로그인 또는 service-token 환경변수)을 확인하고 cloudflared
  access tcp를 띄워 준비를 기다렸다가, 명령이 끝나면 자신이 시작한 프로세스만
  닫습니다. 이미 리슨 중인 포트는 소유자를 알 수 없어 재사용하지 않고 실패하고,
  JWT는 출력·로그에 절대 나오지 않습니다. `dva doctor`에 설치·인증 상태 행이
  추가됐습니다. 예시: `examples/tunnel-remote.yml`. 실제 Cloudflare Access 애플리케이션을
  통한 터널 개통·종료는 이 릴리스에서 검증하지 않았습니다.

- **Kubernetes Secret 전송 목적지 (TASK-458)**: `dva secret push`가 `provider: kubernetes`를
  받습니다. SOPS로 암호화한 k8s Secret YAML에서 선언한 키만 골라 dev 클러스터의 이름 붙은
  Secret에 stdin apply로 적용합니다. `environment: dev` 선언이 필수이고(plan 환경·context
  이름에서 추론하지 않음), `kubeconfig`와 `context`도 명시해야 합니다 — 암묵적 `KUBECONFIG`
  환경변수는 자식 프로세스에서 제거합니다. server-side apply(field manager `dva`)로 매핑 키만
  소유하므로 DVA는 매핑 키만, chart는 `existingSecret` 참조로 소유를 나눕니다. 같은 Secret의
  키를 client-side `kubectl apply`로 쓴 적이 있으면 kubectl의 소유 이관 때문에 그 키는
  지워지므로, 함께 쓰는 키는 helm·`kubectl create`·server-side apply로 씁니다(ISSUE-529).
  `dva config validate`도 이 목적지를 provider별 schema로 검증합니다(ISSUE-528). 새
  `dva secret status <target>`은 kubernetes 대상의 존재 여부와 키 이름 대조를 값 없이
  보고합니다.

- **`sops_source` 누락을 알려주는 경로**: 설정 루트에 sops 흔적(`.sops.yaml`, `*.enc`,
  `*.sops.*`, `secrets.sources.*.sops`)이 있는데 어떤 `env_file` 엔트리도 `sops_source`를
  선언하지 않으면 `dva doctor`가 advisory 행과 붙여넣을 수 있는 선언 예시를 보여줍니다.
  `dva config env`의 `no_encrypted_env_entry` 메시지도 같은 예시와 감지된 파일을 담습니다
  (code는 그대로). agent-mesh flow와 `dva-config` 스킬의 스키마·규칙·체크리스트가 이제
  `sops_source`를 가르칩니다.
- **`dva init`이 sops 암호화 후보를 감지해 `env_file`을 선언 (TASK-441)**: 프로젝트 루트에
  sops로 암호화된 것으로 보이는 파일(`*.enc`, `*.sops.*` 등)이 있으면 생성되는 `dva.yml`에
  `env_file: [{path, sops_source}]` 엔트리를 함께 써 넣습니다. `.sops.yaml`만 있고 실제
  후보 파일이 없으면 아무것도 추가하지 않습니다 — 존재하지 않는 파일을 `sops_source`로
  가리키지 않습니다.

### Compatibility

- 새 선언은 기존 v0.3.0 바이너리에서 사용할 수 없습니다. 실제 지원 범위는
  [사용법](USAGE.md#버전과-지원-범위)을 따릅니다.

## [0.3.0] - 2026-09-23

### Added
- **stack 엔트리의 `optional`·`primary`와 `runners.native.post_build`** (TASK-319): 네 건의
  dogfood 마이그레이션에서 나온 native 엔트리 표현력 결함을 덮습니다. `optional: true`인
  엔트리는 선언된 디렉토리가 없으면 plan 해석 단계에서 **그 엔트리만** 빠지므로, 체크아웃되지
  않은 subproject 하나가 plan 전체를 실패시키지 않습니다 — 봐주는 것은 없는 디렉토리뿐이고
  런타임 실패는 그대로 실패입니다. `post_build`는 build 성공 뒤 같은 dir/env에서 돌고, build가
  실패하면 건너뛰며, 자신이 실패하면 빌드를 실패시킵니다. `primary: true`는 대표 엔트리 선택을
  `order`·이름순 추론 대신 명시하게 합니다(둘 이상이면 warning + 이름순 첫 번째)
  ([USAGE.md](USAGE.md))
- **interaction `destructive:`와 agent-deny 투영** (TASK-321): 데이터 손실을 유발할 수 있는
  interaction에 `destructive: true`를 선언하면 자식 서브커맨드가 이를 상속하고
  (`destructive: false`로 끌 수 있습니다), `dva agent-deny install --scope project`가 해당
  명령들에 대한 `Bash(dva <name> *)`·`Bash(dva run <name> *)` deny 패턴을 Claude Code
  설정으로 투영합니다 ([USAGE.md](USAGE.md#interaction-파괴적-명령과-agent-deny-destructive))
- **plan `alias`와 단일 부모 `extends`** (TASK-307): `alias`는 다른 plan을 그대로 가리키는
  별칭이고(`description` 외의 필드와 공존 불가, 체인은 최대 10단계까지 허용, 순환·자기참조·미정의 참조와 깊이 초과는 검증 에러),
  `extends`는 부모를 기반으로 필드를 덮어씁니다 — 스칼라는 자식 우선, `vars`는 키 병합,
  `entries`는 `name`으로 매칭해 같은 이름이면 서비스 합집합이 아니라 통째로 교체합니다.
  단일 부모, 깊이 3단계, `composes:` plan은 `extends` 불가입니다
  ([USAGE.md](USAGE.md))
- **interaction 훅을 plan 단위로 좁히는 `plans:` 필터** (TASK-331): `interaction.up.after`가
  커맨드 이름에만 묶여 있어 plan이 둘 이상이면 모든 plan의 `dva up`에서 훅이 돌았습니다.
  훅 항목의 `plans:`가 그 훅이 붙을 plan을 고르며, `plans:` 없는 항목은 이전처럼 전체에
  적용됩니다
- **억제를 침묵이 아니라 선언으로 만드는 수단** (TASK-309): 루트 자동탐지 규칙에만 적용되는
  `drift_ignore` glob과, 소스 종류 단위 opt-out인 `suggestions: {makefile, package_json}`이
  추가됐습니다. 선언됐는데 없는 파일이나 없는 서비스를 참조하는 interaction은 `dva up`이
  깨지는 상태이므로 억제 대상이 아닙니다
- **import한 plan·provision 프로파일의 identity 노출** (TASK-366): `dva manifest`,
  `dva ls --json`, `dva provision --list --json`이 import된 plan과 provision 프로파일에도
  `owner`/`aliases`/`alias_of`를 실어 보냅니다 — TASK-333이 interaction에 한 것과 같은 모양입니다
- **compose가 만들 수도 pull 할 수도 없는 이미지를 진단합니다**: `compose up` 실패 뒤
  `compose config --format json`으로 `build:` 없이 `image:`만 선언한 서비스를 찾고
  `docker image inspect`로 로컬에 없는 것을 골라 `MissingLocalImageError`로 보고합니다.
  `DockerDaemonError`·`ComposeConfigError`에 이은 세 번째 구성원이며, **판정이 아니라 후보
  목록**입니다 — compose가 첫 거부 이후 남은 pull을 취소하므로 원인 이미지와 그 여파를
  존재 여부만으로 구별할 수 없습니다. 프로브는 성공한 up에서는 돌지 않고, `up`이 고른 서비스
  범위로 한정되며, 전체 진단에 20초 deadline이 걸려 멈춘 데몬이 `dva up`을 붙잡지 못합니다
- **`dva doctor`가 이미 커밋된 transient 상태를 보고합니다**: ignore 규칙은 다음 커밋을
  규율할 뿐 index에는 아무 말도 하지 않으므로, 규칙이 생기기 전에(혹은 `-f`로) 커밋된
  `.sb/dva/` 경로는 계속 커밋되면서도 기존 검사 전부에서 건강하게 보였습니다. doctor가 이제
  추적 중인 transient 경로를 찾아 `git rm -r --cached` 조치를 함께 출력합니다
- **`dva init`이 native 선언을 탐지하고 dry run에서 생성될 config를 보여줍니다**: 탐지된
  native 선언에서 엔트리를 만들고, `--dry-run`은 무엇을 쓸지 미리보기로 출력합니다
- **semantic 경고 2종**: plan 엔트리의 `profiles:`가 그 엔트리의 compose 파일이 정의하지 않는
  프로파일을 가리키면 사용 가능한 이름과 함께 경고하고(`include`/`extends`로 전체 집합을 알 수
  없는 경우는 경고하지 않습니다), 중복된 compose hook 후보를 경고합니다. `--strict`에서는
  exit 1이 됩니다

### Changed
- **provision 마커가 `provisioned-<profile>.marker`로 기록됩니다**: 마커와 모듈이 같은 dot
  디렉토리에 있고 둘 다 사람이 고른 문자열로 이름이 붙어, `provisioned-*`가 사용자의
  `provisioned-base.yml` 모듈을 마커로 오인해 `dva down --purge`가 그것을 지웠습니다. 확장자
  없는 옛 철자는 **읽기 전용으로만** 유지되므로 옛 이름으로 provision 한 저장소가 다시 돌라는
  안내를 받지 않고, 마이그레이션은 하지 않습니다 — `--purge`가 지우면 다음 실행이 새 이름으로
  씁니다. `--purge`가 지울 수 있는 범위도 `.yml`/`.yaml`/`.md` 같은 사람이 쓴 확장자를 제외하는
  쪽으로 좁혀졌습니다
- **doctor의 gitignore 진단이 모듈 루트마다 따로 판정합니다**: 루트만 묻던 게이트는 monorepo
  에서 틀린 자리를 봤습니다 — subproject가 자기 디렉토리 아래 모듈을 두면 루트는 모듈이 없어
  보였고 blocked-modules 행이 실제 발견 위에서 침묵했습니다. 이제 각 루트가 자기 모듈과 자기
  probe로 판정되고, finding은 막힌 루트를 config 디렉토리 기준 상대 경로로 이름 짓습니다.
  git이 답하지 못한 클래스는 행 전체를 **미판정**으로 만듭니다 — 부분 판정을 네 클래스 전체에
  대한 판정으로 출력하지 않습니다
- **USAGE.md의 `yaml dva.yml` 예제가 CI에서 검증됩니다** (TASK-357): `yamlcheck`가 표시된
  블록을 schema와 semantic 경고 규칙에 통과시키며, 하드 에러 0·경고 0을 요구합니다. 주석이
  달린 블록이 0개면 무효한 통과를 막기 위해 실패합니다

### Fixed
- **필수 환경 입력 오류를 `dva run` 실행 전에 차단합니다**: 필수 `env_file` 누락·파싱
  오류는 일반 실행, dry-run, destructive 확인 전에 실패합니다. 선택 입력의 부재는 허용하며,
  import한 interaction은 소유 child의 환경을 검사합니다
- **process runner가 종료를 확인한 뒤 상태를 지웁니다**: SIGTERM 뒤 최대 5초 또는 호출
  context까지 기다리며, 실패·취소 시 PID와 로그를 보존해 살아 있는 프로세스를 잃지 않습니다
- **typed runner override가 상속 설정을 보존합니다**: 값이 있는 scalar는 덮어쓰고 map은 키별로 병합하며
  명시한 list는 교체합니다. 일부 필드만 바꿀 때 나머지 runner 설정이 사라지는 문제를 고칩니다
- **native readiness의 무한 대기를 막습니다**: 준비 전에 프로세스가 종료하면 PID·로그
  경로를 포함해 실패하고, composition readiness는 엔트리 `ready_timeout`(기본 30초)을 지킵니다
- **`dva config migrate`가 원본 포매팅을 보존합니다**: CRLF 구분자와 균일 CRLF 출력, 끝에 붙은
  주석 문단, keep-chomp(`|+`) 스칼라의 빈 줄이 그대로 남습니다. 표현할 수 없는 섹션 순서는
  이유를 설명하고, anchor가 걸린 섹션의 안전하지 않은 재정렬은 차단합니다
- **optional 엔트리 skip이 모든 plan verb에서 보고됩니다**: 일부 verb만 경고를 내고 나머지는
  조용히 건너뛰어, 같은 상태가 서 있는 위치에 따라 다르게 보였습니다. 경고는 각 verb가 거부하기
  전에 나오고, `--dry-run` 바깥에서도 나오며, composition 레벨의 build/logs 경고도 복구됐습니다.
  skip 판정은 선언 shape 전체(`dir:`의 모든 형태)와 **선택된 runner** 기준으로 이뤄집니다
- **`drift_ignore`가 symlink된 config 디렉토리를 통과합니다**
- **라우팅 불가능한 import에 대한 경고가 유지됩니다**
- **`dva logs`가 script 타겟을 대상에서 제외합니다** — 로그가 없는 대상을 묻지 않습니다
- **compose 엔트리가 하나일 때 이름 매칭이 그 엔트리를 소비합니다**
- **git 호출에 시간 제한이 걸려 멈춘 git이 모든 커맨드를 붙잡지 못합니다**
- **doctor의 transient 클래스가 디렉토리로 새지 않습니다**: 와일드카드를 가진 pathspec은
  pathname 의미 없이 매칭되어 `*`가 `/`를 넘었고, `provisioned-*`가 커밋된 디렉토리를 잡아
  `--purge`가 절대 건드리지 않을 경로에 대해 `git rm -r --cached`를 출력했습니다. `:(glob)`으로
  pathname 의미를 되돌렸습니다

## [0.2.0] - 2026-09-09

### Changed
- **config 없는 디렉토리에서 `dva`가 셋업 안내를 출력합니다**: 이전에는 전체 help가
  나왔습니다. 이제 프로젝트 config를 찾지 못하면 무엇을 찾았고(`dva.yml`/`dva.yaml`,
  현재 디렉토리부터 위로) 다음에 무엇을 할지를 출력합니다. config가 있으면 이전처럼
  help입니다. `dva --json`은 같은 상황에서 `{"status": "not_configured", "message",
  "next_steps"}`를 냅니다. exit code는 양쪽 다 0으로 그대로입니다.
- **config를 찾지 못했을 때의 힌트가 `dva config init`으로 바뀌었습니다**: 이전 힌트는
  `dva init`이었는데, 실제 커맨드는 `dva config init`이고 `dva init`은 그 alias입니다
  (alias는 유지되므로 기존 스크립트는 그대로 동작합니다). 힌트는 stderr에 따로 붙던
  줄에서 로더 오류 메시지 본문으로 옮겨졌으므로, 오류 텍스트를 grep하던 스크립트는
  확인이 필요합니다. 이 판정은 이제 메시지 문자열이 아니라 `config.ErrConfigNotFound`
  sentinel로 이뤄집니다 — 명시적으로 고른 `DVA_FILE`이 로드에 실패한 경우는 여전히
  다른 오류이고, 안내로 대체되지 않습니다.
- **subproject 이름과 자식 interaction 키에 예약어 규칙이 강제됩니다** (TASK-263 §3):
  두 가지 breaking change입니다. (a) 내장 커맨드와 같은 이름의 subproject를 선언한
  config는 `dva config validate`가 거부합니다 — `subprojects.up`은 `dva up:web`이
  자식의 `web`으로 라우팅되게 만드는데, 같은 철자를 interaction 키로 쓰면 "도달 불가"로
  거부되므로 한 철자가 두 의미를 가질 수 없습니다. (b) 자식 자신의 validator가 거부하는
  키는 부모의 세 주소 형태(`--project`, `p:key` shorthand, `p/key` import) 모두에서
  거부됩니다 — 이전에는 부모를 통해서만 실행되어 "어느 validator가 권위인가"가 서 있는
  위치에 따라 달라졌습니다. 저장소 내 예시·문서·flow에는 해당 이름을 쓰는 곳이 없습니다.
  거부된 키는 `dva ls --project`와 `dva manifest`에서도 unroutable로 표시됩니다.
  규칙은 `Validate()`에서만 돌고 라우팅 경로는 §3 (a) 결정대로 동결돼 있으므로,
  validate를 거치지 않은 config는 여전히 라우팅됩니다
  ([USAGE.md](USAGE.md#예약어-및-자식-검증-규칙))
- **부모의 `exclude_tags`가 자식의 거부보다 먼저 판정합니다**: 부모가 제외한 키는
  `dva ls --project`와 `dva run --project` 양쪽에서 "not found"입니다. 이전에는 ls가
  없다고 하고 run이 있지만 거부한다고 답해 한 철자에 두 답이 나왔습니다.
- **`root`라는 이름의 subproject를 `dva config validate`가 거부합니다** (TASK-333):
  breaking change입니다. `root`는 `dva manifest`와 `dva ls --json`의 새 `owner` 필드가
  "이 dva.yml이 직접 선언한 항목"을 가리키는 값이므로, 같은 이름의 subproject가 있으면
  로컬 항목과 그 subproject에서 import한 항목이 같은 owner를 보고합니다. 이 필드로
  필터링하는 소비자에게는 구별할 두 번째 신호가 없어 문서화가 아니라 거부를 택했습니다.
  라우팅은 바뀌지 않습니다 — `root/web`은 그대로 동작하며, 규칙은 `Validate()`에서만
  돕니다. `root`는 예약어 목록에 **넣지 않았습니다**: 그 집합은 이름을 interaction 키와
  `p:key` 접두사로도 금지하는데 `dva run root`에는 모호한 것이 없습니다
  ([USAGE.md](USAGE.md#subprojects))
- **`ci`, `secret`, `job`이 예약어가 됐습니다** — breaking change입니다. 이 세 이름을
  interaction 키(`ci:build` 같은 namespace 접두사 포함)나 subproject 이름으로 쓴 config는
  `dva config validate`가 **exit 1**로 거부합니다. `--strict`가 필요 없는 hard error입니다
  (`internal/config/reserved.go`, `Validate()`의 `ValidateReservedCommands`와
  `ReservedSubprojectNames`). 예약어 *규칙* 자체는 이미 있었지만 집합에 흔한 단어 셋이
  새로 들어온 것이라, `up`·`manifest`와 달리 실제로 쓰고 있었을 가능성이 높습니다.
  같은 이유로 `kubectl`도 예약어입니다.
- **`dva down <plan> --purge`가 compose 프로젝트 전체를 내립니다** — breaking change이며
  **파괴적**입니다. 서비스를 고르는 plan은 `compose rm`으로 내려서 named volume과 프로젝트
  네트워크에 닿지 못했고, 그래서 `--volumes`와 `--purge`가 둘 다 그것들을 남겼습니다.
  `--purge`는 이제 **선택된 서비스와 무관하게**
  `compose down --remove-orphans --volumes --rmi local`을 돌립니다 — plan이 고르지 않은
  서비스의 named volume, 프로젝트 네트워크, orphan 컨테이너, 로컬 빌드 이미지가 함께
  삭제됩니다. 스크립트에 `dva down <plan> --purge --force`를 걸어 둔 경우 어제까지 남던
  데이터가 사라집니다. 평범한 `down`과 `--volumes`는 서비스 범위를 유지하고 무엇이 남는지
  출력합니다 ([USAGE.md](USAGE.md))
- **참조 무결성 경고 6종이 추가됐습니다** — `--strict`를 쓰는 사용자에게 breaking입니다.
  `dva config validate`가 plan이 선언하지 않은 서비스, 참조되지 않는 environment/site,
  아무것도 바꾸지 않는 entry override, 빈 interaction command, 제거된 CLI
  (`dva stack|app|infra|clean|dev`, `-M/--mode`)를 가리키는 문자열, 고아 health check를
  경고합니다. `--strict`는 semantic 경고를 실패 exit code로 바꾸므로, 어제 경고가 없던
  config가 오늘 CI에서 exit 1이 될 수 있습니다. 이 규칙을 도입한 커밋 자체가 이 저장소
  `examples/` 3개에서 실제로 죽은 config를 찾아냈습니다 — 오탐만 만드는 규칙이 아닙니다.
- **미등록 compose 파일을 한 방향으로 보고합니다** — 역시 `--strict`에서 breaking입니다.
  `compose-*`·`docker-compose-*` 접두사가 autodiscovery에 들어가고, 루트 entry의 compose
  파일과 `include:`로 도달하는 모든 파일의 디렉토리를 훑습니다. 이전의 대칭 비교 대신
  "발견됐지만 등록되지 않음"만 보고하므로, 등록된 파일 옆에 놓인 `compose-foo.yml`이
  없던 경고를 만들고 `--strict`에서 exit 1이 됩니다.
- **`dva init --recursive`가 "이미 있음"을 진척으로 세지 않습니다** — exit code가 바뀌는
  breaking change입니다. 남아 있던 `webui/dva.yml` 하나가 쓸 수 없는 루트를 성공으로
  보고하던 동작을 고쳐, 실제 생성만 셉니다. 부분적으로 scaffold된 트리에 이 명령을 건 CI
  단계는 **exit 0 → exit 1**로 바뀝니다. 함께 템플릿 선택에 `go.work`가 직접적인 언어
  근거로 들어가, go.mod 없는 Go workspace 루트가 `minimal` 대신 `go` 템플릿을 받고
  `--recursive` 스캔에도 잡힙니다. mise·asdf 핀만 있는 디렉토리는 native 전용으로
  분류되어, 0.1.48이 exit 1로 거절하던 자리에서 주석만 담긴 `dva.yml`이 나옵니다.
- **`dva config validate`가 hard error를 전부 모아 한 번에 실패합니다**: 이전에는 첫
  오류에서 멈춰 legacy config를 한 번에 하나씩 고쳐야 했습니다. 이제 모든 검사를 돌리고
  번호 붙은 목록을 출력합니다. `--json`은 `errors[]`로 펼칩니다. exit code와 오류가
  하나뿐일 때의 메시지는 그대로입니다.
- **`dva manifest`의 `schema_version`이 1.5 → 1.8입니다**(전부 추가 전용). 1.5 → 1.6은
  `ci_profiles`와 `ci` 커맨드 항목, 1.6 → 1.7은 항목별 `owner`·`aliases`·`alias_of`,
  1.7 → 1.8은 `secret_targets`·`jobs`와 커맨드 항목의 새 `effects` 필드입니다. **1.7을
  핀한 소비자는 이 릴리스의 바이너리에서 깨집니다.**

### Fixed
- **subproject 하나를 로드하지 못해도 나머지의 `p:key` completion이 남습니다** (TASK-333):
  이전에는 `dva run` completion이 선언된 subproject 전체를 한 번에 로드했고, 그 호출이
  하나라도 실패하면 부분 결과를 버리는 계약이라 이 머신에 없는 sibling 체크아웃 하나가
  **다른 모든** subproject의 colon 형태를 completion에서 지웠습니다 — 정작 `dva run p:key`
  자체는 그대로 라우팅됐습니다. 이제 subproject마다 따로 로드하고 실패한 것만 건너뛰므로,
  completion이 제안하는 집합이 `dva run`이 실제로 받는 집합과 일치합니다.
- **`interaction.<name>.workdir`이 로컬 러너에서도 적용됩니다** — breaking change이고,
  **`Validate()`가 아니라 실행 시점에** 발생합니다. 이 필드는 그동안 compose 러너의 컨테이너
  `--workdir`으로만 쓰였고 호스트 실행에서는 **조용히 무시**됐습니다. 이제 다섯 형태 모두
  실행 전에 chdir하며, 상대 경로는 `dva.yml` 디렉토리를 기준으로 풉니다. 없는 디렉토리는
  `workdir "sub": directory not found (resolved to …)`라는 이름 붙은 오류입니다 — 어제까지
  필드가 무시돼 잘 돌던 config가 오늘 실패할 수 있고, `dva config validate`를 한 번도
  돌리지 않는 사용자에게도 발생합니다. 스크립트가 자기 `cd`를 하고 있었다면 이제 다른
  디렉토리에서 시작합니다. compose 러너의 script fallback은 호스트를 컨테이너 workdir로
  chdir하는 대신 그 workdir을 버립니다 ([USAGE.md](USAGE.md))
- **`${VAR:-default}`가 POSIX 의미대로 확장됩니다** — 확장 의미가 바뀌므로 원칙적으로
  breaking입니다. 이전 정규식 확장기는 `${...}`의 닫는 중괄호를 선택적으로 취급해서, 변수가
  **설정돼 있을 때** `${POSTGRES_USER:-gorisa}`가 `gorisa:-gorisa}`로 확장됐습니다. 이제
  스캐너가 `:-`와 `-`를 구현하고(기본값 자체도 확장, 중첩 지원) 잘못된 형태는 문자 그대로
  둡니다. `:-`를 미지원이라고 하던 validate 경고는 사라졌습니다. 실무 위험은 낮지만(이전
  출력이 깨진 문자열이었으므로) 같은 config가 다른 문자열을 만듭니다
  ([USAGE.md](USAGE.md))
- **`dva config migrate`가 `dva.yaml`도 찾습니다** (TASK-304): 이전에는 `dva.yml`만
  봤기 때문에 legacy 이름을 쓰는 저장소에서는 migrate가 "config가 없다"고 답했습니다.
  이제 loader·`config docs`·migrate가 `config.ConfigFileInDir`(`dva.yml` 우선,
  `dva.yaml` 허용) 하나를 공유하고, legacy 이름을 쓰고 있으면 rename 힌트를 함께
  출력합니다.
- **`dva logs <plan>`·`dva build <plan>`이 plan의 서비스 범위를 지킵니다**: `logs -f`나
  `build --no-cache`처럼 플래그만 넘기면 plan의 서비스 부분집합이 버려져, profile로 켜지는
  서비스가 `dva logs <plan> -f`에서 사라졌습니다. 이제 **이름이 붙은 서비스**만 부분집합을
  대체합니다. `dva build <plan>`은 entry의 compose 파일에서 `build:`를 읽어 image 전용
  서비스를 빼고, 남는 것이 없으면 그렇게 알립니다.
- **`dva --dry-run up <plan>`이 health를 기다리지 않습니다**: entry 단위 health 대기가
  `opts.Wait`만 보고 있어서, http check가 붙은 native entry가 아무것도 띄우지 않은 채 닿지
  않는 주소를 ctx 취소까지 폴링했습니다. 이제 `would wait for` 줄을 출력합니다.
- **중복 plan 경고가 compose 선언을 비교합니다**: composition plan은 entry가 없어서 두
  composition plan이면 무조건 같다고 판정돼 지울 수 없는 경고가 남았습니다. 이제 `Composes`를
  위치별로(`plan`, `order`, `depends_on`, `vars`) 비교하고 어느 것인지 이름을 붙입니다.
  `--strict`를 쓰는 config에서는 이 수정이 오히려 막힘을 풉니다.
- **`dva config env seal`의 "신규 생성 전용"이 쓰기 시점에 강제됩니다**: 부재 확인이
  `sealPreflight`에서만 — 시간 제한 없는 확인 프롬프트와 `sops` 실행 **이전에** — 돌았고
  배치는 `rename(2)`이라 무엇이 있든 덮어썼습니다. 그 창에서 들어온 동시 seal이나
  `git pull`, 편집이 **조용히 파괴**됐습니다. 이제 `link(2)`로 배치해 `EEXIST`로 원자적으로
  실패하므로, 부재 확인 자체가 쓰기입니다.
- **`dva skill install`이 이미 claim된 번들을 안전하게 확장합니다**: 기존 claim을 잘못
  다루던 경로를 고쳤습니다(`internal/skillinstall/claims.go`).
- **Makefile 커버리지 매칭**: `a b: ## desc` 형태의 다중 타겟 줄이 `"a b"`라는 이름 하나로
  읽혀 어떤 interaction과도 매칭되지 않아 영원히 경고하면서 정작 실제 타겟 둘은 보고되지
  않았습니다. 이제 줄을 쪼갭니다. import된 interaction은 `sub/name`으로 키가 잡혀 커버리지
  0으로 세어졌고, 그래서 자식이 이미 제공하는 것을 루트에 다시 선언하라고 권했습니다 —
  `sub/` 접두사를 벗겨 셉니다. `app:build` 같은 namespace 키는 그대로입니다.
- **`dva config migrate`의 힌트 오류**: `compose_profiles`가 mode 이름을 profile로
  렌더링하던 문제, environment 힌트가 schema가 거부하는 키를 가리키던 문제, `provision`에
  안내가 없던 문제를 고쳤습니다. 사라진 `applications` 포트는 endpoint를 제안하고, `dev`는
  같은 명령을 이미 돌리는 interaction을 지목하며, 중복 태그는 Converted 목록에 이유가
  붙습니다.

### Removed
- **interaction의 `env_file:`이 schema에서 거부됩니다** (TASK-266 Stage B):
  `interaction.<name>.env_file`과 `subcommands.*.env_file`은 additional-property 오류이며,
  path-scoped 안내가 최상위 `env_file:`과 커맨드 `environment:`로 옮기라고 지시합니다.
  0.1.48의 semantic 경고는 도달 불가가 되어 제거했습니다. `dva config migrate`의
  Blocked 보고는 그대로입니다.

### Added
- **import된 항목이 출처와 canonical 주소를 밝힙니다** (TASK-333):
  `dva manifest`와 `dva ls --json`의 모든 항목에 `owner` 필드가 실립니다 — 그 항목을
  import한 subproject 이름이거나, 직접 선언한 항목이면 `root`입니다. 모든 항목에 owner가
  하나씩 있으므로 이 필드는 **생략되지 않습니다**. `as:` alias를 준 import는 canonical
  항목에 `aliases`가, alias 항목에 `alias_of`가 붙어 두 주소 중 어느 쪽이 canonical인지
  드러냅니다(해당 없으면 생략되는 "존재 자체가 신호" 계약). 두 마커는 최상위 키에만
  붙습니다 — `subcommands:` 파생 행은 부모 주소를 통해서만 도달하므로 부모 행의 마커가
  답입니다. 사람이 읽는 `dva ls` 표는 바뀌지 않았습니다. 이 항목이 올린 manifest `schema_version`은
  1.6 → 1.7이지만, **0.2.0 전체로는 1.5 → 1.8**입니다(아래 Changed의 manifest
  항목 참조, 전부 추가 전용). `plans:` import는 아직 이 세 필드를 싣지 않습니다
  ([USAGE.md](USAGE.md#subprojects))
- **`dva run --project`가 subproject 이름을 완성합니다** (TASK-333):
  플래그 값 completion이 선언된 subproject 이름을 제안합니다. 경로가 없는 subproject도
  제안되며 실행 시점에 로드 오류를 보고합니다 — 사용자가 자신의 dva.yml에 쓴 이름이므로
  빈 목록보다 진단이 낫습니다.
- **`dva kubectl`이 kubectl 패스스루의 canonical 이름입니다** (TASK-255/TASK-256):
  `dva ktl`은 같은 명령을 가리키는 visible compatibility 이름이며 이 릴리스에서
  deprecate하거나 제거하지 않습니다. 두 이름은 예약어이고, manifest는
  `ktl.canonical_name: kubectl`로 호환 경로임을 표시합니다.
- **`dva ci` — 로컬 CI 프로파일 실행기**: `dva ci [profile]`(기본 `commit`)과 `--project`.
  전역 `--json`·`--dry-run`도 받습니다(`--dry-run`은 해석된 프로파일을 JSON으로 출력하고
  아무것도 실행하지 않음). 하위 명령은 `dva ci status`와 `dva ci logs <run-id>`입니다. config는 최상위
  `ci.profiles.<name>`으로 `description`, `timeout`, `warn_after`, `max_parallel`(1–32),
  `locks[]`, 그리고 `{name, run, depends_on, workdir, environment, timeout}` 형태의
  `steps[]`를 받습니다. `locks[]`는 config 루트와 이름 붙은 공유 자원에 스코프되어 로컬 CI
  실행 사이에서 배타적입니다. `dva manifest`에 `ci_profiles`가 실립니다
  ([docs/53-ci-profiles.md](docs/53-ci-profiles.md))
- **`dva secret push <target>` — sops 소스에서 원격 secret으로**: 최상위
  `secrets.sources.<name>.sops`와 `secrets.targets.<name>`(`provider`, `repository`,
  `source`, `keys`)를 받습니다. `--project`로 자식 프로젝트의 선언을 고르고,
  전역 `--dry-run`은 복호화도 쓰기도 하지 않고 미리 봅니다
  ([docs/62-remote-artifact-jobs.md](docs/62-remote-artifact-jobs.md))
- **`dva job run|status|resume|verify` — 원격 산출물 작업**: `dva job run <name>`은
  `--input NAME=VALUE`(반복), `--wait`, `--verify`, `--with-secrets`, `--project`를 받고,
  `status|resume|verify <run-id>`가 따라옵니다. config는 최상위 `jobs.<name>`으로
  `provider`, `repository`, `ref`, `timeout`, `inputs`, `secret_targets`, 그리고
  `{name, workflow, inputs, images[], result_artifact}` 형태의 `runs[]`를 받습니다.
  `dva manifest`에 `secret_targets`·`jobs`와 커맨드 항목의 `effects`가 실립니다
  ([docs/62-remote-artifact-jobs.md](docs/62-remote-artifact-jobs.md))
- **`plans.<plan>.entries[].profiles`**: plan entry에 `profiles: [rust, monitoring]`을
  선언하면 선언 순서대로 compose 호출의 `--profile` 플래그가 됩니다. `profiles`가 compose가
  고려할 대상을 정하고 `services`가 그것을 좁힙니다. 비어 있거나 없으면 argv는 바이트 단위로
  동일합니다. `dva build <plan>`과 `dva logs <plan>`에도 전달됩니다 — 이것이 없으면 profile만
  쓰는 plan에서 `dva build`가 맨 `compose build`를 내보내 아무것도 출력하지 않고 exit 0으로
  끝나는데 `dva up`은 서비스를 띄웠습니다
  ([docs/40-declarative-stack-and-plans.md](docs/40-declarative-stack-and-plans.md),
  `examples/compose-profiles.yml`)
- **`dva config migrate --write`가 최상위 섹션을 정규 순서로 재배치합니다**:
  `section order:` 권고가 사라집니다. 최상위 키 중복, flow 스타일 루트, yaml.v3와
  `strings.Split`의 줄바꿈 판정이 어긋나는 파일에서는 이유와 함께 `Blocked`로 거부합니다.
  **주의**: 이 기능과 그 손상 사례들(들여쓴 `#`이 `command: |` 스크립트의 마지막 줄을 먹던
  것, 중복 키 panic, `...` 종결자가 아래 섹션 전부를 로더가 조용히 버리는 두 번째 문서로
  만들던 것, 빈 줄 구분자가 블록과 함께 이동해 섹션이 붙던 것, EOF 주석이 맨 위로 올라오던
  것, CRLF·단독 CR 처리 오류)가 **모두 같은 릴리스에 들어 있습니다**. 쓰기 전에 커밋해
  두세요.
- **`dva config migrate`가 stack-select mode를 plan으로 변환합니다**: 키가
  `description`/`stack`/`compose_services`/`endpoint_tags` 안에 머무는 mode는
  `plans.<같은 이름>`이 됩니다. `stack`은 `entries[].name`이 되고 `compose_services`는 단일
  compose entry에 붙습니다. 변환된 mode는 줄 단위로 정확히 제거되고, 비면 `modes:`가
  사라지며, `default_plan`이 없고 해당 mode가 변환됐다면 `default_mode`가 `default_plan`이
  됩니다. 그 외에는 이유를 출력하고 남깁니다(`modes.X: not converted — …`).
  `interaction.clean` 훅은 의도적으로 `down`으로 옮기지 않습니다.
- **`ReportLegacyFields`**: `environments.*.compose_files`, `env_file`의
  `priority`/`interpolate`, 최상위 `health_checks`의 `start`/`start_hint`, interaction과
  `provision`에 남은 `--mode` 잔재를 이름으로 지목합니다.
- **번들 스킬 `dva-ci`**: `dva skill install`이 `dva-ci` 번들을 추가로 씁니다
  (`SKILL.md` + `references/configuration.md`, `execution.md`, `languages.md`).
  `skills/dva`의 `SKILL.md`와 `references/commands.md`에도 CI 자료가 들어갔습니다.
  바이너리에 임베드됩니다.
- **새 예시와 설계 문서**: `examples/compose-profiles.yml`, `examples/devbox-native/`,
  `examples/remote-artifact-jobs/dva.yml`이 새로 들어왔고 기존 예시 넷이 갱신됐습니다(일부는
  위 참조 무결성 경고를 해소하기 위해). 문서는 `docs/53-ci-profiles.md`,
  `docs/55-plan-alias-extends-design.md`, `docs/56-suppression-ergonomics-design.md`,
  `docs/57-devbox-native-lifecycle-guide.md`, `docs/58`~`docs/61`(capability-driven init),
  `docs/62-remote-artifact-jobs.md`입니다.

### Documentation
- **틀린 문서를 철회했습니다** — 아래는 새로 쓴 설명이 아니라, 사용자가 믿고 있었을 수 있는
  **거짓 진술의 취소**입니다. 전부 빌드된 바이너리로 확인한 뒤 고쳤습니다.
  - `interaction.<name>.runner:`에 `local`/`docker_compose`/`kubectl` 밖의 값을 쓰면
    **거부되지 않습니다** — compose 러너로 조용히 폴백합니다.
  - `script_file:`은 compose 러너에서 **컨테이너 안에서 실행되지 않습니다**. 그 보장은 로컬
    러너에만 있습니다.
  - `endpoints.source`는 compose 파일을 **읽지 않습니다**. 포트는 문자열에서 문자 그대로
    가져오고 이름 조각은 scheme만 고릅니다. `source:`가 중복을 없앤다던 안내는 삭제했습니다 —
    표기를 줄이는 것이지 중복을 줄이는 것이 아닙니다.
  - `endpoints.tags`는 `--tags`/`--tag`로 **좁혀지지 않습니다**. endpoint에 닿는 CLI 플래그는
    없고 `plans.<name>.endpoint_tags`와 `modes.<name>.endpoint_tags`만 닿으며, `dva status`는
    endpoint를 전혀 필터링하지 않습니다.
  - `exclude_tags`는 compose 태그를 **거르지 않습니다**. `GetComposeServicesExcluding` 계열에
    테스트 밖 호출자가 없어, `exclude_tags`에 쓴 compose 태그는 오류도 경고도 없이 버려집니다.
    그리고 부모→자식 interaction 경로는 둘이 아니라 **넷**이며 그중 셋만 거릅니다
    (`dva p:k`, `run --project p k`, `ls --project`) — `p/k` import는 거르지 않아, 태그로 숨긴
    interaction이 이름으로 import되는 순간 돌아옵니다.
  - `native`는 `process`의 별칭이고, stdout/stderr는 한 로그 파일로 합쳐집니다.
  - USAGE의 정규 순서 예시를 경고 0으로 검증되는 실행 가능한 파일 전체로 다시 썼습니다
    (이전에는 올바른 형태를 가르치는 바로 그 블록이 `modes:`를 달고 deprecation 경고를
    냈습니다). 번들 스킬 `dva-config`의 schema reference와 agent-mesh flow 둘에도 고쳐진
    `exclude_tags` 범위가 반영됐습니다.

## [0.1.48] - 2026-09-04

### Added
- **`dva config env` — 암호화된 소스에서 `env_file`을 만드는 명시적 브리지** (TASK-245/TASK-246):
  `env_file` 엔트리에 `sops_source`를 선언하면 그 평문 파일이 어느 sops 암호화 파일에서
  나오는지 기록됩니다. `dva config env unseal`이 복호화해 평문 target을 쓰고,
  `dva config env edit`은 암호화 소스만 엽니다.
  `sops_source`는 **로딩에 관여하지 않는 선언 메타데이터**입니다 — 선언 순서, `required`
  의미, 우선순위, `dva config show` 출력은 이 필드가 있든 없든 동일하고, lifecycle 커맨드는
  복호화하지 않으며 복호화된 값을 stdout에 내보내는 커맨드는 없습니다.
  쓰기는 같은 디렉토리의 0600 임시 파일을 거쳐 원자적으로 교체되므로 **어떤 실패든 기존
  target은 바이트 단위로 보존**됩니다. git 추적/미ignore target, 심볼릭 링크 경로 요소,
  설정 루트 밖 경로는 복호화 전에 거절하고, `--force`는 "이미 존재하는 target" 한 가지만
  해제합니다. 지원 플랫폼은 linux와 darwin이며 그 외에서는 fail-closed입니다. 모든 실패는
  exit 1이고(sops의 128/200을 전달하지 않음) `--json` 실패 문서에 `error.code`가 추가됩니다
  ([USAGE.md](USAGE.md#암호화된-소스-브리지-dva-config-env))
- **`dva config env seal`/`show` — 게이트된 평문 암호화·표시 커맨드** (TASK-281/TASK-282):
  `dva.yml`에 `env_bridge:`를 선언하고 `allow_seal`/`allow_show`를 각각 켜야만 동작하며,
  **기본값은 둘 다 꺼짐**입니다. `seal`은 평문 target을 `sops_source` 자리에 새로
  암호화하는 생성 전용 커맨드로, `unseal`과 동일한 원자적 쓰기 경로를 재사용하고 `--yes`
  없이는 암호화할 키 이름을 보여준 뒤 확인을 받습니다. `show`는 `sops_source`를 복호화해
  **제어 터미널(`/dev/tty`)에만** 씁니다 — stdout·stderr·`--json` 문서 어디에도 값이
  나타나지 않고, 제어 터미널이 없으면 sops를 호출하지도 않고 거절합니다. `--json`은 두
  커맨드 모두 지원하지 않으며, `show`는 알려진 자동화 에이전트 환경변수를 보조 신호로만
  사용해 거절합니다(우회 불가능한 보안 경계가 아니며 우회 플래그도 없습니다). `env_bridge:`는
  루트 dva.yml에서만 유효하고 `EnvBridgeIntroducedVersion` 이상의 `version:`을 요구합니다
  ([USAGE.md](USAGE.md#게이트된-sealshow))
- **교차 프로젝트 plan composition** (TASK-260/PLAN-005): root `dva.yml`이 child의 exposed
  plan을 `composes:`로 명시적으로 모아 한 이름으로 `up`/`down`/`stop`/`restart`/`status` 합니다.
  child stack을 flatten하지 않고, wave 순서와 LIFO rollback을 따르며 `--no-rollback`으로
  opt-out 합니다. composition 경로는 `--tag`/`--mode` 같은 whole-stack 전용 플래그와
  `--purge`/`--volumes`를 거절합니다
  ([USAGE.md](USAGE.md), [ARCHITECTURE.md](ARCHITECTURE.md))
- **`dva init`이 검증된 capability에서 plan을 만듭니다** (TASK-249/TASK-250): 고정 3-plan
  템플릿(`local-infra`/`local-dev`/`full-stack`)을 생성하지 않습니다. 탐지된 provider
  closure가 있을 때만 엔트리와 plan을 쓰고, 충돌하거나 증거가 없으면 파일을 쓰지 않습니다.
  기존 템플릿 플래그(`minimal`/`rails`/`node`/`python`/`go`, `--recursive`,
  `--devcontainer`, `--all`)와 `config init` 별칭은 유지됩니다
- **루트 `dva validate`가 `dva config validate`의 visible compatibility route입니다**
  (TASK-257/TASK-258): 동작·플래그·exit code는 같고, manifest는 `canonical_name:
  config validate`로 호환 경로임을 표시합니다. 어느 이름도 이 릴리스에서 숨기거나
  제거하지 않습니다
- **중복·누락 plan 선언을 D6/D7 semantic 경고로 알려줍니다** (TASK-244)

### Fixed
- **agent-mesh flow 프롬프트가 더 이상 유효한 config를 거절하거나 무동작 config를 만들도록
  가르치지 않습니다** (TASK-274): `dva-improve`의 결정적 pre-screen이 `version:` 부재를
  하드 에러로 처리했으나 `schema.json`에는 root `required`가 없어 `version:`은 optional
  입니다 — 같은 파일의 guardrail이 이미 "없으면 생략"이라고 말하고 있었고, pre-screen은
  실제 validator가 받아들이는 설정을 그보다 먼저 거절했습니다. 제거했습니다
  (기존 값을 보존하라는 규칙은 그대로입니다).
- **K8s/Helm stack 추론 규칙이 실제로 동작하는 shape를 가르칩니다** (TASK-274):
  `dva-improve.yaml`과 `dva-improve-guided/00-analyze.yaml`이 runner 이름을 `stack:` 바로
  아래 키로 두고 kubectl에 존재하지 않는 `dir:`을 지정하라고 안내했습니다. 이 shape는
  **검증을 통과합니다** — stack entry가 임의 키를 허용하므로 그 이름의 엔트리가 만들어지고
  runner는 이름에서 추론되며 `dir:`은 무시되어, `kubectl apply`가 매니페스트 없이 도는
  무동작 설정이 됩니다. 두 프롬프트 모두 `stack.<entry>.runners.kubectl`(키: `manifests`,
  `namespace`, `context`, `kubeconfig`)와 `stack.<entry>.runners.helm`(키: `chart`,
  `release`, `namespace`, `context`, `values`, `set`) 중첩을 명시하도록 정정했습니다.
- **guided flow가 `dva doctor` 실패를 "skipped"로 감추지 않습니다** (TASK-274):
  `40-execute.yaml`이 `|| echo`로 exit code를 버려서, Docker 소켓이나 툴체인이 없는 환경이
  정상으로 읽혔습니다. `dva doctor`는 advisory 기본값에서 **사용자 정의 `checks:` 실패에만**
  non-zero를 내므로(빌트인 `[FAIL]`은 exit 0, `checks:` 미선언도 exit 0) 그 exit code가 이미
  "진짜 실패"와 "판정할 것이 없음"을 구분하고 있었습니다. 이제 그대로 전달하며, exit code로
  표현할 수 없는 경우(바이너리가 PATH에 없음)만 별도 분기로 not-applicable을 보고합니다.
- **`dva up --tag app`이 제안하는 명령이 이제 실제로 동작합니다** (TASK-273): plan이 선언된
  프로젝트에서 `dva up --tag app`은 "flags suppress the default plan; name it explicitly:
  dva up <plan> --tag app"으로 답했고, 그 제안을 그대로 실행하면 `unsupported plan flag:
  --tag`가 났습니다 — **안내를 따르는 것이 명령을 깨뜨리는 동작**이었습니다.
  `--mode`/`-M`, `--env`/`-E`, `--tag`/`--tags`/`-T`, `--exclude-tag`/`--exclude-tags`는
  whole-stack 경로 전용이라 plan 경로가 거절하므로, 이제 제안에서 해당 플래그(와 그 값)를
  빼고 어떤 플래그를 왜 뺐는지 함께 알려줍니다. `--force`, `--no-wait`, `--var`, `--purge`,
  `-v`는 plan 경로가 받아들이므로 기존 제안이 그대로 유지됩니다.
  `dva up --help`의 해당 목록과 `dva ai docs`의 옵션 설명에도 경로 조건이 명시됩니다
  (`--var`의 "ignored"와 달리 이 넷은 **거절**되므로 표현을 구분합니다). `build`는
  `parseDvaFlags`를 라우팅보다 먼저 호출해 두 경로 모두에서 `--mode`를 받으므로 예외로
  두었습니다.
- **`clean` 훅 이전 안내가 스키마에 없는 필드를 알려주지 않습니다** (TASK-273): 제거된
  `clean` 빌트인의 훅을 옮기라는 메시지가 `interaction.clean.exec`를 지목했으나
  `interaction_command`에 `exec` 속성은 없어서, 안내를 따르면 죽은 훅 대신 스키마가
  거절하는 설정이 됐습니다. `interaction.clean.command/steps`로 정정했습니다.
- **같은 `dva.yml`과 같은 `.env`가 매 실행 같은 환경변수를 만듭니다** (TASK-277): 한 배치
  안에서 다른 키를 참조하는 값(`B=${A}-derived`)의 결과가 Go의 map 순회 순서에 따라
  달라졌습니다. `MergeVars`가 이제 배치를 순회 순서가 아니라 **의존성 순서**로 해석하므로
  형제 참조는 순회 순서와 무관하게 항상 해석됩니다. 사이클과 자기참조는 병합 이전 값으로
  폴백합니다(OS 환경에 이미 있는 키는 종전과 동일하게 선언값을 통째로 무시합니다 — 즉
  `PATH=${PATH}:/x`는 이 변경 전에도 후에도 PATH에 덧붙이지 않습니다). 파일 *사이*
  순서는 그대로여서, 뒤 파일이 소스를
  재정의해도 앞 파일이 이미 파생한 값을 소급 수정하지 않습니다. `env_file` 외의
  `vars`/`environment` 경로에는 보정 패스가 없어서 미해석 `${VAR}`가 자식 프로세스까지
  그대로 전달됐는데, 그 경로들도 함께 고쳐집니다
- **`dva manifest`가 `down`의 `--purge`/`--force`를 노출합니다**: manifest만 조회하는
  에이전트도 두 플래그를 발견할 수 있습니다 (`--force`는 down에서 `--purge` 확인
  프롬프트 생략 전용)
- **문서의 CLI 표면 서술을 실제 구현에 맞췄습니다**: 예약어 개수 23→24(`skill` 반영,
  docs/43·51과 스키마 레퍼런스), `dva show`는 plan 이름 인자를 받지 않음(docs/40·41·43),
  `dva ls <topic>` 보조 조회는 도입하지 않았음을 명시(docs/41), Tier 4/5 목록의
  `config` 하위 명령·`skill` 정정(docs/43)

### Changed
- **읽을 수 없는 `env_file`이 경고가 아니라 명령별 정책이 됐습니다** (TASK-247/TASK-248):
  required 파일 부재, 읽기 실패, dotenv 문법이 아닌 줄이 있으면 그 소유자의 `env_file`
  값은 하나도 적용되지 않습니다 — 앞선 파일이 성공했어도 마찬가지입니다. `up`/`down`
  계열은 hook·health check·백엔드를 시작하기 전에 exit 1, `status`/`logs`는 자식 없이
  "조회하지 않았음"을 명시한 부분 결과 후 exit 1, `doctor`는 모든 체크를 끝내고 기본
  exit 0(`--strict`는 1), `validate`는 env 파일을 열지 않습니다. root와 imported child는
  각자의 판정만 사용합니다. 진단에는 키·값·파일 내용·병합 개수가 나오지 않습니다.
  **마이그레이션**: 이전에는 `WARN: env_file: ...` 후 계속 실행했으므로, 조용히 무시되던
  잘못된 dotenv 줄은 이제 고쳐야 합니다 ([USAGE.md](USAGE.md#환경-입력이-불완전할-때))
- **`--help` 그룹이 발견 경로 기준으로 재정렬됐습니다**: `manifest`가 advanced에서 core로,
  `status`가 project에서 lifecycle로 이동했고, `show`("Show declared workspace configuration")와
  `status`("Display current workspace and runtime status")의 설명이 선언/런타임 구분을 드러내도록
  바뀌었습니다
- **`dva init`이 Compose-less 경로를 안내합니다**: scaffold 실패 메시지·Next steps 출력·생성되는
  에이전트 가이드가 Compose 파일이 없거나 비표준/멀티 프로젝트 레이아웃에서는 `am run dva-discover`를
  먼저 실행하도록 안내하고, 전체 재작성은 `am run dva-improve -p mode=rewrite` 명시적 opt-in으로만
  권합니다

### Fixed
- **import된 plan이 parent 설정으로 실행되던 문제**: `subprojects:`로 가져온 plan이 child 프로젝트의
  effective config(vars, `env_file`, 프로젝트 루트) 대신 parent의 것으로 실행됐습니다. 이제 각
  imported plan이 자신을 선언한 child config를 소유자로 갖고 그 기준으로 실행됩니다
- **import된 interaction/provision이 parent 설정으로 실행되던 문제**: plan 소유권 수리 이후에도
  imported interaction과 provision profile은 parent의 vars·`env_file`·루트로 실행됐고,
  `dva run --project`는 child의 `environment:`를 base vars 자리에 넣으면서 child의 `vars:`와
  `env_file`을 버렸습니다. interaction/provision도 import 단위 소유자를 갖습니다. 또한 imported
  provision의 마커 파일명에 canonical name(`child/setup`)이 디렉토리 경로로 들어가 기록이 항상
  ENOENT 경고로 끝나던 문제도 수정됐습니다 — 마커 이름을 writer와 reader가 공유합니다
- **Agent Mesh DVA flow가 self-contained로 렌더링됩니다**: `make generate`가 공개 flow에 shared
  library 내용을 내장해, 저장소 checkout 없이도 `am run dva-*`가 동작합니다. 전체 재작성 opt-in
  표기는 `am run dva-improve param.mode=rewrite`에서 `am run dva-improve -p mode=rewrite`로
  바뀌었습니다
- **Helm `Stop`은 설치되지 않은 release를 성공한 no-op로 다룹니다** (TASK-300): 없는
  release를 오류로 올리지 않습니다
- **process `restart`/`stop`은 SIGTERM이 시간 안에 끝나지 않으면 실패합니다** (TASK-299):
  멈춘 프로세스를 성공으로 보고하지 않습니다
- **composition `status`는 dry-run을 강제 해제하고 자식 실패를 집계 종료 코드로 반영합니다**
  (TASK-297)
- **composition `restart`는 자식 단위로 멈추고, 실패하면 이후 자식을 진행하지 않으며
  진단을 남깁니다** (TASK-298)
- **composition rollback은 취소 시에도 진행됩니다** (TASK-291/TASK-296)
- **env-bridge 쓰기는 target 파일의 디렉터리에 고정됩니다** (TASK-284)
- **overlay-split 경고는 compose-file overlay에만 적용됩니다** (TASK-288)
- **plan 경로가 버린 뒤 무시하던 lifecycle 플래그를 거절합니다** (TASK-279)

### Changed
- README와 USAGE의 설치 안내를 `v0.1.48`로 고정했습니다. `MinScaffoldVersion`은
  `0.1.44`입니다 — `dva init`이 내보내는 `version:`은 바뀌지 않습니다.

### Deprecated
- **interaction의 `env_file:`이 폐기 예고됐습니다** (TASK-265/TASK-266):
  `interaction.<name>.env_file`과 `subcommands.*.env_file`은 schema를 통과하고 파싱까지
  됐지만 **읽는 러너도 CLI 경로도 없었습니다** — `required: true`를 적어도 아무것도 강제되지
  않습니다. 0.1.48부터 `dva config validate`가 선언 위치마다 semantic 경고를 내고
  `dva config migrate`가 손으로 고칠 항목으로 보고합니다(파일은 고치지 않습니다).
  **0.1.49에서 schema가 이 필드를 거부합니다.** 대체 수단은 두 가지입니다 — 여러 곳이
  공유하는 입력은 최상위 `env_file:`에, 커맨드 하나에만 필요한 값은 그 커맨드의
  `environment:`에 적습니다. 런타임 동작은 이번 릴리스에서 바뀌지 않습니다(필드는 여전히
  아무 일도 하지 않습니다) — `dva run`, lifecycle 동사, `doctor`, `show`는 구조적으로
  영향받지 않습니다. **단, `dva config validate --strict`는 예외입니다**: 이 경고가 유일한
  문제인 config에서도 `--strict`는 설계상 경고를 실패로 취급하므로 0.1.48부터 exit 0에서
  exit 1로 바뀝니다. CI에서 `--strict`를 쓰고 있다면 위 대체 수단으로 옮기거나 0.1.49 전에
  대응하세요 ([USAGE.md](USAGE.md#interaction의-환경변수-입력))

## [0.1.47] - 2026-08-31

### Added
- 수동 공개 릴리스의 fail-closed preflight/postflight와 안전한 local artifact 정리 명령을
  추가했습니다. immutable tag·commit·version·release-notes digest, remote tag/Release 상태,
  GitHub write-capability, 공개 7개 asset과 다운로드 checksum을 검증합니다.
- [수동 공개 릴리스 런북](docs/52-manual-release-runbook.md)을 추가했습니다. CI snapshot 검증과
  승인된 detached worktree의 수동 공개 경계를 분리하고, 실패 시 immutable identity를 유지하는
  복구 절차를 기록합니다.

### Changed
- 첫 공개 릴리스 `v0.1.46`을 기준으로 README와 USAGE의 설치 안내를 고정했습니다. Go module
  설치는 `@v0.1.46`을 사용하고, 공개 archive 설치는 플랫폼별 자산 선택과 SHA-256
  `checksums.txt` 검증 절차를 안내합니다.

### Fixed
- release cleanup은 저장소 루트의 실제 `dist`·`bin`·`tmp` 디렉터리만 제거하며 symlink나 일반
  파일을 거부합니다. GitHub 오류에 포함될 수 있는 명령 범위 credential 값도 출력 전에 가립니다.

## [0.1.46] - 2026-08-31

### Added
- **Named plan이 유일한 lifecycle 모델입니다** (docs/43): 모든 lifecycle 동사가
  `dva <verb> <plan>` 한 형태로 수렴했습니다
  - `dva build <plan>` / `dva logs <plan>` — 기존 compose/service 기준에서 plan 기준으로 전환.
    엔트리 단위 지정(`dva logs <plan> <entry>`)과 플러그인별 라우팅(compose는 passthrough,
    process/script는 `.dva/logs/<name>.log`) 유지
  - `dva down <plan> --purge` — 볼륨 + 로컬 빌드 이미지 + provision 마커 제거.
    확인 프롬프트를 거치며 `--force`가 답합니다. 비-tty에서는 EOF를 거부로 취급해 중단
  - `--purge` / `-v`는 모든 plan 동사가 **파싱**한 뒤 `down` 밖에서 거부합니다.
    `dva up <plan> --purge`가 파괴적 플래그를 조용히 무시하는 대신 에러로 멈춥니다
- **`dva skill` 커맨드군** (`install` / `status` / `uninstall` / `backup list`): 번들 DVA 스킬을
  AI 런타임 디렉터리(claude-code, codex, opencode, grok, antigravity, agent-mesh)에 에이전트 없이
  결정적으로 설치합니다 (`--scope user|project`, `--runtime` 복수 지정, dry-run 지원)
  - 스킬별 소유권 claim을 XDG state 디렉터리에 기록하고, DVA receipt이 없는 이름 충돌은
    덮어쓰지 않고 거부합니다
  - `install --takeover`는 receipt 없는 DVA-이름 충돌만 백업을 남기고 교체하며,
    `uninstall --restore-takeover-backup`으로 검증된 백업을 복원합니다 — 두 동작 모두 명시적
    `--runtime` 지정을 요구하고, 자동으로 일어나지 않습니다. `backup list`가 보존된 takeover
    백업을 상태 변경 없이 보여줍니다
  - `uninstall`은 수정되지 않은 DVA 소유 설치만 제거하고, `status`는 설치 상태와 로컬 변경
    여부를 런타임별로 보고합니다
- Stack 플러그인 시스템: compose, kubectl, helm, kustomize, tilt, skaffold, podman-compose, process, script, docker, vagrant, sam, serverless, multipass
- 플랫 포맷: 플러그인별 설정을 중첩 없이 최상위에 기술 + `plugin:` 필드로 타입 명시
- 엔트리 이름 기반 플러그인 자동추론 (이름이 플러그인명과 일치하면 `plugin:` 생략 가능)
- `modes.*.stack` 필드: 모드별 특정 stack 엔트리만 실행
- `environments.*.stack` 필드: 환경별 stack 엔트리 필터링
- **설정 병합 시스템** (`mergeFrom`): 필드 레벨 deep merge (모듈/오버라이드 적용 시)
  - map은 key별 merge, list/scalar는 replace
  - `plugin`, `runner` 등 구조적 필드 override 금지
- **시맨틱 검증 경고** (`dva config validate`): 19개 비-치명 검사 + 정규 섹션 순서 검증
  - 중복 stack order, 무거운 인프라 기본 모드 경고, 미해결 환경변수
  - 깊은 서브커맨드 중첩 등
- `dva doctor` command: environment prerequisite checks and setup diagnostics
- Command hooks system (`before`/`replace`/`after`) for hookable lifecycle commands (`up`, `down`, `stop`, `restart`, `build`, `logs`)
- `DVA_CURRENT_UID` special variable (numeric user ID); `DVA_CURRENT_USER` now returns username (string)
- `--exclude-tags` flag on `up`/`down` to skip tagged services at runtime
- `env_file` loading now active in config pipeline

### Changed
- README와 USAGE의 bare lifecycle 설명을 실제 선택 규칙에 맞췄습니다. 완전한 무인자
  action은 명시된 `default_plan` 또는 유일한 plan을 선택하고, 다중 plan에 기본값이 없으면
  거부합니다. plan이 없을 때 `up/down/stop/restart`는 whole-stack, `build/logs`는 primary
  Compose passthrough를 사용하며, `status`는 effective default가 없으면 워크스페이스 전체를
  조회합니다. stack-path flag나 passthrough 인자가 있는 호환 경로도 무인자 규칙과 구분했고,
  기본값 없는 다중 plan에서 `dva up --force`가 whole-stack 경로를 탈 수 있음을 명시했습니다.
- **`dva doctor`가 선택 `env_file`의 누락을 실패로 보고하지 않습니다**: 런타임 로더와
  동일하게 `required: false`인 누락 파일은 건너뛰고, 필수 파일 누락만 진단합니다.
  존재하는 선택·필수 파일은 계속 통과 항목으로 표시됩니다.
- `compose:` / `kubectl:` 최상위 섹션 → `stack:` 섹션으로 통합 마이그레이션
- 모듈 디렉토리 `.dva/` → `.sb/dva/`로 변경
- CLI 구조 변경: lifecycle 동사가 backend 기준(`stack`/`app`/`compose`)에서 **intent 기준
  (named plan)** 으로 수렴 — `dva <verb> <plan>` 단일 세대 (docs/43)
- **`dva doctor` exits non-zero when a user-defined `checks:` entry fails** (built-in checks stay advisory):
  text and `--json` still print full results first; user prerequisites gate `dva doctor && dva up`.
  **`dva doctor --strict`** makes built-in failures count toward the exit code as well (CI adoption;
  default remains advisory so interactive use is not blocked by Docker-not-running etc.)
- **`dva status` exits non-zero when any entry is unrunnable** (TASK-041):
  post-up status summaries still swallow errors so a successful `up` stays exit 0
- **`dva up --force`**: compose only — passes `--force-recreate` (TASK-040);
  help text states the scope; other plugins ignore Force
- **선언된 환경변수가 compose 컨테이너까지 전달됩니다** (TASK-129): `dva run` 경로에서
  `-e KEY=VALUE`가 `-e`를 받는 모든 compose 서브커맨드(`run`, `exec`)에 주입됩니다.
  이전에는 `method: run`이면서 호스트 OS에도 export된 변수만 전달됐고,
  `method: exec`(설정값 또는 실행 중 컨테이너에서 자동 전환된 경우)와 `steps:` 항목은
  아무것도 받지 못했습니다. `profiles:` 사용 시의 `up`은 `-e` 플래그가 없어 제외입니다.
  전달 대상은 병합된 변수 집합 전체입니다 — `env_file`, global `vars`, `environment:`,
  site vars, plan vars, `--var`, 커맨드 자신의 `environment:`. 단 어딘가에 **선언된** 키만
  해당하며, OS 값은 선언된 키를 덮어쓸 뿐 목록을 늘리지 않으므로 선언하지 않은 호스트
  변수는 전달되지 않습니다. `DVA_*`는 계속 제외되고, 키는 정렬되어 argv가 결정적입니다.
  **주의**: `dva.yml`에만 선언한 변수도 이제 전달되므로 이미지에 내장된 값을 덮어씁니다 —
  `PATH`를 선언했다면 exec 시 컨테이너의 `PATH`가 교체됩니다.
  `kubectl exec`은 env 플래그가 없어 해당 경로는 변경 없음
- **값이 없거나 비어 있는 선택 플래그가 무시되는 대신 에러로 멈춥니다** (TASK-211, TASK-213):
  `--mode`/`-M`, `--env`/`-E`, `--tag`/`--tags`/`-T`, `--exclude-tag`/`--exclude-tags` 전 표기에
  대해 값이 없는 경우(`dva up --mode`, `dva up --mode --`), 빈 값(`--mode=`, `--mode ""`),
  공백뿐인 값(`--mode=" "`), 분리 후 비는 값(`--tag=,`, `--tag=a,,b`)이 모두 거부됩니다.
  이전에는 `--mode=`가 "모드 미지정"과 구분되지 않아 `default_mode`가 적용됐고,
  `--exclude-tag=,`는 아무것도 제외하지 못해 **스택 전체가 실행되고 exit 0**이었습니다 —
  범위를 좁히려고 쓴 플래그가 가장 넓은 결과를 냈습니다. 메시지는 형태별로 구분됩니다
  (`requires a value` / `requires a non-empty value` / `requires a non-blank value` /
  `requires non-empty tags`). `--tag=a,b` 같은 정상 목록의 동작은 그대로입니다.
  **아직 닫히지 않은 부분**: 값 자체는 형식상 멀쩡한 두 경우가 남아 있고, 둘 다
  `--exclude-` 쪽이 조용히 **스택 전체를 실행**합니다 — 매칭이 0이면 제외도 0이기 때문에
  좁히기 실패가 넓히기로 뒤집힙니다.
  - 선언되지 않은 태그: `--tag=<오타>`는 아무것도 실행하지 않고 exit 0,
    `--exclude-tag=<오타>`는 스택 전체를 실행하고 exit 0 (TASK-214)
  - 값을 빠뜨리고 다음 플래그를 이어 쓴 경우: `--exclude-tag --tag=x`는 `--tag=x`를
    제외 태그 *값*으로 삼아 스택 전체를 실행하고 exit 0 (TASK-215).
    `--exclude-tag --`와 줄 끝의 `--exclude-tag`는 TASK-211이 이미 거부합니다

### Removed
> **Breaking.** 아래 표면은 `0.1.16` 이후 master에만 존재했고 태그된 릴리스에 포함된 적이
> 없습니다. `0.1.16`에서 올라오는 경우 영향받지 않습니다. master 빌드를 쓰고 있었다면
> `dva config migrate`가 `applications:`와 `stack.*.order`를 자동 변환합니다 (`--write`로 적용).

- **`dva stack` / `dva app` / `dva infra` / `dva clean` 커맨드** (docs/43): 예약어 4개가
  빠졌습니다 (27개 → 23개; 같은 릴리스에서 `dva skill`이 추가되어 이 릴리스의 예약어는
  **24개**입니다). lifecycle 동사가 plan/stack/app 3중 복제였고, 그중 plan만이
  사용자가 실제로 표현하려는 것(의도)에 대응했습니다
  - `dva stack up <entry>` → plan에 해당 엔트리만 담아 `dva up <plan>`
  - `dva app up` / `dva app up <app> --dev` → 엔트리를 각각 선언하고 plan이 선택
  - `dva infra up/down` → 위임이었을 뿐이므로 대응하는 plan 동사
  - `dva clean` → `dva down <plan> --purge`
- **`applications:` 섹션** 및 `ApplicationConfig` / `AppVariant` / `AppExecPaths` 타입,
  `modes.*.applications` 필드: 앱 프로세스는 `native` 러너를 쓰는 stack 엔트리입니다.
  `AppManager`(~830줄)와 포트 소유권 추적도 함께 제거됐습니다
- **`--dev` / `--docker` 플래그**: 엔트리는 `run` 명령 하나를 선언합니다. hot-reload 변형은
  별도 엔트리로 선언하고 plan으로 고릅니다
- **`clean`이 hookable에서 빠졌습니다**: hookable 커맨드는 7개에서 **6개**
  (`up`/`down`/`stop`/`restart`/`build`/`logs`)로 줄었습니다. `interaction.clean.before`를
  쓰던 설정은 이제 `dva validate`가 **exit 1로 거부**합니다 — 경고가 아니라 에러인 이유는,
  훅이 붙을 커맨드가 없어진 상태에서 `before: [backup]`이 그냥 실행되지 않으면 출력은
  정상이고 신호는 전혀 없기 때문입니다
- **`applications.<app>.health.required`** (TASK-118 strict readiness): ⚠️ **기능 손실**.
  헬스체크가 끝내 통과하지 않을 때 non-zero exit하던 opt-in 엄격 모드로, plan 경로에
  등가물이 없습니다 — 엔트리 헬스체크는 advisory입니다. `dva config migrate`가 이 키를
  버리면서 리포트에 명시합니다. 대안은 `checks:` 엔트리 또는 interaction 커맨드로 게이팅.
  자세한 내용은 [docs/43](docs/43-command-surface-restructure.md) §16

### Fixed
- **`migrate`가 읽는 곳 없는 필드를 조용히 옮기던 문제**: `applications.<app>.health.required`가
  `stack.<entry>.health_checks`로 그대로 복사됐습니다. `HealthCheckConfig`에 그 필드가 없고
  엔트리 스코프 `health_checks` 스키마에 `additionalProperties: false`가 없어서, 변환 결과는
  `dva validate` exit 0을 받고 `VerifyMigrated`도 통과한 뒤 **아무 동작도 하지 않았습니다**.
  `port`가 눈에 보이게 사라지는 것보다 나쁜 형태였습니다 — 눈에 보이게 남아있고 무력함.
  이제 키를 버리고 리포트에 사유를 적습니다 (클래스 차원의 게이트는 TASK-182)
- **존재하지 않는 명령을 안내하던 에러 메시지**: git source 캐시가 설정된 ref와 어긋날 때
  `dva infra update <name>` 실행을 권했는데, 그 커맨드는 제거됐습니다. git source는 없을 때만
  clone하고 자동 pull하지 않으므로(재현성), 캐시 디렉토리를 지우는 것이 곧 재clone입니다 —
  메시지가 그렇게 안내합니다
- **`runners.native.build` / `runners.native.env`가 선언만 되고 실행되지 않던 문제**:
  `schema.json`이 두 필드를 광고하고 `decodeRunnerNode`가 디코딩까지 했지만, native→process
  강등 지점(`applyRunnerConfig`, `materializeResolvedEntry`)이 둘 다 버렸습니다
  (`ProcessPluginConfig`에는 `Env` 필드 자체가 없음). `env`는 resolver 병합 사슬의
  `stackEntry.Vars` 직후로 들어가고(러너 한정 선언이므로 엔트리 전역 vars보다 좁게, plan/override
  vars보다는 약하게), `build`는 plan-aware `dva build <plan>`이 실행자가 됩니다
- **실행 중인 컨테이너 감지가 설정을 무시하던 문제** (TASK-133): `dva run`은 서비스가 이미
  떠 있으면 `run` 대신 `exec`으로 전환하는데, 그 판단을 `docker compose ps` 맨몸 호출로
  했습니다 — `-f`도 `--project-name`도 없고 바이너리는 `docker` 고정. 즉 실행과 **다른
  프로젝트**에 질문하고 그 답을 실행에 썼습니다. 컴포즈 파일이 CWD가 아니라 `files:`로
  지정된 경우 감지가 항상 실패해, 실행 중인 컨테이너를 두고 `run --rm` 일회용 컨테이너를
  새로 만들어 명령을 실행했습니다 — 성공하지만 엉뚱한 컨테이너에서, `--rm`이 흔적까지 삭제.
  이제 감지도 다른 모든 compose 호출과 같은 빌더를 거칩니다
- **`--project-name`이 두 번 붙던 문제** (TASK-132): `project_name:`을 선언한 설정에서
  컨테이너가 이미 실행 중이면 — 즉 일반적인 개발 루프 상태 — argv에 플래그가 두 번
  나타났고, 실패한 step의 에러 메시지에 그대로 노출됐습니다. 동작 자체는 옳았지만
  (docker가 마지막 값을 취하고 그 값이 감지된 프로젝트였음) 우선순위가 argv 순서에만
  의존했습니다. 이제 감지된 이름은 플래그를 쓰는 유일한 지점으로 전달됩니다
- `DVA_CURRENT_USER` was returning UID (number) instead of username (string)
- `env_file` field was parsed but never loaded into environment
- Tag filtering (`FilterInteractions`, `exclude_tags`) was implemented but not called for subprojects
- `os.Exit(1)` inside `RunE` replaced with `return err` for consistent cobra error handling
- `dva doctor` always exited 0 after reporting failed checks (TASK-046)
- Removed inert schema surface: `devcontainer.config_path` (TASK-037); provision structured
  `shell`/`sleep`/`docker` (TASK-044; raw-string form still works); provision profiles now
  schema-validated against `provision_item`
- Plan `entries[].runner` honored at execution via plan orchestrator materialization (TASK-039)

## [0.1.16] - 2026-03-24

### Added
- `dva show` command: config summary (profiles, environments, commands)
- `--env` flag: named environment profiles (`environments:` section in dva.yml)
- `--mode` flag: operational mode profiles (`modes:` section in dva.yml)
- `default_profile` field in `provision` config for profile fallback
- `dva provision --list`: list available provision profiles
- USAGE.md: comprehensive command and flag reference

### Changed
- `EnvFile` removed from environment profiles (simplification)

## [0.1.15] and earlier

See git log for full history: `git log --oneline`
