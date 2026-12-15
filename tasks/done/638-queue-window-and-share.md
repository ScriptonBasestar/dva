---
id: TASK-638
title: "ci: answer the queue window question and declare the queue CPU share"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
delivered-by: 5776db52
quality-review: pass
quality-review-evidence: "card ## Review Attempts 1 (Claude Opus 5.5 subagent, VERDICT: PASS, review-evidence 1348b94c on 5776db52)"
created: 2026-12-05
depends-on: []
---

## Summary

[TASK-635](635-queued-run-requests.md) 의 2단계다. 예약 실행기가 묻는 창 질의 `dva ci queue window`
(«창 질의»), drain 이 쓰는 schedule 파일의 뜻(«schedule 파일»), 대기열의 코어 몫·점수 몫과 코어 수 선언
(`admission.cores`, `dva resource run --queue-share --cpu`, «CPU 몫»)을 더한다. 636 의 schedule 읽기·창
판정을 부르고 따로 계산하지 않는다. 이 단계의 구현은 다른 단계 카드에 기대지 않는다. drain(TASK-639)과 636 의
동기 leader 가 이 몫으로 입장한다. 몫의 판정·선언과 `dva resource run --queue-share` 는 TASK-638 이 구현하고,
drain 과 `QueueShare` 동기 leader 의 참가(`cirun.Options.QueueShare`, `HeldLease`)는 TASK-639 «cirun 변경» 이
구현한다. 세 참가자를 함께 묶는 몫 기준은 TASK-635 «단계 카드» 의 배치 규칙대로 TASK-639 에 있다.

구현·리뷰 capability grade: 둘 다 `strong`.

본문을 읽는 규칙(절 이름 «…», 번호만 쓴 단계, «이 카드» 의 뜻)은 TASK-635 «단계 카드» 에 있다.

### 창 질의 `dva ci queue window`

ADR-0013 은 devenv 의 bash 예약 실행기(`config/nightly-audit/run.sh`)가 창 판정을 dva 에 묻게 하고, 그 명령의
이름을 이 카드에 맡겼다. devenv 가 창 표와 DST 규칙을 bash 로 다시 만들지 않게 하려는 것이다.

- 꼴: `dva ci queue window --class <light|heavy> --wait-timeout <기간> --execution-timeout <기간>
  [--schedule <경로>] [--policy <경로>]`. 기간 플래그의 이름과 뜻은 `dva resource run` 의 같은 이름 플래그
  (`internal/cli/resource.go:286–291`)와 같다. 그래서 예약 실행기는 그 단계를 감쌀 `dva resource run` 에 줄
  값을 그대로 넘긴다. schedule 경로는 `--schedule`, 없으면 `DVA_CI_SCHEDULE`, policy 경로는 `--policy`,
  없으면 `DVA_RESOURCE_POLICY` 다(drain 과 같다).
- 판정은 drain·`--wait` 와 같은 636 함수만 쓴다(636, 아래 «동기 경로와 같이 쓰는 것»).
  1. `cirun.ReadSchedule(path)` 로 `*Schedule` 을 얻는다.
  2. policy 를 `resourceadmission.ReadPolicy` 로 읽어 `aging_interval` 로
     `(*Schedule).CheckPolicy(aging)` 를 부른다. `--wait` 도 같은 검사를 한다(636
     `internal/cirun/queue.go:123`). 그래서 drain·`--wait` 가 거절할 schedule 에 이 명령이 «시작 가능» 이라고
     답하지 않는다.
  3. `(*Schedule).EffectiveLimit(ProfileLimits{Timeout: execution-timeout,
     WaitTimeout: wait-timeout})` 로 L.
  4. `(*Schedule).Gate(지금, class == heavy, L, cirun.SampleHost())` 가
     `GateDecision{Start, Mode, Reason}` 을 낸다. `SampleHost()` 는 load5·CPU 수·스왑 사용량을 읽는다.
  이 명령은 창·한계 계산을 따로 두지 않는다. `grace` 는 schedule 에서 오므로 예약 실행기는 그 값을 몰라도 된다.
- 문서(`--json` 이면 한 줄 JSON): `start`, `mode`(`open`·`load`·`focus`), `reason`(보류 까닭, 시작 가능이면
  없음), `effective_limit`(L), `next_focus_start`(B, `(*Schedule).NextFocusStart(지금)`, «636 이 내보낸
  것»(TASK-635)), `host`
  (`load5`·`cpus`·`swap_used`, 읽지 못했으면 오류 글).
- 읽기 전용이다. 읽는 것은 schedule 파일, policy 파일(`aging_interval` 만 쓴다), 호스트 표본뿐이다. 프로젝트
  설정·요청 레코드·lease 상태를 읽지 않고, lease·상태·파일을 바꾸지 않으며, 단계를 띄우지 않고 기다리지
  않는다. 그래서 가드가 조회로 허용한다(TASK-637 «이름과 자리»). 대답은 그 순간의 것이고 자리를 잡아 두지 않는다. 실제
  입장은 그 뒤의 `dva resource run --queue-share` 가 한다(«CPU 몫»). heavy 자리(`max_heavy`)와 ADR-0006 점수
  계산은 이 명령도 636 도 바꾸지 않는다.
- 종료 코드(0 이 아니면 예약 실행기는 시작하지 않는다):
  - 0: 지금 시작할 수 있음.
  - 6: 보류(문서의 `reason`). 판정은 됐다. 1 은 cobra 오류와 루트 실패(`internal/cli/root.go`)의 타입 없는
    코드이고, 3·4·5 는 drain·조회가 다른 뜻으로 쓰므로 쓰지 않는다. 보류를 1 로 내면 `window` 가 없는 옛 dva
    의 실패를 매일 밤 «보류» 로 읽어 조용히 돌지 않게 된다(MON-007 과 같은 실패). 6 은 dva 의 어떤 종료에도
    쓰이지 않는다(2026-12-05 확인). dva 가 정해 내는 코드는 0·1·124
    뿐이고(`internal/cli/root.go:205–330`·`:518` 의 `os.Exit`, `internal/cli/ci_deadline.go:18` 의
    `deadlineExitCode`), `internal/cli/root.go:273`·`:278` 의 자식 종료 코드 전달은 자식을 띄우는
    `dva resource run`·`DVA_DEADLINE` 감독에만 있어 자식이 없는 `window` 에는 닿지 않는다. 636 이 들어온
    develop(e59036e4)의 `internal/`·`docs/` 를 grep 하면 6 은 시험 자료 `internal/cirun/testdata/oci/
    pids.c:22` 의 `_exit(6)` 뿐이다.
  - 2(상태 `rejected`): schedule·policy 를 읽지 못했거나 잘못됨, `CheckPolicy` 나 `EffectiveLimit` 가
    거절함(`config_error`, drain 의 TASK-639 «drain 한 번» 1 과 같은 이유 이름), `--class`·기간 값이 없거나
    잘못됨(`invalid_request`). 플래그 값 검사는 `RunE` 안에서 해 타입 종료로 낸다.
  2·6 은 `requestExit` 로 낸다(문서 하나). 0·2·6 밖의 코드는 판정이 아니라 실패이므로 예약 실행기는 실패로
  기록한다.
- 이름 `window` 는 ADR-0013 의 «창» 이다. `dva ci queue` 묶음 안이므로 예약 프로필 이름은 늘지 않는다.

### 동기 경로와 같이 쓰는 것

TASK-636 과 나눈 일(TASK-635 의 같은 절) 가운데 이 단계의 것이다.

- **schedule 읽기.** 636 `ReadSchedule(path)`(`internal/cirun/schedule.go:81`)다. 파일 검사는
  `resourceadmission.ReadHostFile`(`:82`), `DisallowUnknownFields` 와 값 하나(`:87–95`), 검증
  (`validate`, `:102–177`)을 한다. 기본 경로 환경 변수는 `ScheduleEnv` = `DVA_CI_SCHEDULE`(`:19`)이고,
  시간대 자료는 `time/tzdata` 로 바이너리에 들어 있다(`:12`). policy 에 걸리는 검사는
  `CheckPolicy(aging_interval)`(`:180–185`)이고 drain 도 TASK-639 «drain 한 번» 1 에서 부른다.
- **창 판정.** 636 `Schedule.Gate(now, heavy, limit, host) GateDecision{Start, Mode, Reason}`
  (`:238–284`)다.
  - heavy 는 `focus` 창에서 시작하지 않고, 다른 창에서는 «지금 + limit» 이 다음 `focus` 시작을 넘지 않을 때만
    시작한다. heavy 가 아닌 요청은 경계를 보지 않는다.
  - `load` 창은 «5분 load / CPU 수 < `max_load5_per_cpu`» 를 class 와 상관없이 시작할 때 본다. 스왑은 모든
    창에서 «사용량 < `max_swap_used_bytes`» 다. 읽지 못한 표본(`HostSample.Err`)은 조건 불만족이다.
  - 표본은 636 `SampleHost()`(`:231–234`, `hostload_*.go`)다.
  - limit 는 부르는 쪽이 넘긴다. 꺼냄은 `Schedule.EffectiveLimit(ProfileLimits{Timeout, WaitTimeout})`
    (`:383–391`, 곧 `wait_timeout` + 실행 제한 + `grace`)를 넘기고, lease 를 받은 직후 재확인은 «그 값 −
    `wait_timeout`»(실행 제한 + `grace`)을 넘긴다(TASK-640 «창 경계»). 그래서 drain 은 `grace` 값을 따로 읽지 않는다.
- **CPU 몫 참가.** 636 의 동기 leader 는 프로필 입장 때 대기열 몫에 참가한다(`cirun.Options.QueueShare`,
  «CPU 몫»). 이 필드는 이 카드가 더하고 636 이 켠다.

### CPU 몫

ADR-0013 3절(develop d452720f1): 대기열과 예약 실행기가 동시에 낸 작업은 모든 창에서 두 상한을 함께 지킨다. 사람이
직접 낸 실행에는 어느 상한도 걸리지 않는다. 두 상한은 ADR-0006 3항의 점수 규칙에 더해지는 조건이고 그것을
대신하지 않는다. 지금 정책으로는 표현할 수 없다. `capacity` 는 사람 실행까지 묶는 하나의 전역 예산이고 무게는
class 별 둘뿐이며(`internal/resourceadmission/policy.go:18–21`·`:72`), 코어 선언이 없다. 그래서 같은 dva
admission 안에 셋을 더한다. 코어 수 선언, 코어 몫, 점수 몫이다. 판정자는 여전히 `resourceadmission.Acquire`
하나다(ADR-0006 2항, ADR-0013 6절). 코어 선언도 협력적 분류이지 CPU 강제가 아니다(ADR-0006 6항,
`docs/ci-resource-admission.md:21`).

- **코어 몫.** `resourceadmission.QueueCoreShare()` = max(1, ⌊`runtime.NumCPU()` / 2⌋)다(20 이면 10).
  dva 가 호스트에서 계산하고 정책 필드로 두지 않는다. 정책은 `DisallowUnknownFields` 이고(`policy.go:64`)
  모든 입장이 함께 읽으므로, 필드를 더하면 같은 호스트의 옛 dva 가 정책을 읽지 못한다. «항상 절반은 아니»
  므로 MON-007 에서 다시 정할 때 이 함수를 바꾸거나 별도 카드에서 정책 필드를 연다.
- **점수 몫.** `QueuePointShare(policy)` = ⌊`capacity` / 2⌋ 다(첫값 4 면 2). 정책 값에서 계산하므로
  정책을 넓히지 않는다. ADR-0006 3항의 첫값은 «총 4점, 실행 최대 3개, heavy 최대 1개이며 heavy 2점/light
  1점» 이다(devenv `config/agents/ci-resource-policy.base.json` 의 `capacity` 4·`max_running` 3·`max_heavy`
  1·`weights`). 점수 몫이 보장하는 것은 남는 점수와 사람의 light 입장뿐이다. 대기열이 점수를
  다 쥐지 못하므로 사람의 light 실행은 점수가 모자라 막히지 않는다.
- **heavy 자리는 보장하지 않는다.** `max_heavy` 1 은 점수와 따로 heavy 를 한 번에 하나만 들이고, 지금
  프로필은 모두 heavy 다. 그래서 대기열(drain, 동기 leader)이나 예약 실행의 heavy 가 돌고 있으면 그 하나뿐인
  heavy 자리를 쥐고, 사람의 heavy 실행은 그 실행 뒤에서 기다린다. 사람 쪽은 길게는 그 실행의 실행 제한만큼
  기다리거나, 그보다 먼저 자기 admission `wait_timeout`(devenv `dva.yml`:
  `commit`(`integration`)·`full`·`audit`·`timing` 5분, `unit-preview`·`test-preview` 1초, `dev` 는
  admission 없음)이 지나 입장 대기 시간 초과로 끝난다. 1초 프로필은 heavy 가 돌고 있으면 곧바로 끝난다.
  이 카드는 heavy 자리를 나누지 않는다. 그것은 ADR-0006 3항의 규칙을 바꾸는 일이다. `focus` 창에서는
  대기열의 heavy 가 돌지 않으므로 이 대기는 열린 창과 중간 창(08:00–09:00, 16:00–02:00)에서 생긴다. MON-007
  종료 조건 (c)가 drain·예약 실행이 아닌 5분 프로필의 대기 시간 초과 비율(5% 이하)을 재고 1초 프로필의 것은
  따로 적는다. (c)를 맞추지 못하면 대기 시간 초과가 생긴 창을 적어 그 창의 heavy 처리를 사용자에게 선택지로
  묻는다(이 카드가 정하지 않는다). 근거는 ADR-0013 Consequences «heavy 자리» 와 MON-007 (c)이고, 둘 다
  커밋·푸시되어 있다(ce-devenv develop 8bf223de8).
- **코어 수 선언.** 코어와 점수는 단위가 달라 서로 환산하지 않고 각자 센다.
  - 프로필: `admission` 블록에 선택 필드 `cores`(양의 정수)를 더한다(`internal/config/ci.go:58–64` 의
    `CIAdmission`). 검사는 class 검사 옆에 둔다(`:154`). `cores` 는 공개 admission 선언이라 그것을 쓴
    프로필만 configuration shape fingerprint 가 바뀐다(`docs/ci-resource-admission.md:66`).
  - `dva resource run`: 선택 플래그 `--cpu <n>`(양의 정수)을 더한다(`internal/cli/resource.go:286–291` 의
    플래그 옆). 대기열 몫에 참가하는 표시 `--queue-share` 도 더한다. `--cpu` 는 `--queue-share` 와 함께만
    받는다(사람 실행에는 상한이 없으므로 선언이 뜻이 없다). 예약 실행기의 dva 프로필이 아닌 단계
    (localisation·bindings)를 `dva resource run --queue-share --class <c> --cpu <n>` 로 감싸는 일은 devenv
    TASK-215 범위 4 다(ADR-0013 1절). 시작 전에 `dva ci queue window` 로 창을 묻는다(«창 질의»).
  - 중첩 입장 거절은 그대로 둔다. `dva resource run` lease 안에서 부른 `dva ci <profile>`(admission 이 있는
    프로필)은 지금처럼 «nested resource admission is unsupported» 로
    거절된다(`internal/cirun/cirun.go:97–99`, `dva resource run` 안의 `dva resource run` 은
    `internal/cli/resource.go:60–62`, ADR-0006 6항 «검증된 상속이 없는 중첩 admission … fail-closed로
    거부»). 그래서 `--queue-share` 는 dva 프로필이 아닌 단계만 감싸고,
    예약 실행기의 dva 프로필은 감싸지 않고 `dva ci <profile> --queue` 로 대기열에 넣는다. drain 은
    `DVA_RESOURCE_SUPERVISED` 가 있으면 시작하지 않는다(TASK-639 «drain 한 번» 1).
  - 선언이 없으면 light 는 1코어, heavy 는 코어 몫 전체다(ADR-0013 3절). 작업마다 선언하므로 가벼운 작업은
    여럿, 무거운 작업은 적게 동시에 돈다(«작업스펙에 따라 조율»). 짧고 가벼운 프로필을 `class: light` 와 작은
    `cores` 로 다시 선언하는 일은 ADR-0013 Consequences «분류의 틈» 대로 이 카드의 후속이다.
- **참가하는 lease.** lease 요청에 `Pool`(`queue`)과 `Cores` 를 더한다. `Acquire` 는 지금 signature 그대로
  두고(`internal/resourceadmission/admission.go:173`) 이 둘을 받는 변형을 새로 둔다. 참가하는 것은 셋이다.
  - drain 이 꺼낸 실행.
  - 636 의 동기 leader: `cirun.Options.QueueShare` 가 참이면 `cirun.Run` 의 프로필 입장이 `Pool`·`Cores`
    를 넘긴다.
  - devenv 예약 실행기의 단계: `dva resource run --queue-share`.
  `Pool` 없는 lease(사람이 낸 `dva ci`, `--queue-share` 없는 `dva resource run`)는 지금의 판정만 받는다.
- **판정.** `Acquire` 의 `pick`(`admission.go:285`)에 조건 둘을 더한다. `Pool` 이 `queue` 인 대기 항목은 둘 다
  맞을 때만 뽑힌다.
  - 코어: `running` 인 `queue` 항목의 `Cores` 합 + 자기 `Cores` ≤ `QueueCoreShare()`.
  - 점수: `running` 인 `queue` 항목의 class 무게(`weights[class]`) 합 + 자기 class 무게 ≤
    `QueuePointShare(policy)`.
  - 기존 판정(`capacity`·`max_running`·`max_heavy`, class 무게)은 모든 항목에 그대로 걸린다.
  - 몫에 막힌 `queue` 항목은 다른 항목을 막지 않는다(«현재 용량에 들어가지 않는 요청은 … 다음 요청을 막지
    않는다», `docs/ci-resource-admission.md:26`). 오래 기다린 heavy 의 용량 예약(`:27`)은 전역 용량 부족에만
    하고, 몫 부족에는 하지 않는다.
- **몫보다 큰 작업.** `Cores` > `QueueCoreShare()` 이거나 class 무게 > `QueuePointShare(policy)` 이면 영원히
  들지 못한다. 내지 않고 까닭을 기록한다(ADR-0013 3절). drain 은 `skipped`(이유 `exceeds_queue_share`, 문서에
  어느 상한인지 `cores`·`points` 를 싣는다)다. `dva resource run --queue-share` 는 입장 전에 오류(2, 같은
  이유)다. 정책 첫값(heavy 2점, 몫 2점)에서는 heavy 하나가 점수 몫을 채우므로, 대기열의 heavy 는 한 번에
  하나다. `max_heavy` 1 때문에 그 하나는 호스트 전체의 heavy 자리이기도 하다(위 «heavy 자리는 보장하지
  않는다»).
- **worker 수.** `queue` lease 의 단계 worker 총량은 min(정책 `worker_limits[class]`(있으면), `Cores`)다.
  나누는 방식은 지금의 프로필 입장과 같다(`internal/cirun/cirun.go:189–193`, 총량을 병렬 단계 수로 나눠
  `DVA_RESOURCE_WORKER_LIMIT`). 그래서 선언한 코어 수가 단계의 worker 수를 묶는다.
- **상태 파일.** 대기 항목 `entry`(`admission.go:18–27`)에 `Pool`·`Cores` 를 `omitempty` 로 더한다. 옛 dva 는
  `json.Unmarshal`(`admission.go:163`)로 모르는 필드를 무시하므로 상태를 읽는다. 다만 옛 dva 가 `pick` 을
  계산하면 몫을 모른다. 그래서 같은 호스트에 두 판이 섞여 도는 동안은 몫이 지켜지지 않을 수 있다.
  `docs/ci-resource-admission.md` 에 같은 호스트의 dva 를 한 판으로 맞추라고 적는다. `dva resource status`
  (`internal/resourceadmission/status.go:21` 의 `StatusEntry`)는 `pool`·`cores` 를 보인다.

### schedule 파일

schedule 은 resource policy 와 다른 파일이다. resource policy 는 `DisallowUnknownFields` 이고 모든 입장이 함께
읽으므로(`internal/resourceadmission/policy.go:64`) 그 스키마를 넓히지 않는다. 형식·읽기·검증의 정본은 636 의
`Schedule`(636 `internal/cirun/schedule.go:30–47`)과 `ReadSchedule`·`validate`(`:81–177`)다. 이 카드는
형식을 다시 정하지 않고, drain 이 쓰는 뜻만 적는다.

- `version`(1), `timezone`(IANA 이름, 예 `Asia/Seoul`), `windows`(`{start, end, mode}`, `HH:MM`, 시작
  포함·끝 제외, `end <= start` 면 다음 날, 하루를 정확히 한 번 덮고 `focus` 가 하나 이상, `:114–151`). 두
  번 있는 시각과 건너뛴 시각의 규칙은 `wallInstant`(`:195–219`)다.
- `mode` 는 `open`(창 조건 없이 시작), `load`(부하 조건을 만족할 때 시작), `focus`(heavy 는 시작하지 않고,
  heavy 가 아닌 요청은 시작)다(`:65–70`).
- `load` 객체(`:34`·`:57–63`): `max_load5_per_cpu` 는 `load` 창에서 시작할 때만, `max_swap_used_bytes` 는 모든
  창에서 본다. 둘 다 미만이어야 시작한다. devenv 값은 ADR-0013 3절의 0.25 와 (resource-guard
  `SWAP_CRITICAL_GIB` − 8) GiB 다.
- 기간 값(Go duration, 모두 0 보다 큼, `:158–165`):
  - `grace`: 중단 유예다. 모든 요청에 같은 값이고 `minScheduleGrace` = `procgroup.TerminateGrace` + 2s 이상이다
    (`:21–23`·`:167–169`). drain 은 이 값을 `EffectiveLimit` 을 거쳐서만 쓴다.
  - `min_wait`: drain 의 입장 대기 한계 W 의 하한이다(TASK-640 «창 경계»). 동기 경로는 쓰지 않는다.
  - `try_wait`: 열린 창 밖 입장 시도 한 번의 대기다. `CheckPolicy` 가 policy 의 `aging_interval` − 2s 이하를
    본다(`:180–185`, ADR-0013 5절의 «aging 첫값보다 짧게» 와 만료 뒤 대기 항목 정리 1s 의 여유).
  - `retry_interval`: 열린 창 밖 입장 시도 사이 간격(벽시계)이다.
  - `watchdog_interval`: 벽시계 감시 간격이다. 30초 이하다(`:170–172`).
  - `retention`: 끝난 레코드 보존 기간이다.
- 정수 `max_attempts`(1 이상, `:173–175`).
- devenv 의 값(02:00–08:00 `open`, 08:00–09:00·16:00–02:00 `load`, 09:00–16:00 `focus`, `Asia/Seoul`)과
  임계값은 ADR-0013 1·3절이 정한다. 이 파일은 devenv ISSUE-210(브랜치 `dev/claude/mst/fix/dva-ci-schedule-210`,
  ce-devenv develop 에는 아직 통합되지 않음)이 만들고, 설치 경로는 `${XDG_CONFIG_HOME:-~/.config}/ce/ci-schedule.json`
  이다. `DVA_CI_SCHEDULE` 은 devenv 의 44-env 와 nightly-audit `run.sh` 가 내보낸다. drain 의 launchd 설정(devenv
  TASK-215)의 `ExitTimeOut` 은
  `grace` + 작업 트리 제거(30s)보다 길어야 한다. 짧으면 launchd 의 SIGKILL 이 `drain_lost` 를 남긴다.

## Completion Criteria

- [x] 창 질의 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue window' docs/ci-queue.md` (observed 2026-12-06)
- [x] `dva ci queue window` 는 636 의 `cirun.ReadSchedule`·`CheckPolicy`·`EffectiveLimit`·`Gate`·`SampleHost` 로만 판정하고, schedule·policy 파일과 호스트 표본 밖의 것을 읽지 않고 아무것도 바꾸지 않으며, 시작 가능 0·보류 6·schedule·policy·인자 오류 2 를 문서와 함께 낸다 | verify: human — 코드 검토와 창 질의 시험의 실행 기록을 확인한다
- [x] `dva resource run` lease 안의 admission `dva ci <profile>` 은 지금처럼 중첩 입장으로 거절된다 | verify: human — 중첩 입장 시험의 실행 기록을 확인한다
- [x] 대기열의 코어 몫과 점수 몫이 문서에 적힌다 | verify: `rg -q -F 'QueueCoreShare' docs/ci-resource-admission.md` (observed 2026-12-06)
- [x] 프로필의 코어 수 선언이 문서에 적힌다 | verify: `rg -q -F 'admission.cores' docs/ci-resource-admission.md` (observed 2026-12-06)
- [x] `dva resource run` 의 대기열 몫 참가와 코어 수 선언이 문서에 적힌다 | verify: `rg -q -F -e '--cpu' docs/ci-resource-admission.md` (observed 2026-12-06)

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
- 2026-12-06 종결 확인(develop `de4acf81`): 명령 기준 4개를 다시 실행해 모두
  통과했다.
- 사용자가 2026-12-06 위 CI 기록을 `verify: human` 기준의 시험 기록으로 수용했다
  (TASK-639 의 `HeldLease` 영수증 기준과 정리 미확인 quarantine 기준 포함). 그래서 그
  기준들을 체크했다.
- 다음 전환: done.
