---
id: TASK-640
title: "ci: hold queued heavy runs to the focus boundary and map drain outcomes"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
delivered-by: 5776db52
quality-review: pass
quality-review-evidence: "card ## Review Attempts 1 (Claude Opus 5.5 subagent, VERDICT: PASS, review-evidence 1348b94c on 5776db52)"
created: 2026-12-05
depends-on: ["639-queue-drain-run.md"]
---

## Summary

[TASK-635](635-queued-run-requests.md) 의 4단계다. heavy 요청의 꺼냄 조건·재확인·벽시계 감시와
`exceeds_window`(«창 경계»), 실행 결과마다 요청 상태·시도 횟수·drain 의 다음 동작을 정한 표(«결과 대응»),
그리고 문서·CHANGELOG 의 자리와 남은 규칙(«그 밖»)을 맡는다. 시도 횟수 안의 `unknown` 을 `pending` 으로
돌리는 `max_attempts` 처리는 TASK-639 «drain 한 번» 끝의 «`unknown` 과 시도 횟수» 에 있다(그 기준이
TASK-639 에 있으므로).
drain([TASK-639](639-queue-drain-run.md))이 먼저 들어와야 한다.

구현·리뷰 capability grade: 둘 다 `strong`.

본문을 읽는 규칙(절 이름 «…», 번호만 쓴 단계, «이 카드» 의 뜻)은 TASK-635 «단계 카드» 에 있다.

### 창 경계

ADR-0013 1·2·5절을 따른다. 창 판정은 636 `Schedule.Gate`(TASK-638 «동기 경로와 같이 쓰는 것») 하나로 하고, 이 절의
식은 그 답(`Start`, `Mode`, `Reason`)과 636 `(*Schedule).NextFocusStart(지금)` 이 주는 다음 `focus` 시작
B 만 쓴다. 이 절에서 L 은 `Schedule.EffectiveLimit`(636 `schedule.go:383–391`) = admission
`wait_timeout` + 실행 제한 + `grace` 이고, R = L − `wait_timeout` = 실행 제한 + `grace` 다.

- «heavy» 는 TASK-639 «입장» 의 class 가 `heavy` 인 요청이다.
- 경계 B 는 `NextFocusStart(지금)`, 곧 지금 뒤 처음 시작하는 `focus` 창의 시작(7일 앞까지)(devenv
  값이면 다음 09:00 KST)이다. heavy 에만 쓰고, 끊는 곳도 B 하나다. `open`·`load` 창의 끝(08:00·02:00)은
  경계가 아니다. 부하 조건은 시작할 때만 본다.
- 실행 제한은 해석된 프로필 `Timeout` 이다. `dva.yml` 의 `timeout` 이 없으면 `ci-budgets.yml` 에서 채운다
  (`internal/config/ci_budget.go` 의 `resolveCIBudget`). 프로필 검증이 양수만 받으므로
  (`internal/config/ci.go:194` 의 `parsePositiveCIDuration`) dva 프로필에는 ADR-0013 2절의 «선언된 실행
  제한이 없는 작업» 이 생기지 않는다. 그래도 해석된 값이 0 이면 `skipped`(이유 `exceeds_window`)로 내지 않는다.
- 꺼냄 조건(TASK-639 «drain 한 번» 4.3): 둘 다 맞아야 한다.
  - `Gate(지금, heavy, L, SampleHost())` 의 `Start` 가 참이다(ADR-0013 2절의 «선언된 입장 대기 한계 + 실행
    제한 + 중단 유예»). heavy 는 그래서 «지금 + L ≤ B» 이고, heavy 가 아닌 요청은 B 를 보지 않는다. `focus`
    창의 heavy, `load` 창의 부하 초과, 모든 창의 스왑 초과는 여기서 걸린다. 거절이면 `Reason` 이 drain 시도
    기록의 이유다.
  - heavy 면 아래 W 로 «지금 + W + R ≤ B» 다. `min_wait` 이 `wait_timeout` 보다 길면 `Gate` 만으로는 이것이
    보장되지 않으므로 drain 이 따로 본다. 맞지 않으면 이유 `window_boundary` 다.
- heavy 의 max(L, `min_wait` + R)이 `(*Schedule).LongestHeavyRoom(지금, 지금 + 7일)` 보다 길면 그 사이
  어느 시각에 시작해도 다음 `focus` 시작 전에 끝나지 않으므로 `skipped`(이유 `exceeds_window`)다(devenv
  값이면 16:00 에서 다음 09:00 까지 17시간). 비동기 요청에는 기다림 기한이 없고(보존 기간은 끝난 기록에만
  걸린다), 7일은 636 동기 경로의 최소 지평과 같아 요청을 오래 세워 두지 않고 정해진 답을 낸다. 창의 벽시계
  시각은 날마다 같지만 실제 길이는 DST 로 바뀐다. 가을에 시계를 되돌리는 밤의 구간은 한 시간 길므로, 그
  밤에만 맞는 heavy 한계는 그 밤 7일 전부터만 꺼낼 수 있고 다른 날에는 `exceeds_window` 다. 이것은 의도한
  동작이며 시험으로 고정한다(636 `TestScheduleFocusLookahead` 처럼 `America/New_York` 2026-10-31 밤).
  비교는 «더 길면» 이다. 그래서 여유(`LongestHeavyRoom` − max(L, `min_wait` + R))가 drain 사이 간격보다
  작으면 그 여유 안에 drain 이 돌 때만 꺼낼 수 있어 `pending` 으로 남을 수 있다(의도함). 꼭 같으면(여유 0)
  구간 시작 순간에만 꺼낼 수 있다. 636 의 동기 `--wait` 도 같은 함수로, L 이
  `LongestHeavyRoom(지금, 지금 + max(--wait, 7일))` 보다 긴 heavy 프로필을 «cannot start before its wait
  ends» 로 바로 거절한다(636 `internal/cirun/queue.go:134–147`).
- 입장 대기 한계 W(ADR-0013 5절의 «명시적 대기 한계»). 지금 창은 `GateDecision.Mode` 다.
  - 열린 창: W = max(`wait_timeout`, `min_wait`, B − 지금 − R). 시도는 TASK-639 «입장» 의 `Acquire` 한 번이다.
  - 열린 창 밖: W = max(`wait_timeout`, `min_wait`)다. 시도는 TASK-639 «입장» 의 `try_wait`·`retry_interval`
    되풀이다.
  - heavy 는 꺼냄 조건의 둘째 줄로 «지금 + W + R ≤ B» 가 보장된다. 열린 창이면 W 는 그래서 셋째 항이다.
  - `focus` 창의 heavy 는 창 판정이 보류하므로 입장을 시도하지 않는다(대기 한계 0).
  - 동기 경로의 대기 한계는 636 의 `--wait` 이다. `min_wait` 은 drain 만 쓴다.
- lease 를 받은 직후 재확인: `Gate(지금, heavy, R, SampleHost())` 다(스왑, `load` 창이면 부하 포함). 이
  순간이 실행의 시작이므로 입장 대기는 끝났고 R 만 남는다. 거절되면 lease 를 끝내고 요청을 되돌린다
  (TASK-639 «입장»).
- 벽시계 감시: heavy 실행만 감시한다. `watchdog_interval` 마다 벽시계를 읽어 B 를 넘었으면 실행을
  취소하고, 그 시도 기록에 그때 창 `ModeAt(벽시계)` 를 남긴다.
  - Go 의 타이머는 단조 시계라 macOS 잠자기 동안 멈출 수 있어 타이머만 믿지 않는다.
  - `DVA_DEADLINE` 으로 끊지 않는다(그 결과는 `timed_out` 이다, `docs/ci-budget.md`).
  - B 에서 끊긴 실행은 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007 종료 조건 (a)). full 은 8–17분
    걸린다(`decisions/621-host-slot-serialization.md`).
  - heavy 가 아닌 실행은 `focus` 창에도 돌므로 끊지 않는다. 프로필 실행 제한이 그 상한이다.

### 결과 대응

`cirun.Run` 의 영수증 상태와 drain 단계의 결과를 요청 상태로 옮긴다. «시도» 는 시도 횟수에 넣는지다.

| 결과 | 요청 상태 | 시도 |
| --- | --- | --- |
| 영수증 `succeeded` | `pass` | 넣음 |
| 영수증 `failed` 이고 상태가 `failed`·`timed_out` 인 단계가 있음(단계 제한 초과도 시험 실패다), 단 아래 줄 제외 | `fail` | 넣음 |
| 영수증 `failed` 이고 실패 단계가 모두 프로세스를 띄우기 전에 실패함(`launch_failed`, 예 `BeginLaunch` 의 1초 상태 잠금 경합) | `unknown` | 넣음 |
| 영수증 `failed` 인데 그런 단계가 없음(내부 오류, `canceled` 단계뿐) | `unknown` | 넣음 |
| `cirun.Run` 이 영수증 없이 오류로 돌아옴 | `unknown`(이유는 그 오류) | 넣음 |
| 영수증 `timed_out`(`HeldLease` 라 프로필 실행 제한뿐이다) | `unknown` | 넣음 |
| 영수증 `stale`(실행 중 입력이 바뀜) | `unknown` | 넣음 |
| 영수증 `canceled`, 첫 단계 시작 뒤(drain 이 신호를 받음) | `unknown` | 넣음 |
| 벽시계 감시가 heavy 실행을 B 에서 끊음 | `unknown`(이유 `window_boundary`) | 넣음 |
| 이전 drain 이 남긴 `running`(이유 `drain_lost`) | `unknown` | 넣음 |
| 같은 K 의 받을 수 있는 `done` 기록(동기 실행의 결과) | 영수증대로 `pass`·`fail`(이유 `joined`) | 넣지 않음 |
| 같은 K 의 flight 잠금을 동기 leader 가 잡음 | `pending` 그대로, 다음 후보(`flight_busy`) | 넣지 않음 |
| 합류 판정(`joinFlight`)이 오류를 돌려줌 | `pending` 그대로, drain 멈춤(`join_check_error`, 종료 3) | 넣지 않음 |
| 영수증 `skipped`(SkipReason `no-applicable-steps`, `internal/cirun/cirun.go`) | `skipped`(이유는 그 SkipReason) | 넣지 않음 |
| `busy`(이름 붙은 `locks:` 를 다른 실행이 잡음) | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 첫 단계 전 취소, 입장 대기 한계, 창 판정 거절(시도 사이·재확인) | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 시도 사이나 재확인의 부하·스왑 초과 | `pending` 으로 되돌리고 drain 멈춤(`load_high`) | 넣지 않음 |
| `worktree add` 가 공통 디렉터리·head 도달 밖의 이유로 실패(이유 `worktree_add_failed`) | `unknown` | 넣음 |
| 만든 작업 트리가 sparse-checkout(이유 `sparse_checkout`, 작업 트리는 지운다) | `skipped` | 넣지 않음 |
| `QuarantineBlockedError` | `pending` 으로 되돌리고 drain 멈춤(`quarantine_blocked`) | 넣지 않음 |
| lease 를 받은 뒤 짝 파일·레코드 쓰기 실패 | `pending` 으로 되돌리고 drain 멈춤(`store_error`) | 넣지 않음 |
| TASK-639 «입장» 의 그 밖의 입장 오류(policy 읽기 등) | `pending` 으로 되돌리고 drain 멈춤(`config_error`) | 넣지 않음 |
| 공통 디렉터리·head 에 닿을 수 없음, head 의 프로필 없음·잘못됨, 설정·환경 불완전, `admission_required`, `config_outside_head`, `config_drift`, `submodules`, `env_file_drift`, `exceeds_window`, `exceeds_queue_share` | `skipped`(이유) | 넣지 않음 |
| 이 drain 의 `Quarantine()` | 그 요청은 결과대로, drain 멈춤(`self_quarantined`) | — |

`launch_failed` 를 가리려면 단계 보고(`StepReport`, `internal/cirun/cirun_report.go`)에 프로세스를 띄우기 전
실패를 표시하는 필드(`launch_failed`, `omitempty`)를 더한다. `BeginLaunch`·`startProcess` 의 오류 경로
(`internal/cirun/resource_cleanup.go`)가 그 표시를 남긴다.

`unknown` 의 `max_attempts` 처리와 결과·영수증의 서로 가리킴은 TASK-639 «drain 한 번» 끝의 «`unknown` 과 시도
횟수» 에 있다.

### 그 밖

- MON-007 최초 기록에서 background `full` 94건 중 26건이 5분 `wait_timeout` 뒤 timed_out 이었다. drain 이 열린
  창에서 대기 한계를 늘리고 열린 창 밖에서는 aging 에 닿지 않는 짧은 시도를 되풀이하는 이유다.
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는 대상의
  `integration-ci-verifier` 가 head 일치로 판정한다(ADR-0013 7절).
- 중첩 입장 거절(`internal/cirun/cirun.go:108`)은 프로필에 admission 이 있으면 걸린다.
  - 모드가 `required` 면 정책이 없어도 거절한다. 빈 값도 `required` 로 동작한다. `when-policy-configured` 를
    글자 그대로 쓴 경우만 정책 없는 경로로 빠지기 때문이다(`internal/cirun/cirun.go:104`,
    `docs/ci-resource-admission.md:59`).
  - `when-policy-configured` 이고 자식 환경에 정책이 없을 때만 그 앞의 `not_configured` 경로를 탄다.
  - drain 은 `HeldLease` 로 이 경로를 쓰지 않는다. 단계가 부르는 admission `dva ci` 가 이 경로로 빠지지 않도록
    drain 은 쓴 policy 경로를 단계 환경의 `DVA_RESOURCE_POLICY` 로 넣는다(`--policy` 로만 받아도,
    `internal/cli/resource_policy_path.go`).
- 문서: 입구·조회는 `docs/ci-queue.md`(636 이 만드는 문서)에, drain·CPU 몫은
  `docs/ci-resource-admission.md` 에, 남긴 트리를 지우는 운영자 절차는 `docs/ci-resource-recovery.md` 에
  적는다. schedule 파일 형식은 636 이 적는 곳을 가리킨다. CHANGELOG `[Unreleased]` 에는 예약 이름 `queue` 를
  `### Changed` 의 `**Breaking.**` 항목(TASK-637 «이름과 자리»)으로, `admission.cores`·`dva
  resource run --queue-share`·`--cpu` 를 `### Added` 로 적는다.

## Completion Criteria

- [x] drain 은 636 의 `ReadSchedule`·`Schedule.Gate`·`EffectiveLimit`·`CheckPolicy`·`ModeAt`·`NextFocusStart`·`LongestHeavyRoom` 만 쓰고(창·시간대·유효 한계 계산을 따로 두지 않음), `--schedule`·`DVA_CI_SCHEDULE` 로 schedule 을 받으며, `CheckPolicy` 가 거절하면(`try_wait` 이 `aging_interval` − 2s 보다 큼) 2 로 끝난다 | verify: human — 코드 검토와 설정 검증 시험의 결과를 확인한다
- [x] drain 의 입장은 `background` 이고 class 는 `admission.class` 이며, 열린 창 밖의 대기 항목은 `try_wait` 보다 오래 남지 않고 시도 사이 `retry_interval` 을 두며 W(`wait_timeout`) 뒤 되돌리고, 열린 창에서는 W 까지 한 번 기다린다 | verify: human — 입장 시험의 결과를 확인한다
- [x] `busy`·대기 한계·창 판정 거절 뒤 drain 이 같은 요청을 다시 꺼내지 않고 멈춘다 | verify: human — 경합 시험의 결과를 확인한다
- [x] `focus` 창은 heavy 만 보류해 heavy 가 아닌 요청은 꺼내고, `load` 창의 부하 초과와 모든 창의 스왑 초과는 drain 을 `load_high` 로 멈추며, heavy 의 꺼냄 조건은 `Gate` 에 L = `EffectiveLimit`(`wait_timeout` + 실행 제한 + `grace`)을 넘기고 W = max(`wait_timeout`, `min_wait`, 열린 창이면 B − 지금 − R)로 «지금 + W + R ≤ B» 를 따로 보며(아니면 `window_boundary`), 재확인은 R = 실행 제한 + `grace` 로 하고, 벽시계 감시는 heavy 를 B 에서만 끊고 heavy 가 아닌 실행은 끊지 않으며, `exceeds_window` 는 max(L, `min_wait` + R)를 `LongestHeavyRoom(지금, 지금 + 7일)`(이미 들어선 비-`focus` 구간은 지금부터 잼)과 견주어 정하고, DST 로 한 시간 긴 밤에만 맞는 한계는 그 밤 7일 전부터만 꺼내며, 거르기는 그런 후보를 넘기지 않아 4.3 에서 `skipped`(`exceeds_window`)로 끝난다(New York 2026-10-31 시험) | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
- [x] 결과 대응 표의 모든 줄과 `max_attempts` 처리가 구현된다 | verify: human — 결과 대응 시험의 결과를 확인한다
- [x] drain 작업 트리가 모든 결과 뒤 지워지고, 정리는 `HostRoot()/drain/worktrees/` 아래만 건드리며 quarantine 된 요청의 트리는 남긴다 | verify: human — 임시 저장소 시험의 결과를 확인한다
- [x] 작업 트리 밖 설정(`config_outside_head`, 설정·덮어쓰기·모듈 파일의 심볼릭 링크 포함)·서브모듈·`env_file` 의 (L, `EnvFileState`) 목록의 차이(`env_file_drift`: 선언·`${VAR}` 풀이가 달라진 목록, 어느 쪽으로든 바뀐 있음, 요청자 작업 트리가 회수되어 없어진 파일, 바뀐 내용 sha256, `--head` 요청 포함)는 실행 전에 `skipped` 이고, 목록이 같으면 drain 은 레코드의 요청자 설정 디렉터리에서 `env_file` 을 읽어 실행하며(무시된 `.env` 는 `ignored_input` 이 아님), 레코드에는 `env_file` 내용이나 사본 없이 sha256 만 남고, head 에 없는 꼭대기 안 설정 입력(끌어낸 덮어쓰기 파일·모듈 파일, 스테이지만 한 파일, 무시된 심볼릭 링크와 경로 중간의 무시된 디렉터리 링크 포함, `--follow-symlinks` 로 본 head 기준)은 요청이 레코드 없이 `ignored_input` 으로 돌려주되 커밋된 디렉터리 링크를 거친 head 의 입력은 받아들이고, 열쇠는 `RequestKey{…}` 와 `KeyLocation`·`Digest()` 로만 만들고, 입력 검사는 열쇠를 만들기 전에 합쳐질 요청에도 매번 돌고 중복 규칙과 `--rerun` 상한은 잠금 안에서 다시 보며 검사에서 끝난 요청은 `--rerun` 몫을 쓰지 않으며, 프로세스를 띄우기 전 실패한 단계(`launch_failed`)만 있는 결과는 `unknown` 이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다

## Review Attempts

### 1. 2026-12-06 — reviewer: Claude Opus 5.5 subagent(effort high, 읽기 전용), executor: 실행 `queue-reland`(5776db52)

- head `5776db52`(base `b60dba84`, 11 커밋)에 대해 VERDICT: PASS, BLOCKER·MAJOR 없음.
  `ce task review-evidence` 증거
  `1348b94c8aafcb014e1ddc013c2ea4aa49b12fac712e35262cf5252f8b1d6868` 로
  기록했고 `run-finish` 가 그 증거로 develop 에 통합했다. MINOR 4건은
  [ISSUE-629](../_archive/issue/629-queue-bundle-revert-findings.md) F5 끝 항목과 F6–F8 에 남겼다.
  앞선 리뷰들의 지적은 재착지 브랜치의 커밋에 반영했다.
- 시험 기록: 브랜치 CI run 47566901539, develop CI run 47568884764(둘 다 `5776db52`,
  success). 개발 장비에서는 시험을 돌리지 않았다.
- 사용자가 2026-12-06 위 CI 기록을 `verify: human` 기준의 시험 기록으로 수용했다
  (TASK-639 의 `HeldLease` 영수증 기준과 정리 미확인 quarantine 기준 포함). 그래서 그
  기준들을 체크했다.
- 다음 전환: done.
