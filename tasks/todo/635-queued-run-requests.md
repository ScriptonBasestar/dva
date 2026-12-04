---
id: TASK-635
title: "Record CI run requests and drain them under a host window"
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

1. **요청 기록** `dva resource request <profile> --root <절대경로> --head <40자 SHA>`: 요청 레코드를 쓰고 곧바로
   끝난다. 어떤 프로필 단계도 시작하지 않는다. `--json` 은 루트의 전역 bool 이라 `dva --json resource request …`
   도 같은 꼴이다.
2. **비우기** `dva resource drain --policy <절대경로> --schedule <절대경로>`(`--policy` 는 `DVA_RESOURCE_POLICY`
   로도 받는다): 호스트 실행기(devenv launchd)가 부르는 명령이다. 아래 «drain» 을 따른다.
3. **대기 목록** `dva resource pending [--json]`: 요청 레코드만 읽어 대기·실행 중 요청을 시각 순으로 보여 준다.
   lease·작업 트리·요청 상태를 바꾸지 않는다. `dva resource status` 는 lease 를, 이 명령은 요청을 보여 준다.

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
- 레코드는 요청 ID·열쇠·profile·root·head·요청 시각·요청자(UID)·상태·시도 횟수·결과 이유·결과 영수증 경로를
  담는다. root 는 `filepath.EvalSymlinks` 로 정규화한다(`cirun`·`ciretry` 와 같다). 열쇠는 정규화한 root·profile·
  head 의 sha256 이다.
- 요청 기록은 root 가 git 작업 트리이고 head 가 그 저장소의 커밋인지(`git cat-file -e <head>^{commit}`) 확인하고,
  아니면 쓰지 않고 실패한다. profile 이 그 head 의 `dva.yml` 에 있는지는 drain 이 본다.
- 상태: `pending` → `running` → `pass`·`fail`·`unknown`·`skipped`. 모든 상태 바꿈은 `requests/` 의 잠금 파일에
  배타 flock 을 잡고 임시 파일 + rename 으로 쓴다. 파일은 0600, 디렉터리는 0700 이다.
- 같은 열쇠의 요청이 `pending`·`running` 이면 새로 만들지 않고 그 요청을 돌려준다. 같은 열쇠의 마지막 요청이
  `pass` 면 새로 만들지 않고 그 결과를 돌려준다. `fail`·`unknown`·`skipped` 뒤에는 새 요청을 만든다. 실패의
  재검사는 같은 head 를 다시 돌리는 것뿐이다. `dva ci retry-failed` 는 Go 시험 실패만 다루고, 그 기록의
  root 인 drain 작업 트리가 지워져 쓸 수 없으며, 결과가 프로필을 만족하지 않는다(`internal/cli/ci_retry.go`).
- 종료 코드: 0 은 요청이 기록·합쳐졌거나 이전 `pass` 를 돌려준 경우다(출력에 상태가 있다). 2 는 인자·root·head
  검증 실패다. 같은 입력과 상태에서 출력은 같다.
- 끝난 레코드는 schedule 의 보존 기간이 지나면 drain 이 잠금 아래에서 지운다.

### drain

- **설정**: `--policy` 는 지금의 resource policy 다. 정책이 없거나 잘못되면 요청을 꺼내기 전에 실패한다.
  `when-policy-configured` 처럼 정책 없이 실행하는 모드는 두지 않는다. 창·부하 기준·중단 유예·재확인 간격·자동
  재시도 상한·보존 기간은 `--schedule` 의 별도 파일과 엄격한 스키마로 받는다. resource policy 는
  `DisallowUnknownFields` 이고 모든 `dva ci` 입장이 함께 읽으므로(`internal/resourceadmission/policy.go`) 그
  스키마를 넓히지 않는다. DVA 는 값을 하드코딩하지 않는다. 중단 유예는 `procgroup.TerminateGrace`·`WaitDelay`·
  lease 해제·작업 트리 제거 시간을 합친 것보다 작으면 설정을 거절한다.
- **한 번에 하나**: drain 은 `HostRoot()/drain/drain.lock` 에 실행 내내 배타 flock 을 잡는다. 잡지 못하면 아무
  것도 바꾸지 않고 «다른 drain 실행 중» 을 출력하고 0 으로 끝난다. 잠금을 잡은 뒤에만 이전 drain 의 흔적을
  정리한다. 남은 `running` 요청은 `unknown`(이유 `drain_lost`)으로 바꾼다.
- **환경**: drain 은 창 경계를 스스로 정하므로 환경에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 가 있으면 요청을
  꺼내기 전에 실패한다. 꺼낸 실행에는 이 둘을 넘기지 않는다.
- **순서**: `pending` 요청을 요청 시각 순(FIFO)으로 하나씩 꺼낸다. 한 번에 한 요청만 실행한다.
- **작업 트리**: 요청마다 `HostRoot()/drain/worktrees/<요청 ID>` 에
  `git -C <root> worktree add --detach <경로> <head>` 로 만든다. 만들 때 `git rev-parse --path-format=absolute --git-common-dir` 를 레코드에 남긴다. 끝나면
  (모든 결과) `git --git-dir=<공통 디렉터리> worktree remove --force <경로>` 로 지운다. 공통 디렉터리가 사라졌으면
  경로만 지운다. 이전 drain 의 흔적은 `worktree list --porcelain` 에서 경로가 `HostRoot()/drain/worktrees/` 아래인
  등록만 지운다. 전역 `git worktree prune` 은 부르지 않는다. root 가 없거나 head 에 닿을 수 없거나 그 head 의
  `dva.yml` 에 profile 이 없거나 잘못되었으면 실행하지 않고 이유를 담은 `skipped` 로 기록한다.
- **실행과 입장**: drain 은 바깥 lease 없이 `cirun` 을 프로세스 안에서 부른다. `dva resource run` 으로 감싸면
  중첩 입장이라 거절된다(`internal/cirun/cirun.go` «nested resource admission is unsupported»). 프로필의
  admission 은 drain 이 덮어쓴다. 우선순위는 프로필 선언과 상관없이 모두 `background` 다(dev·commit 의
  `interactive` 선언도 덮어쓴다). class 는 프로필 선언을 따르고, admission 을 선언하지 않았거나 선언할 수 없는
  프로필(OCI·`child_ci` 단계, `internal/config/ci.go`)은 `heavy` 다. 대기 한계는 아래 창 경계가 정하고 `dva.yml`
  의 `wait_timeout` 은 쓰지 않는다. `cirun` 은 lease 를 받은 직후 단계를 시작하기 전에 drain 이 준 확인 함수를
  부르고, 그 함수가 거절하면 lease 를 놓고 단계 없이 돌아온다. 이 덮어쓰기·확인 함수는 drain 만 쓰는 내부
  옵션이고 CLI 로 열지 않는다.
- **aging**: drain 의 대기자는 aging 을 받지 않는다. 몇 시간 기다린 background 요청이 aging 으로 대화형 입장을
  앞지르거나 용량을 묶지 않는다(`internal/resourceadmission/admission.go` 의 rank·aging, devenv TASK-215 이
  ADR-0013 에 남긴 조건). 중간 창(08:00–09:00, 16:00–02:00)에서는 대기를 schedule 의 재확인 간격으로 자르고,
  그 뒤 요청을 `pending` 으로 되돌려 부하 조건부터 다시 본다.
- **영수증**: 실행 기록의 `root` 는 요청의 정규화한 root 이고, 실제 실행 디렉터리(drain 작업 트리)는 따로
  남긴다. 그래서 root·profile 열쇠의 조회와 이력(`internal/cirun/ci_lookup.go`)이 요청자의 root 로 그 결과를
  찾는다. 영수증과 요청 레코드는 서로의 요청 ID·head·영수증 경로를 기록한다.

### 창 경계

devenv TASK-215 의 규칙(정본은 그 카드가 쓸 ADR-0013)을 따른다.

- 시각은 KST, 창은 시작 포함·끝 제외다. 창과 그 끝: [02:00, 08:00) → 08:00, [08:00, 09:00) → 09:00(부하 조건),
  [16:00, 02:00) → 다음 날 02:00(부하 조건). [09:00, 16:00) 은 금지 창이고 이 안에서는 꺼내지도 입장을 시도하지도
  않는다. 경계 B = min(현재 창의 끝, 다음 09:00) 이다.
- drain 의 «작업» 은 꺼낸 요청 하나다. «유효 한계» 는 입장 대기 한계 + 프로필 실행 제한(`dva.yml` 의 `timeout`,
  예산 해석 뒤 양수가 아니면 프로필 검증이 거절한다, `internal/config/ci_budget.go`) + 중단 유예다. 대기 한계는
  B − 지금 − 실행 제한 − 중단 유예로 정하므로 꺼내기 전 조건은 «지금 + 실행 제한 + 중단 유예 + 최소 대기 ≤ B»
  다. 최소 대기는 schedule 값이고 0 보다 커야 한다. 중간 창이면 부하 조건도 확인한다. 아니면 꺼내지 않는다.
- 입장이 허락된 순간(확인 함수) «지금 + 실행 제한 + 중단 유예 ≤ B» 를 다시 확인하고, 중간 창이면 부하 조건도 다시
  본다. 아니면 lease 를 놓고 요청을 `pending` 으로 되돌린다. 대기 한계가 다해도 `pending` 으로 되돌린다. 이
  되돌림은 시도 횟수에 넣지 않는다.
- B 에서의 중단은 drain 의 벽시계 감시가 한다. 감시는 일정 간격(schedule 값, 30초 이하)으로 벽시계를 읽어 B 를
  넘었으면 실행을 끊는다. Go 의 타이머는 단조 시계라 macOS 잠자기 동안 멈출 수 있어 타이머만 믿지 않는다.
  `DVA_DEADLINE` 으로 끊지 않는다(그 결과는 `timed_out` 이다, `docs/ci-budget.md`). B 에서 끊긴 실행은
  `unknown`(이유 `window_boundary`)이고 B 가 09:00 이면 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007 종료
  조건 (a)). full 은 8–17분 걸린다(`decisions/621-host-slot-serialization.md`).

### 결과 대응

| 실행 결과 | 요청 상태 | 시도 횟수 |
| --- | --- | --- |
| 모든 단계 통과 | `pass` | 넣음 |
| 단계 실패 | `fail` | 넣음 |
| 프로필 `timeout` 의 `timed_out`, 취소, `quarantined`, `admission_failed`, quarantine 된 lease 로 막힘, 호스트 손실, `window_boundary`, `drain_lost` | `unknown` | 넣음 |
| 대기 한계 만료, 입장 순간 재확인 거절, 중간 창 재확인 간격 만료 | `pending` 으로 되돌림 | 넣지 않음 |
| root·head·profile 없음이나 잘못됨 | `skipped` | 넣지 않음 |

`unknown` 요청은 같은 요청 ID 로 시도 횟수를 올려 schedule 의 상한까지 다시 꺼낸다. 상한에 닿으면 `unknown`
으로 남는다. 그 뒤 같은 열쇠의 새 요청은 새 요청 ID 와 새 시도 횟수로 시작한다. 실패나 성공으로 바꾸지 않는다.

### 그 밖

- 요청 기록과 대기 목록은 테스트를 시작하지 않으므로 devenv 가드가 고정 꼴로 허용할 수 있어야 한다.
  `dva resource drain` 은 쌓인 테스트를 띄우므로 devenv 가드가 옵션과 상관없이 거절한다(devenv TASK-218 은
  cobra 가 하위 명령을 찾는 방식으로 읽는다). 에이전트는 drain 을 부르지 않는다.
- MON-007 최초 기록에서 background `full` 94건 중 26건이 5분 `wait_timeout` 뒤 timed_out 이었다. drain 의
  대기 한계를 창에서 정하는 이유다.
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는
  ce-agent-kit 이 head 일치로 판정한다.

진행 중인 관련 브랜치: `dev/codex/mst/feat/bounded-resource-queue`(대기열 상한),
`dev/claude/mbp/fix/step-granular-admission`(단계 단위 입장과 양보). drain 의 대기·양보 설계는 먼저 들어간 쪽을
따른다.

관련: devenv TASK-215, devenv TASK-218, devenv MON-007, `decisions/621-host-slot-serialization.md`,
`docs/ci-resource-admission.md`, `docs/ci-resource-recovery.md`, `docs/ci-budget.md`.

## Completion Criteria

<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 기록 CLI 와 요청 레코드 형식이 문서에 적힌다 | verify: `/usr/bin/grep -q -F 'dva resource request' docs/ci-resource-admission.md`
<!-- markdownlint-disable-next-line MD013 -->
- [ ] drain 의 CLI·schedule 형식이 문서에 적힌다 | verify: `/usr/bin/grep -q -F 'dva resource drain' docs/ci-resource-admission.md`
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `/usr/bin/grep -q -F 'dva resource pending' docs/ci-resource-admission.md`
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 기록 명령은 어떤 프로필 단계도 시작하지 않는다 | verify: human — 단위 시험의 실행 기록에서 단계 시작 0건을 확인한다(시험은 대기열·CI·사용자가 돌린다)
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 레코드가 `statedir.HostRoot()` 아래에 놓이고, 같은 열쇠의 대기·실행 중 요청과 이전 `pass` 는 새 요청을 만들지 않으며, 상태 바꿈이 잠금 아래에서 일어난다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] drain 은 정책·schedule 이 없거나 잘못되었거나 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 가 있으면 요청을 꺼내기 전에 실패하고, 두 번째 drain 은 아무것도 바꾸지 않는다 | verify: human — 단위 시험의 실행 기록을 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] drain 은 창 밖이거나 부하 기준을 넘거나 «지금 + 실행 제한 + 중단 유예 + 최소 대기» 가 경계를 넘으면 요청을 꺼내지 않고, 입장 순간의 재확인에 걸리면 요청을 되돌린다 | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 경계에서 끊긴 실행이 `unknown`(window_boundary)으로 남고, 결과 대응 표대로 상태가 정해진다 | verify: human — 벽시계 감시와 결과 대응 시험의 결과를 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] drain 작업 트리가 모든 결과 뒤 지워지고, 정리는 `HostRoot()/drain/worktrees/` 아래 등록만 건드린다 | verify: human — 임시 저장소 시험의 결과를 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 결과 영수증의 root 가 요청 root 이고 요청 ID 와 검사한 head SHA 를 기록한다 | verify: human — drain 실행 영수증 1건을 읽어 확인한다
