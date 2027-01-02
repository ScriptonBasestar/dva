# Changelog
<!-- size-limit: exempt, ceiling: 87296 bytes, 1000 lines -- append-only changelog은 분할 시 히스토리가 아니라 미래가 바뀐다 (DECISION-001). 문서화된 트리거: 릴리스에서 바이트가 87296 이상이거나 물리 줄이 1000 이상이면 v0.2.x 이하를 아카이브한다. -->

All notable changes to DVA are documented here.

## [Unreleased]

### Added
- 일정 파일에 `load.allow_heavy_swap_recovery`를 켜면 macOS의 비동기 대기열이 스왑 사용량이 한도 이상이어도 새로 내보내는
  스왑이 없고 메모리 압력이 정상이면 heavy 검사를 시작합니다. 기본값은 꺼짐이고
  `load.allow_light_pressure_recovery`가 필요합니다. [사용법](docs/ci-queue-aging.md#스왑-잔량만-남은-장비의-heavy-실행)
- 장비 설정 파일을 두면 끝난 CI 실행과 단계의 시간을 Grafana가 읽는 VictoriaMetrics로 보냅니다. `dva ci metrics-export`로 직접
  보내거나 `--dry-run`으로 미리 봅니다. 전송 실패는 판정과 종료 코드를 바꾸지 않습니다. [사용법](docs/ci-metrics-export.md)
- `dva ci <profile> --report`가 실패한 단계를 설정한 이슈 트래커에 중복 없이 보고합니다. `--report=preview`는 전송하지 않고,
  판정과 종료 코드는 바뀌지 않습니다. [사용법](USAGE.md#실패를-트래커에-보고하기)
- `dva validate --report`와 `dva doctor --report`가 문제마다 항목 하나를 설정한 이슈 트래커에 보고합니다. 종료 코드는
  바뀌지 않습니다. [사용법](USAGE.md#검증진단-문제를-트래커에-보고하기)
- `dva tracker status`와 `dva ci status --with-tracker`로 보고한 항목이 열려 있는지 닫혔는지 확인합니다.
  [사용법](USAGE.md#연결된-항목의-상태-dva-tracker-status---with-tracker)
- `tracker` 블록과 `dva tracker preview`로 실패를 이슈 트래커 항목으로 전송 없이 미리 봅니다.
  [사용법](USAGE.md#문제를-트래커-항목으로-미리-보기-dva-tracker-preview)
- `dva tracker check`로 트래커 설정과 인증을 확인합니다. `provider: command`로 직접 만든 CLI를 연결할 수 있습니다.
  [사용법](USAGE.md#트래커-연결-확인-dva-tracker-check)
- `tracker.provider: github`·`gitlab`으로 REST API에 직접 연결하고, `dva tracker check`가 새 이슈에 label을 붙일
  권한(GitHub push, GitLab Planner 이상)을 확인합니다. [사용법](USAGE.md#트래커-연결-확인-dva-tracker-check)
- `tracker.provider: jira`로 Jira Cloud(REST v3)와 Data Center(REST v2)에 직접 연결하고, `dva tracker check`가 정책에
  필요한 프로젝트 권한을 확인합니다. [사용법](USAGE.md#트래커-연결-확인-dva-tracker-check)
- CE task board와 bd(beads)를 `provider: command`로 연결하는 예시를 더했습니다.
  [CE 예시](examples/tracker/ce.yml), [bd 예시](examples/tracker/bd.yml)
- 대체된 선택 검사의 최초 요청 ID로 [후속 결과](docs/ci-queue-successor.md)를 확인합니다.
- `dva ci queue classify`로 고정된 CI 요청의 구문을 실행이나 접수 없이 JSON으로 확인합니다.
  [고정 요청의 구문 확인](USAGE.md#고정-요청의-구문-확인)
- 프로젝트가 정의한 시드 목록·계획·프로필 실행을 `dva seed`로 호출합니다. `seed-dataset`을 별도로 등록하면 `dva seed --dataset ID`로 해당 데이터셋을 실행합니다. [사용법](USAGE.md#seed-단축-명령)
- `native`·`process` 러너의 `stop_timeout`으로 `stop`·`restart`·`down`이 종료를 기다리는 시간을 정합니다.
  [사용법](USAGE.md)
- `ci.queue_target`으로 통합 브랜치에 든 커밋의 선택 요청을 작업 트리와 관계없이 최신 커밋으로 대체합니다.
  [통합 브랜치 단위 대체](docs/ci-queue-target.md)
- 비동기 접수와 `dva ci queue show`·`explain`이 자동 대체 여부, 묶음과 꺼진 이유를 표시합니다.
  [상태 확인](docs/ci-queue-target.md#상태-확인)
- 비동기 요청에 작업의 원 브랜치와 그 근거를 기록합니다. [원 브랜치 기록](docs/ci-queue-target.md#원-브랜치-기록)

### Changed
- `--queue-series` 요청은 깨끗한 작업 트리를 요구하지 않습니다. 설정과 키는 `--head`로 지정한 커밋에서 읽습니다.
- 프로세스 종료를 기다리는 기본 시간을 5초에서 10초로 늘렸습니다.
- 선언한 에이전트 인터페이스 범위에 읽기 전용 CI 조회(진입점, 계획, 대기열, 요청 상태, 검증된 결과)를
  추가했습니다. [범위](docs/cli-delivery.md#에이전트-인터페이스-범위)
- `dva manifest`가 `ci queue` 하위 명령과 상태 변경 여부를 표시합니다.
- 상태 디렉터리를 자동으로 옮기지 않습니다. 예전 위치만 있으면 그대로 사용합니다.
  [위치](docs/cli-delivery.md)
- `dva ci --queue` 접수가 Git 프로세스를 덜 시작합니다. 판정과 기록은 같습니다.

### Fixed
- 저장소의 `affected-test`가 Go 작업자를 2개 사용하여 전체 선택이 6분 한도를 넘지 않게 합니다.
  [통합 대상](docs/ci-commit-pilot.md#표준-진입점과-통합-대상)
- `--queue --head <commit>` 요청을 작업 트리가 아니라 요청한 commit의 설정으로 판정합니다.
  [설정 입력](docs/ci-queue-requests.md#설정-입력)
- 콘솔이 출력을 읽지 않아도 통과한 CI 단계가 `WaitDelay expired`로 실패하지 않습니다.
  [판독](docs/ci-failure-analysis.md#waitdelay-expired로-실패한-단계)
- `dva ci full | head`처럼 콘솔 파이프가 닫혀도 `dva ci`와 `dva ci queue drain`이 SIGPIPE로 중단되지 않고 결과를 기록합니다.
  [판독](docs/ci-failure-analysis.md#waitdelay-expired로-실패한-단계)
- `ci.queue_target`에 `HEAD`를 쓰면 거절합니다. 대기 한도로 접수를 거절할 때도 환경 파일이 달라 대체하지
  못한 요청을 표시합니다. [통합 브랜치 단위 대체](docs/ci-queue-target.md)

## [0.6.0] - 2026-12-22

### Added
- `dva compare up|status|down`으로 같은 plan을 여러 ref에서 동시에 실행해 비교합니다. `compare`와
  `resource`는 예약 명령 이름이 되어 같은 이름의 interaction과 충돌합니다.
  [사용법](USAGE.md#비교안-동시-실행-dva-compare)
- `ci.contract: standard`로 표준 CI 진입점 네 개를 선언하고 검증합니다. [표준 CI 계약](docs/ci-standard.md)
- 프로필의 `queue_policy`·`queue_priority`·`queue_debounce`·`queue_max_wait`로 비동기 요청의 대체와 순서를
  정하고, `dva ci queue supersede`로 이전 선택 요청을 대체합니다. [대기열 정책](docs/ci-queue-policy.md),
  [검증 목적](docs/ci-queue-purpose.md)
- `dva ci queue summary`·`explain`·`result`로 대기 상태와 이유, 끝난 요청의 영수증을 조회합니다.
  [요청 조회](docs/ci-queue-observations.md)
- 비동기 요청이 `ci-inputs.json`에 고정한 형제 저장소 커밋을 입력으로 씁니다.
  [형제 저장소 입력](docs/ci-sibling-inputs.md)
- `dva ci reuse`는 기존 Pipechain 결과를 확인해 재사용하고 `dva ci submit-pipechain`은 원격 작업을
  제출합니다. [Pipechain 재사용](docs/ci-pipechain-reuse.md)
- `DVA_CI_FEDERATION_FILE`을 지정한 장비와 CI가 검증을 나눠 실행하고 `dva ci worker`가 원격 요청을
  받습니다. [검증 공유](docs/ci-federation.md)
- `dva ci run <프로필>`은 CI 하위 명령과 이름이 같은 프로필도 실행합니다.
- [CI 이력 요약](docs/ci-history-analysis.md)에 전체 및 단계별 재사용 적중률을 추가하고, 메트릭 저장 후 정리 지연을 수집 손실과 구분합니다.
- [CI 이력](docs/ci-history-analysis.md)에 실행 전후 장비 부하와 메모리 압력을 기록하고, 요약에서 배정과 단계별 시간 초과를 구분합니다.
- [선택형 CI 실행기](docs/490-executor-interface.md)는 등록된 프로필의 고정 커밋을 기존 큐에 제출하고 요청 재조회와 실패 후 명시적 재실행을 지원합니다(TASK-656).
- `dva config tier-check` compares explicit effective and proposed deployment tiers using a caller-supplied vocabulary, with text and JSON diagnostic results. [사용법](USAGE.md#config-tier-check)
- `dva ci queue prune` previews explicitly optional requests at least 24 hours old, applies an operator-reviewed SHA-256 plan, and reports retained cancellations. See [queue cleanup](docs/ci-queue-prune.md).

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
- `archcheck`는 세 운영체제의 직접 의존성과 임베드 파일을 확인하면서 빌드 최신 상태와 전이 의존성 목록 계산을 생략합니다.
- 생성 도구와 문서 검사를 순서대로 묶어 Go 실행을 11회에서 4회로 줄이고, 플로우별 변경을 모아 한 번에 기록합니다.
- [dev CI](docs/ci-reuse-lookup.md)에서 Go 검사와 빌드의 경로 처리 옵션을 통일해 같은 패키지의 중복 컴파일을 줄였습니다.
- [CI 이력](docs/ci-history-analysis.md)에 캐시 미적중 사유를 집계하고 [dev의 vet](docs/ci-reuse-lookup.md)는 동일한 입력의 성공 결과를 작업 트리 간 공유합니다.
- DVA CI는 같은 입력의 두 린트 검사를 작업 트리 간에 공유하고, golangci-lint 잠금 경합 시 순서를 기다립니다. [무시 파일 포함 설정](docs/75-ci-result-reuse.md)

- Pipechain 실행 단계에서 DVA 로컬 큐에 다시 접수하거나 대기 중인 요청을 실행하는 동작을
  거절합니다. [직접 실행과 조회 범위](docs/ci-queue.md)를 참고하세요.

- **Breaking.** 프로필 이름 없는 `dva ci`는 검사를 실행하지 않습니다. 플래그가 없으면 도움말을 출력하고
  0으로 끝나며, `--json`·`--queue` 같은 실행 플래그가 있으면 오류입니다. 이름 없는 `--plan`·`--dry-run`·
  `--lookup`의 기본 프로필은 `commit`에서 `dev`로 바뀌고, `dev`를 선언하지 않았으면 실패합니다.
  기존 동작은 `dva ci commit`처럼 프로필을 적어 유지하십시오. 정의되지 않은 프로필 오류는 이제
  선언된 프로필 이름을 함께 보입니다. `commit`의 예산 상한(경고 5분·종료 10분)과
  `--static-only`는 그대로입니다(TASK-644).
- **Breaking.** `<state>/dva`를 `<state>/sb/dva`로 옮긴 뒤 이전 자리에 symlink를 남기지 않습니다.
  0.5.2부터 남기던 링크를 없앴으므로 이전 경로를 읽는 스크립트는 새 경로로 바꾸십시오.
- **Breaking.** `dva ci history`는 항상 영수증을 조회합니다. 같은 이름의 프로필은 `dva ci run history`로
  실행하십시오.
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
- [CI 자원 제한](docs/ci-resource-admission.md)에 pytest-xdist 자동 병렬도 설정을 반영하고 적용값을 실행 기록과 재사용 키에 포함합니다.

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

[Version 0.2.0 and earlier](CHANGELOG-archive.md)
