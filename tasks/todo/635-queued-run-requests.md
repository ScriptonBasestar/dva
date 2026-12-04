---
id: TASK-635
title: "ci: record CI run requests and drain them under a host window"
type: feature
priority: P1
effort: L
exec-tier: strong
status: todo
created: 2026-12-04
---

## Summary

개발 장비의 에이전트는 테스트를 시작하지 않는다(devenv ADR-0011). 미룬 테스트를 돌릴 유휴 실행은 입력 유휴
45분을 기다리다 거의 돌지 못한다(devenv MON-007 최초 기록: 2026-12-04 기준 83시간 미실행). 사용자는
2026-12-04 에 «에이전트는 테스트를 대기열에 넣고 기다리지 않고, 대기열이 heavy 1슬롯으로 실행» 하는 방향과
시간대 창(02:00–08:00 KST 실행, 09:00–16:00 KST 금지, 그 밖에는 부하 조건)을 정했다. 정본 결정은 devenv
TASK-215 가 쓸 ADR-0013 이다.

지금 DVA 에는 실행을 «요청만 기록» 하는 명령이 없다. `dva resource run` 과 `admission` 을 선언한 `dva ci`
프로필은 입장을 기다린 뒤 그 자리에서 실행한다. `admission` 을 선언하지 않은 프로필과, `mode:
when-policy-configured` 인데 정책이 없는 호스트의 프로필은 입장 없이 곧바로 실행한다
(`docs/ci-resource-admission.md`). 어느 경로도 실행 없이 요청만 남기지 않는다. 이 카드는 명령 셋을 더한다. devenv
가드가 이 이름을 글자 그대로 판정하므로(devenv TASK-218, TASK-215 범위 3) 이름을 바꾸면 가드도 같이 바꾼다.

1. **요청 기록** `dva resource request <profile> --root <절대경로> --head <커밋> [--subproject <이름>] [--rerun]`:
   요청 레코드를 쓰거나 이미 있는 요청·결과를 돌려주고 곧바로 끝난다. 어떤 프로필 단계도 시작하지 않는다.
2. **비우기** `dva resource drain --policy <절대경로> --schedule <절대경로>`(`--policy` 는 `DVA_RESOURCE_POLICY`
   로도 받는다): 호스트 실행기(devenv launchd)가 주기적으로 부르는 한 번의 비우기다. 아래 «drain 한 번» 을 따른다.
3. **대기 목록** `dva resource pending [--all]`: 요청 레코드만 읽어 대기·실행 중 요청을 요청 시각 순으로 보여
   준다. `--all` 은 보존 기간 안의 끝난 요청도 보여 준다. lease·작업 트리·요청 상태를 바꾸지 않는다.

세 명령 모두 루트의 전역 `--json` 으로 한 줄 JSON 을 낸다(`dva --json resource request …` 도 같은 꼴이다).

역할 구분(사용자 결정 2026-12-04, «둘 다 유지»): foundation-devbox `docs/dev-loop-speed-direction.md` 의 D3·D7 은
통합 검증 큐와 호스트 실행기를 pipechain 에 둔다(ce-agent-kit TASK-581 의 제출·재개 포트). 이 카드의 대기열은
그와 별개로 **이 호스트의 미룬 테스트**만 다룬다. 통합 판정 튜플(저장소, 후보 SHA, 대상 SHA, 등급)의 제출과
순서·중복 제거는 맡지 않는다. 두 대기열이 같은 heavy 슬롯을 쓰므로 drain 은 같은 host admission 정책으로
입장한다.

### 요청 레코드

- 저장소는 `statedir.HostRoot()` 의 `requests/` 다(`<uid home>/.local/state/sb/dva/requests`). `XDGRoot()` 는
  쓰지 않는다. 요청은 에이전트 세션이 쓰고 drain 은 launchd 가 읽는데, 두 환경의 `HOME`·`XDG_STATE_HOME` 이
  다를 수 있다. CI 영수증과 resource admission 도 같은 이유로 HostRoot 를 쓴다
  (`internal/cirun/cirun_report.go` «sessions must share UID-owned resource locks»).
- 요청 기록은 git 을 `ciretry` 의 `cleanEnv` 처럼 `GIT_*` 를 뺀 환경으로 부른다(훅이 물려준 `GIT_DIR` 이
  `git -C` 를 돌리지 못하게). root 는 `filepath.EvalSymlinks` 로 정규화한 git 작업 트리여야 한다. 그때
  `rev-parse --show-toplevel`(작업 트리 꼭대기), root 의 꼭대기 기준 상대 경로(꼭대기 밖이면 거절),
  `rev-parse --path-format=absolute --git-common-dir`(공통 디렉터리), `rev-parse --show-object-format` 를
  레코드에 남긴다. head 는 그 형식의 전체 16진수(sha1 40자, sha256 64자)이고 `cat-file -e <head>^{commit}` 를
  통과해야 한다. profile 이 그 head 의 `dva.yml` 에 있는지는 drain 이 본다.
- 레코드는 요청 ID(`<UTC yyyymmddThhmmssZ>-<임의 16진수 8자>`)·열쇠·profile·subproject·root·꼭대기·상대
  경로·공통 디렉터리·head·요청 시각·요청자 UID·상태·시도 횟수·결과 이유·결과 영수증 경로·drain 시도 기록을
  담는다. 열쇠는 JSON 배열 `["v1", root, subproject, profile, head]`(공백 없는 UTF-8)의 sha256 16진수다.
- 모든 쓰기는 `requests/lock` 에 배타 flock 을 잡고 임시 파일 + rename 으로 한다. 읽기(`pending`)는 같은
  파일에 공유 flock 을 잡는다. 파일은 0600, 디렉터리는 0700 이다.

### 요청 상태와 중복

- 상태: `pending`, `running`, 끝난 상태 `pass`·`fail`·`unknown`·`skipped`. `running` 은 drain 이 꺼낸 순간부터
  결과가 정해질 때까지다(입장 대기 포함).
- 바뀜: `pending → running`(꺼냄). `running → pending`(시도 횟수 그대로: 입장 대기 한계·재확인 거절·잠금 경합,
  아래 표). `running → pending`(시도 횟수 +1: `unknown` 이고 횟수가 schedule 의 `max_attempts` 미만).
  `running → pass·fail·skipped`, 그리고 `running → unknown`(횟수가 상한에 닿음)은 끝난 상태다.
- 열쇠마다 살아 있는(`pending`·`running`) 요청은 하나뿐이다. 같은 열쇠의 요청이 살아 있으면 새로 만들지 않고
  그 요청을 돌려준다. 같은 열쇠의 마지막 요청이 끝났으면 새로 만들지 않고 그 결과를 돌려준다(`pass` 든
  아니든). 같은 head 의 같은 프로필은 같은 결과를 내므로 실패를 자동으로 다시 돌리지 않는다.
- `--rerun` 은 마지막 결과가 `pass` 가 아닐 때 새 요청을 만든다. 열쇠마다 요청은 처음 1건과 `--rerun` 1건,
  모두 2건까지다. 그 뒤의 `--rerun` 은 새 요청 없이 마지막 결과와 이유 `rerun_limit` 을 돌려준다. 그래서 같은
  head 의 결정적 실패를 에이전트가 거듭 요청해도 heavy 슬롯은 열쇠마다 최대 2회(각 `max_attempts` 안)만 쓴다.
  `dva ci retry-failed` 는 쓰지 않는다. Go 시험 실패만 다루고, 기록의 root 인 drain 작업 트리가 없어져 닿을 수
  없으며, 결과가 프로필을 만족하지 않는다(`internal/cli/ci_retry.go`).
- 종료 코드: 0 은 요청이 기록·합쳐졌거나 `pass` 를 돌려준 경우, 1 은 `fail`·`unknown`·`skipped` 를 돌려준 경우,
  2 는 인자·root·head 검증 실패, 3 은 레코드 저장소 오류(잠금·입출력)다. 출력에는 요청 ID·상태·이유·영수증
  경로가 있다. 같은 입력과 상태에서 출력은 같다.

### schedule 파일

`--schedule` 은 resource policy 와 다른 파일이다. resource policy 는 `DisallowUnknownFields` 이고 모든 `dva ci`
입장이 함께 읽으므로(`internal/resourceadmission/policy.go`) 그 스키마를 넓히지 않는다. schedule 은 JSON 이고
`ReadPolicy` 와 같은 파일 검사(절대 경로, 심링크 아님, 일반 파일, 소유자, 크기)와 `DisallowUnknownFields` 를
쓴다. 필드:

- `version`(1), `timezone`(IANA 이름, 예 `Asia/Seoul`).
- `windows`: `{start, end, mode}` 목록. 시각은 `HH:MM`, 시작 포함·끝 제외, `end <= start` 면 다음 날로 넘어간다.
  `mode` 는 `open`(조건 없이 꺼냄)·`load`(부하 조건을 만족할 때 꺼냄)·`closed`(꺼내지 않음)다. 창은 겹치지 않고
  하루를 빈틈없이 덮으며 `closed` 가 하나 이상이어야 한다.
- `load`: `max_load1_per_cpu`(1분 load average 를 `runtime.NumCPU()` 로 나눈 값의 상한, `load` 창에서만 본다),
  `max_swap_used_bytes`(스왑 사용량 상한, `open`·`load` 창 모두에서 본다). darwin 은 `sysctl vm.loadavg`·
  `vm.swapusage`, linux 는 `/proc/loadavg`·`/proc/meminfo` 에서 읽는다. 읽지 못하면 조건을 만족하지 않은
  것으로 본다.
- 기간 값(Go duration): `grace`(중단 유예), `min_wait`(꺼낼 때 남아야 할 최소 입장 대기, 0 보다 큼),
  `try_wait`(입장 시도 한 번의 대기), `retry_interval`(시도 사이 간격), `watchdog_interval`(벽시계 감시 간격,
  30초 이하), `retention`(끝난 레코드 보존 기간). 정수 `max_attempts`(1 이상).
- 검증: `grace` 는 `procgroup.TerminateGrace`(750ms)·`WaitDelay`(1s)·lease 해제(1s)의 합 2.75s 이상이어야 한다.
  OCI 단계가 있는 프로필에는 OCI 정리 시간(`ociexec` 의 10s 두 번)을 더한 값을 그 요청의 유예로 쓴다. 작업
  트리 제거는 시험이 아니므로 유예에 넣지 않는다. `try_wait` 은 policy 의 `aging_interval` 보다 짧아야 한다
  (아래 «입장»). DVA 는 창·임계값을 하드코딩하지 않는다. devenv 의 값(02:00–08:00 `open`, 08:00–09:00·
  16:00–02:00 `load`, 09:00–16:00 `closed`, KST)과 임계값은 devenv TASK-215 가 ADR-0013 에 정하고 그 launchd
  설정이 이 파일을 쓴다.

### drain 한 번

1. 환경에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 가 있거나 policy·schedule 이 없거나 잘못되면 아무것도
   바꾸지 않고 종료 코드 2 로 끝난다. drain 은 경계를 스스로 정하고 꺼낸 실행에 이 둘을 넘기지 않는다.
2. `HostRoot()/drain/drain.lock` 에 배타 flock 을 기다리지 않고 잡는다. 못 잡으면 아무것도 바꾸지 않고 상태
   `already_running`, 종료 코드 0 으로 끝난다. launchd 는 한 label 의 실행을 겹치지 않으므로 이것은 수동 호출과의
   경합이다. 잠금은 실행 내내 잡는다.
3. 이전 drain 의 흔적: 남은 `running` 요청은 결과 `drain_lost`(아래 표)로 처리한다. 그 요청의 작업 트리는 아래
   «작업 트리» 의 정리 규칙을 따른다. 보존 기간이 지난 끝난 레코드를 지운다.
4. 되풀이: 지금이 `closed` 창이면 `closed` 로 멈춘다. 스왑이나(`load` 창이면) 부하가 상한을 넘으면
   `load_high` 로 멈춘다. `pending` 요청을 요청 시각 순으로 보며 아래 «창 경계» 의 꺼냄 조건을 만족하는 첫
   요청을 꺼낸다(앞 요청이 맞지 않으면 건너뛰고, 건너뛴 요청은 `pending` 으로 남는다). 맞는 요청이 없으면
   `idle`(대기 없음)이나 `deferred`(대기는 있으나 맞는 것 없음)로 멈춘다. 꺼낸 요청을 입장·실행하고 결과를
   기록한 뒤 다시 처음으로 간다. 입장 대기 한계·재확인 거절로 요청을 되돌리면 같은 요청을 곧바로 다시 꺼내지
   않고 `contended` 로 멈춘다. quarantine 으로 막히면 `quarantine_blocked` 로 멈춘다.
5. 출력은 멈춘 상태와 처리 건수다. 종료 코드: 0 은 `closed`·`load_high`·`idle`·`deferred`·`contended`·
   `already_running`, 3 은 `quarantine_blocked`(운영자 복구가 필요하다, `docs/ci-resource-recovery.md`), 1 은
   레코드 저장소 오류다. 요청의 실행 결과는 종료 코드에 넣지 않는다. 전역 `--dry-run` 은 잠금만 잡고 꺼낼
   요청과 그 이유를 보일 뿐 상태·lease·작업 트리를 바꾸지 않는다.
6. drain 이 SIGTERM·SIGINT 를 받으면 실행 중 요청을 취소하고(첫 단계 전이면 `pending` 으로 되돌리고, 뒤면
   `unknown`), 작업 트리를 지우고, 잠금을 놓고 끝난다.

### 입장

drain 이 lease 를 직접 잡는다(`resourceadmission.Acquire`). `cirun` 의 프로필 입장 경로를 쓰지 않으므로 OCI·
`child_ci` 프로필의 admission 선언 금지(`internal/config/ci.go` 의 `validateCIProfile`)와 부딪히지 않고,
`cirun` 의 입장 receipt(`admission_observe.go`)도 쓰지 않는다. 그래서 drain 의 대기 만료가 MON-007 이 세는
`timed_out` 입장 기록과 섞이지 않는다.

- class 는 프로필 `admission.class` 가 있으면 그것, 없으면(`host_slot` 단계만 있거나 OCI·`child_ci` 인 프로필
  포함) `heavy` 다. 우선순위는 프로필 선언과 상관없이 `background` 다. `dva.yml` 의 `wait_timeout` 은 쓰지 않는다.
- aging: 입장 시도 한 번은 `try_wait` 기한의 `Acquire` 다. 만료되면 대기 항목이 지워지고 `retry_interval`
  (벽시계) 뒤 새 항목으로 다시 시도한다. 그래서 drain 의 대기 항목은 `QueuedAt` 이 `try_wait` 보다 오래되지
  않고 `aging_interval` 에 닿지 않는다. 대기 항목 스키마를 바꾸지 않으므로 같은 호스트의 옛 dva 바이너리도
  같은 순위를 계산한다(`internal/resourceadmission/admission.go` 의 `score`·aged heavy 예약). 시도마다
  `load` 창의 부하와 스왑을 먼저 본다. 대기 한계(아래 «창 경계»)까지 lease 를 못 받으면 요청을 되돌린다.
- lease 를 받은 직후 «창 경계» 의 재확인을 하고, 거절되면 lease 를 놓고 요청을 되돌린다.
- `QuarantineBlockedError` 는 운영자가 복구할 때까지 되풀이되는 호스트 상태다. 요청을 시도 횟수 그대로
  되돌리고 drain 을 멈춘다. 대기열 상한(`dev/codex/mst/feat/bounded-resource-queue` 가 들어가면 그 `ErrQueueFull`)
  은 경합으로 보고 다음 시도까지 기다린다. 그 밖의 입장 오류(정책 읽기 등)는 요청을 되돌리고 종료 코드 2 로
  끝난다.

### cirun 변경

- `cirun.Options` 에 drain 만 쓰는 `HeldLease`(호출자가 실행 전체 동안 lease 를 잡고 있음)를 더한다. CLI 로
  열지 않는다. 이 옵션이 있으면 `cirun.Run` 은 프로필 입장과 `resolveHostSlotBridge` 를 건너뛰고, 단계
  환경에 바깥 lease 가 있을 때처럼 `DVA_RESOURCE_SUPERVISED=1` 을 넣으며(`internal/cirun/cirun.go` 의 바깥 lease
  경로), 영수증의 `admission` 에 결과 `held` 와 drain 의 lease ID 를 남긴다. 단계 안에서 부른 `dva ci`·`dva
  resource run` 이 admission 을 선언하면 지금의 바깥 lease 아래와 같이 «nested resource admission is
  unsupported» 로 거절되어 `fail` 이 된다. 단계 단위 입장과 양보(`dev/claude/mbp/fix/step-granular-admission`)가
  들어가도 `HeldLease` 실행은 양보·재입장하지 않는다.
- 영수증 `Report` 에 `request` 객체(요청 ID, 요청 root, head, 시도 번호)를 더한다. `MarshalJSON` 과
  `UnmarshalJSON` 의 wire 구조체(`internal/cirun/cirun_report.go`)에 `omitempty` 로 넣는다. 옛 바이너리는
  `json.Unmarshal` 이 모르는 필드를 무시하므로 읽을 수 있다.
- `Report.Root` 는 지금처럼 실행 root(drain 작업 트리 안의 경로)다. 잠금·`receiptActive`·`parentRun`·reuse
  cache·fingerprint·`RepositoryLocalID` 의 뜻은 그대로다. 요청자는 결과를 요청 레코드의 영수증 경로로 찾는다
  (`dva resource request` 와 `pending --all` 이 보여 준다). `dva ci history` 의 root 별 이력
  (`history_analysis.go`·`history_summary.go`)에는 요청 root 로 drain 실행이 나오지 않는다. 이것은 이 카드의
  범위 밖이다.
- 설정 읽기: drain 은 `dva ci` 와 같은 순서로 읽는다(`internal/cli/ci.go`: `loadConfig(config.ForCI())`,
  `ciSubprojectDeclared`·`ciOwner` 로 요청의 subproject 적용, `ResolveCIProfile`, `newOwnedConfigEnvironment`,
  `envIncompleteError`). 시작 디렉터리는 `<작업 트리>/<상대 경로>` 이고, drain 프로세스의 현재 디렉터리를 바꾸지
  않도록 `loadConfig` 를 시작 디렉터리를 받는 꼴로 나눈다. 사용자 수준 설정과 `ci-budgets.yml`
  (`internal/config/ci_budget.go`)은 drain 프로세스의 환경에서 읽는다. 요청자의 환경은 복사하지 않는다(비밀이
  섞일 수 있다). 그래서 devenv 의 launchd 설정은 `HOME`·`PATH`·`XDG_CONFIG_HOME` 을 사용자 로그인 세션과 같게
  준다(devenv TASK-215). drain 은 그 세 값을 drain 시도 기록에 남긴다.

### 작업 트리

- 경로는 `HostRoot()/drain/worktrees/<sha256(root) 앞 16자>` 다. 같은 root 의 요청은 같은 경로를 쓰므로 실행
  root 별 reuse cache(`internal/cirun/ci_reuse.go` 의 `sha256(root)` 디렉터리)가 root 마다 하나로 남고 다시 맞는다.
  drain 은 한 번에 하나라 경로가 겹쳐 쓰이지 않는다.
- 만들기: `git --git-dir=<공통 디렉터리> worktree add --detach <경로> <head>`(요청 때 남긴 공통 디렉터리, `GIT_*` 뺀
  환경). 요청자의 작업 트리가 이미 회수되어도 공통 디렉터리가 있으면 만든다. 공통 디렉터리나 head 에 닿을 수
  없으면 `skipped` 다.
- 지우기: 실행이 끝나 `cirun.Run` 이 돌아오고 lease 를 놓은 뒤 `git --git-dir=<공통 디렉터리> worktree remove
  --force <경로>` 로 지운다. 공통 디렉터리가 사라졌으면 그 경로만 지운다. 전역 `git worktree prune` 은 부르지
  않는다.
- 이전 drain 의 흔적 정리는 `HostRoot()/drain/worktrees/` 아래 경로만 다룬다. 그 요청의 lease 가 quarantine
  상태면(죽은 drain 의 프로세스 그룹이 남았을 수 있다, `sweepUnheldClaims`) 지우지 않고 남긴다. 그 경로를 쓰는
  root 의 요청은 꺼내지 않고 건너뛴다(`pending` 그대로). quarantine 이 복구된 뒤의 drain 이 지운다.

### 창 경계

- 경계 B 는 지금 뒤에 처음 시작하는 `closed` 창의 시작이다. 벽시계 감시는 B 에서만 끊는다. `open`·`load` 창의
  끝(예 08:00·02:00)에서는 끊지 않는다. 이것은 devenv TASK-215 의 «금지 창 시작에 실행 중이면 멈춘다» 와 같다.
- 유효 한계 = 입장 대기 한계 + 프로필 실행 제한 + 그 요청의 유예. 실행 제한은 `dva.yml` 의 `timeout` 이다. 프로필
  검증이 양수만 받는다(`internal/config/ci.go` 의 `validateCIProfile`·`parsePositiveCIDuration`). 예산 해석
  (`ci_budget.go`)은 값만 정한다. 대기 한계 = B − 지금 − 실행 제한 − 유예.
- 꺼냄 조건: «지금 + 실행 제한 + 유예 + `min_wait` ≤ B» 와, `load` 창이면 부하 조건. 실행 제한 + 유예 +
  `min_wait` 이 schedule 의 어떤 `open`·`load` 구간(다음 `closed` 시작까지)보다 길면 영원히 맞지 않으므로
  `skipped`(이유 `exceeds_window`)다.
- lease 를 받은 직후 재확인: «지금 + 실행 제한 + 유예 ≤ B», 스왑, `load` 창이면 부하.
- 벽시계 감시: `watchdog_interval` 마다 벽시계를 읽어 B 를 넘었으면 실행을 취소한다. Go 의 타이머는 단조
  시계라 macOS 잠자기 동안 멈출 수 있어 타이머만 믿지 않는다. `DVA_DEADLINE` 으로 끊지 않는다(그 결과는
  `timed_out` 이다, `docs/ci-budget.md`). B 에서 끊긴 실행은 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007
  종료 조건 (a)). full 은 8–17분 걸린다(`decisions/621-host-slot-serialization.md`).

### 결과 대응

`cirun.Run` 의 영수증 상태와 drain 단계의 결과를 요청 상태로 옮긴다. «시도» 는 시도 횟수에 넣는지다.

| 결과 | 요청 상태 | 시도 |
| --- | --- | --- |
| 영수증 `succeeded` | `pass` | 넣음 |
| 영수증 `failed` 이고 실패한 단계가 있음 | `fail` | 넣음 |
| 영수증 `failed` 인데 실패한 단계가 없음(내부 오류) | `unknown` | 넣음 |
| 영수증 `timed_out`(`HeldLease` 라 프로필 실행 제한뿐이다) | `unknown` | 넣음 |
| 영수증 `stale`(실행 중 입력이 바뀜) | `unknown` | 넣음 |
| 영수증 `canceled`, 첫 단계 시작 뒤(drain 이 신호를 받음) | `unknown` | 넣음 |
| 벽시계 감시가 B 에서 끊음 | `unknown`(이유 `window_boundary`) | 넣음 |
| 이전 drain 이 남긴 `running`(이유 `drain_lost`) | `unknown` | 넣음 |
| 영수증 `skipped`(`no-applicable-steps`·`condition-false`) | `skipped`(이유는 그 SkipReason) | 넣지 않음 |
| `busy`(이름 붙은 `locks:` 를 다른 실행이 잡음) | `pending` 으로 되돌림 | 넣지 않음 |
| 첫 단계 전 취소, 입장 대기 한계, 재확인 거절 | `pending` 으로 되돌림 | 넣지 않음 |
| `QuarantineBlockedError` | `pending` 으로 되돌리고 drain 멈춤 | 넣지 않음 |
| root·공통 디렉터리·head 에 닿을 수 없음, head 의 프로필 없음·잘못됨, 설정·환경 불완전, `exceeds_window` | `skipped`(이유) | 넣지 않음 |

`unknown` 은 시도 횟수가 `max_attempts` 미만이면 같은 요청 ID 로 `pending` 에 돌아가고, 닿으면 끝난 상태
`unknown` 이다. 결과는 영수증 경로·이유와 함께 레코드에 남고, 영수증의 `request` 와 레코드가 서로를 가리킨다.

### 그 밖

- 요청 기록과 대기 목록은 테스트를 시작하지 않으므로 devenv 가드가 고정 꼴로 허용할 수 있어야 한다.
  `dva resource drain` 은 쌓인 테스트를 띄우므로 devenv 가드가 옵션과 상관없이 거절한다(devenv TASK-218 은
  cobra 가 하위 명령을 찾는 방식으로 읽는다). 에이전트는 drain 을 부르지 않는다.
- MON-007 최초 기록에서 background `full` 94건 중 26건이 5분 `wait_timeout` 뒤 timed_out 이었다. drain 이 대기
  한계를 창에서 정하고 짧은 시도를 되풀이하는 이유다.
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는
  ce-agent-kit 이 head 일치로 판정한다.
- `cirun.go` 의 중첩 입장 거절은 정책이 있을 때만 걸린다. `when-policy-configured` 이고 자식 환경에 정책이
  없으면 그 앞의 `not_configured` 경로를 탄다. drain 은 `HeldLease` 로 이 경로를 쓰지 않는다.

관련: devenv TASK-215, devenv TASK-218, devenv MON-007, `decisions/621-host-slot-serialization.md`,
`docs/ci-resource-admission.md`, `docs/ci-resource-recovery.md`, `docs/ci-budget.md`.

## Completion Criteria

- [ ] 요청 기록 CLI 와 요청 레코드 형식이 문서에 적힌다 | verify: `rg -q -F 'dva resource request' docs/ci-resource-admission.md`
- [ ] drain 의 CLI·schedule 형식·종료 코드가 문서에 적힌다 | verify: `rg -q -F 'dva resource drain' docs/ci-resource-admission.md`
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `rg -q -F 'dva resource pending' docs/ci-resource-admission.md`
- [ ] 요청 기록은 어떤 프로필 단계도 시작하지 않고, 레코드는 `statedir.HostRoot()` 아래에 잠금과 rename 으로 쓰인다 | verify: human — 단위 시험의 실행 기록을 확인한다(시험은 대기열·CI·사용자가 돌린다)
- [ ] 같은 열쇠의 살아 있는 요청과 끝난 결과는 새 요청을 만들지 않고, `--rerun` 은 열쇠마다 1회뿐이다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] schedule 파일의 스키마·파일 검사·검증 규칙(창 덮음, `closed` 하나 이상, 유예 하한, `try_wait` < `aging_interval`)이 구현된다 | verify: human — schedule 검증 시험의 결과를 확인한다
- [ ] drain 은 환경 변수·policy·schedule 오류면 아무것도 바꾸지 않고, 두 번째 drain 은 `already_running` 이며, 멈춤 상태와 종료 코드가 위와 같다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [ ] drain 의 입장은 `background` 이고 class 가 위 규칙을 따르며, 대기 항목이 `try_wait` 보다 오래 남지 않는다 | verify: human — 입장 시험의 결과를 확인한다
- [ ] `HeldLease` 실행은 프로필 입장·host_slot 입장을 하지 않고, 영수증에 `request` 와 `held` 입장을 남긴다 | verify: human — drain 실행 영수증 1건과 시험 결과를 확인한다
- [ ] 꺼냄 조건·입장 직후 재확인·벽시계 감시(B 에서만 끊음)가 위와 같다 | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
- [ ] 결과 대응 표의 모든 줄과 `max_attempts` 처리가 구현된다 | verify: human — 결과 대응 시험의 결과를 확인한다
- [ ] drain 작업 트리가 모든 결과 뒤 지워지고, 정리는 `HostRoot()/drain/worktrees/` 아래만 건드리며 quarantine 된 요청의 트리는 남긴다 | verify: human — 임시 저장소 시험의 결과를 확인한다
- [ ] `pending` 은 상태를 바꾸지 않고, 보존 기간이 지난 끝난 레코드는 drain 이 지운다 | verify: human — 단위 시험의 실행 기록을 확인한다
