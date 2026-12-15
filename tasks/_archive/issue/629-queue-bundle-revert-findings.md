---
id: ISSUE-629
title: "Findings from the TASK-637–640 integration, revert and re-land"
type: bug
priority: P2
effort: M
exec-tier: standard
status: done
severity: medium
ownership: local
discovered-in: "Findings from the TASK-637–640 integration, revert and re-land"
discovered-at: 2026-12-06
created: 2026-12-06
resolution: fixed
resolved-at: 2026-12-15T14:55:03Z
resolution-summary: "Resolved as fixed."
---

## Summary

TASK-637–640 묶음을 통합했다가 되돌리고 다시 착지하면서 범위 밖이라 남긴 결함 네 가지(F1, F2,
F5, F7), 주석 결함 하나(F6), 시험 결함 하나(F9), 리뷰 NIT 3건(F3), 쓰기 규칙 결함 하나(F4), 커밋 메시지의 부정확한
서술(F8), 도달을 확인하지 않은 후보 둘(F10, F11)을 모았다. F1·F2 는 되돌리는 동안, F5 는 재착지 실행(`dev/claude/mst/fix/queue-reland`) 중에,
F6–F8 과 F10 은 그 실행의 마지막 리뷰(`5776db52`)에서, F11 은 F1 수정의 리뷰에서, F9 는 카드를 닫는 브랜치의 CI 에서, F4 는 묶음 통합 뒤의 develop CI 실패에서 찾았다. F3 은 재착지
실행에서, F1·F9 는 TASK-641 의 선행 조건으로 실행 `dev/claude/mst/fix/fix-ci-timing-flakes` 에서 고쳤고,
F4 는 TASK-641 의 ruleset 변경으로 고쳤다. 카드 유형 `bug` 는 F1·F2·F4·F5·F7·F9 를 따른 것이고, F6 은 주석, F8 은 기록, F10·F11 은 추론이다.
F4 는 처음에 제안으로 적었다가 원인을 확인해 결함으로 고쳤다.

## 소유권 — 이 저장소

F1–F11 은 이 저장소의 코드·문서·이력·저장소 설정이다. F4 의 고칠 곳은 이 저장소의 ruleset 이며
[TASK-641](../../done/641-develop-ruleset-ci.md) 이 고쳤다. `ce` 에는 올리지 않는다.

## 배경

TASK-637–640 묶음(`98079092..bb40b661` 의 27 커밋)을 통합하고, 그 27 커밋을 선언해 한 커밋으로
되돌리는 과정과, 그 묶음을 다시 착지한 실행(`b60dba84..5776db52`)에서 확인했지만 범위 밖이라
고치지 않은 결함과 후보를 한 곳에 모은다. 항목마다
따로 카드로 올릴지는 처리하는 사람이 정한다.

## 발견 사항

### F1. cimetrics 의 100ms WaitDelay 가 성공한 검사를 실패로 바꿀 수 있다 (결함)

- `tools/internal/cimetrics/run.go:113` 이 `cmd.WaitDelay = 100 * time.Millisecond` 를 둔다(이 항목의 줄 번호는
  고치기 전 `469bc0fa` 기준이다).
  Go `os/exec` 의 WaitDelay 타이머는 컨텍스트가 끝날 때뿐 아니라 `Wait` 가 자식의 종료를 본 때에도
  시작한다. 자식이 끝난 뒤 파이프 복사가 100ms 안에 끝나지 않으면 `exec.ErrWaitDelay` 가 난다.
- 관측: 브랜치 CI run 47545048425 에서 `TestMetricsCompletedCheckWinsLaterCancellation` 이
  `run_unix_test.go:67: exec: WaitDelay expired before I/O complete` 로 실패했다. 명령은
  `/bin/sh -c "exit 0"` 이다. 그 run 의 head 는 선언 줄을 보태 다시 만들기 전의 되돌림 커밋이라 지금
  브랜치에 없다. 트리는 c549ee51 로, 통합된 되돌림 커밋 9d6e2140 과 run 47486580437 에서 초록이던
  98079092 의 트리와 같다. 같은 트리가 한 번은 통과했으니 부하에 따른 타이밍 실패로 본다(추론,
  재현하지 않음).
- 두 번째 관측: 이 카드를 고친 브랜치 `dev/claude/mst/docs/close-637-640` 의 CI run 47582818198 (head
  4bf90385)에서 같은 시험이 같은 줄과 메시지로 실패했다. 그 head 의 Go 소스와 `tools/` 는 develop CI
  47568884764 가 초록이던 5776db52 와 같다. 다른 차이는 `tasks/` 와 de4acf81 의 `skills/` 문서뿐이다.
- `preserveCancellation`(`run.go:213-216`)은 취소가 있을 때만 `ErrWaitDelay` 에 취소를 묶고
  (`errors.Join`), 기록은 `run.go:183-186` 에서 `timed_out` 이나 `canceled` 가 된다. 취소가 없는 완료된
  실행의 `ErrWaitDelay` 는 그대로 `failed` 로 남는다(`run.go:180-182`, `run_test.go:31` «completed
  pipe failure unchanged»). 그래서 실제 CI 래퍼에서도 성공한 단계가 실패로 기록될 수 있다.
- 고침: `completedPipeCut`(`tools/internal/cimetrics/run.go`)이 취소가 없고 자식이 성공으로 끝난 실행의
  `ErrWaitDelay` 만 성공으로 되돌린다. 기록은 `partial`·`output_degraded` 로 남아 출력이 잘린 사실을 숨기지
  않는다. 100ms 한도는 그대로이고, 조건은 `TestCompletedPipeCut`·`TestMetricsSuccessfulExitWithOpenPipeStaysSuccess`
  와 `docs/ci-metrics-proposal.md` 에 있다. `docs/ci-metrics.md` 는 doc-check 의 문서 크기 한도(10240 바이트)에
  거의 닿아(10226 바이트) 이 규칙을 담으면 한도를 넘으므로 그 문서에는 적지 않았다. 그 문서에 규칙을 옮기려면
  먼저 나누어야 한다.

### F2. CHANGELOG.md 가 문서화된 보관 트리거를 넘었다 (결함)

- `CHANGELOG.md:2` 의 표식은 `ceiling: 87296 bytes, 1000 lines` 이고, 릴리스에서 바이트가 87296
  이상이거나 줄이 1000 이상이면 v0.2.x 이하를 보관 문서로 옮기라고 정한다
  (`decisions/DECISION-001-changelog-append-only-vs-size-rules.md`).
- 릴리스 커밋에서 잰 크기: v0.4.5(accebda5) 85527 바이트·1005 줄로 줄 기준을 처음 넘었고,
  v0.5.2(a9b1da5b) 100693 바이트·1178 줄, v0.5.3(6a1d335c) 101993 바이트·1194 줄이다. 세 릴리스 모두
  트리거를 넘었는데 보관하지 않았다. bb40b661 에서는 109146 바이트였다.

### F3. TASK-640 리뷰에서 고치지 않은 NIT 3건 (재착지 실행에서 고침)

- `CHANGELOG.md:31` 한 줄이 길다(bb40b661 기준). 줄을 나눴다.
- `docs/ci-queue-drain-outcomes.md:66` 이 checkpoint 실패를 빠뜨린다(bb40b661 기준). 문서에 넣었다.
- 반환 뒤 경합에서 `timed_out` 영수증이 `window_boundary` 로 분류될 수 있다(bb40b661 기준).
  감시는 원인을 붙여 취소하므로 그 실행은 `canceled` 가 되고, `timed_out` 은 프로필 실행 제한으로만
  생긴다. `drainRunSettled`(`internal/cirun/drain_candidate.go`)가 `timed_out` 을 영수증대로 기록한다.

### F4. develop 의 쓰기 규칙이 CI 성공을 요구하지 않는다 (결함)

- dva CI 는 `dev/**` push 마다 돈다(`.github/workflows/ci.yml`). 하지만 브랜치 CI 가 어느 push 에서도 성공하지
  않은 묶음이 develop 에 통합됐다(develop CI run 47538829828 실패).
- 원인(2026-12-06 읽기 전용 조회로 확인): 저장소 ruleset `require-ci`(id 25476604)가 `lint`, `test`,
  `commit-subjects` 를 요구하지만 대상이 `~DEFAULT_BRANCH`(master)뿐이라 develop 은 보호받지 않는다. 또
  저장소 admin 역할의 bypass 가 `always` 이고 조회한 `gh-s` 계정이 그 역할이라, master 에서도 검사를
  건너뛸 수 있다.
- `ce` 쪽 판정(`integration-judgment-runner` → `.gz-git/readiness/check` → `ce validate readiness`)도 CI
  결론을 보지 않는다. 이 항목의 앞선 판은 이를 `ce` 에 새 검사를 더할 제안으로 적었는데, 그 틀이
  틀렸다. `ce` 는 대상 저장소가 선언하는 `integration-ci-verifier` 와
  `integration-authorization-policy: ci-and-review` 를 이미 지원하고 dva 는 둘 다 선언하지 않았다. 다만
  forge CI run 을 그 v3 증거로 바꾸는 계약이 없어, dva 가 선언만으로 쓸 수는 없다.
- 고칠 곳: forge 의 required status checks 는 직접 push 에도 적용되고 이 저장소의 통합은
  fast-forward 라, ruleset 을 develop 까지 넓히고 bypass 를 닫는 것으로 고친다. TASK-641 이 맡는다.
- 고침(2026-12-06): `require-ci` 의 대상에 `refs/heads/develop` 을 더하고 bypass 목록을 비웠다. 적용 뒤
  조회와 확인은 [TASK-641](../../done/641-develop-ruleset-ci.md) 의 완료 기록에 있다.

### F5. 입력 지문이 파일 권한 전체를 담아 모드가 다르면 합류하지 못한다 (결함)

- 합류가 비교하는 입력 지문은 파일 모드 문자열을 해시한다. `joinFlight` 가 `fingerprint`
  (`internal/cirun/queue.go:476`, `internal/cirun/cirun.go:613`)를 부르고, 그 `fingerprintInputs`(`:677`)가
  작업 트리 파일마다 `info.Mode().String()` 을 쓴다(`:729`). 단계 재사용 해시(`internal/cirun/ci_reuse.go`
  의 `reuseInputs`·`reuseOutputState`)도 모드를 담지만 합류와는 따로다.
- 요청자 작업 트리의 파일 모드가 drain 이 checkout 한 모드와 다르면 같은 커밋이라도 지문이 달라진다. 원인은 둘이다. 요청자와 drain 의 umask 가 다를 때, 그리고 도구가 커밋된 파일을 다른
  권한(예: 0600)으로 다시 쓸 때다. git 의 변경 판정은 실행 비트 밖의 모드를 보지 않으므로 두 경우 모두
  작업 트리는 깨끗하다.
- 결과: `joinFlight` 가 받을 수 없다고 판정해(`internal/cirun/queue.go` 480-482 줄) 기다린 쪽이 스스로
  실행한다. 두 방향 모두 그렇다. drain 이 동기 리더의 결과에 합류하지 못하거나
  (`internal/cirun/drain_candidate.go:237`), 동기 `--queue --wait` 가 drain 이 남긴 결과에 합류하지
  못한다(`queue.go:246`). 요청을 건너뛰지는 않고 중복 실행만 생긴다.
- 재착지 실행의 3c415db3 이 시험 fixture 의 0600 쓰기 때문에 이 의존을 드러냈다. fixture 는 이제
  checkout 과 같은 모드로 쓰므로 시험은 모드 차이를 다루지 않는다. 지문에 실행 비트만 담을지
  (git 이 기록하는 모드와 같게) 정해야 한다. 지문 형식을 바꾸면 기존 flight 기록과의 합류가 한 번 끊긴다.
- 모드 해시는 묶음보다 먼저 있었다(`b60dba84` 와 묶음 기준점 `98079092` 의 `cirun.go:707`). 묶음이 새로 더한 것은
  요청자 작업 트리의 지문을 drain 작업 트리의 실행과 합류시키는 일이다. 5e74be44 의 메시지가 이 의존을
  «the restored bundle's design» 으로 적은 것은 그만큼 넓다(F8).

### F6. 요청 레코드의 `Reason` 이 `pending` 으로 돌아온 경로마다 다르다 (주석 결함)

- `markRunning` 은 `Reason` 을 비우고(`internal/cirun/request_store_drain.go:145`), `revertPending` 은
  `Reason` 을 두고 이유를 drain 시도 줄에만 쓴다(`:156`, `drainNote.apply`). `recoverLost` 와
  `applyResult` 는 새 이유를 쓴다(`:186`).
- 그래서 `pending` 으로 돌아온 레코드의 `Reason` 은 경로마다 다르다. claim 뒤 되돌림
  (`internal/cirun/drain_candidate.go:275`, `:362-367`)은 빈 값, claim 전 되돌림(`:260`, 그리고
  claim 이 실패한 `:267`)은 그전 `Reason` 을 그대로 둔다(앞 결과가 없으면 빈 값), `recoverLost` 와 시도 횟수 안의 `unknown` 은 새 이유다.
- 필드 주석 «reason of the current state»(`internal/cirun/request_store.go:81`)가 이보다 좁다. 동작은
  카드 637 의 «결과 이유» 와 `list` 의 마지막 시도 이유 표시와 맞으므로 계약 위반이 아니라 주석 문제다.
- 시험: `recoverLost` 의 `Reason` 은 `request_store_drain_test.go:134` 가, 시도 횟수 안의 `unknown` 의
  `Reason` 은 `drain_outcomes_unix_test.go:175`(`TestDrainLFSFailureIsWorktreeAddFailed`)가 고정한다.
  고정되지 않은 것은 두 되돌림 경로(claim 전과 claim 뒤)다. `revertPending` 시험
  (`request_store_drain_test.go` 70-75 줄)은 `Reason` 을 보지 않고, 재착지 실행의 3c415db3 이
  `TestDrainQuarantineBlockedStops` 의 `rec.Reason` 단정을 뺐다.

### F7. `timed_out` 규칙의 전제가 일부만 시험된다 (결함)

- drain 은 영수증의 `timed_out` 을 결과로 기록한다. 감시가 원인을 붙여 부모를 취소하므로
  (`internal/cirun/drain_hooks.go:172,210`) 감시에 잘린 `Run` 은 `ctx.Err()` 가 `Canceled` 이고
  `canceled` 를 내며, `timed_out` 은 `DeadlineExceeded` 일 때만 생긴다(`internal/cirun/cirun.go:465`).
- `drain_window_unix_test.go:190` 은 감시의 원인이 `errWindowBoundary` 인 것만 본다. 실제 `Run` 을 감시
  아래에서 돌려 영수증이 `canceled` 임을 보는 시험이 없다. 감시를 `WithDeadlineCause` 로 바꾸면 잘린
  실행이 `timed_out` 으로 끝난 것처럼 기록돼도 시험이 잡지 못한다.

### F8. 재착지 실행 커밋 메시지의 부정확한 서술 (기록)

- 1080b3dc 의 «Such a profile is now config_error»: `readDrainConfig` 가 이미 `ResolveCIProfile` 을
  불렀으므로 그 프로필은 커밋 전에도 `config_error` 였다. 그 커밋은 닿지 않는 분기를 지우고 `Run` 에
  `HeldLease` 아래 `host_slot` 거절(`refuseHeldHostSlot`)을 더했으며, «now» 만 넓다.
- 57b42acf 가 «criterion 426» 처럼 줄 번호로 기준을 가리킨다. 5e74be44 가 같은 방식의 인용을 시험 주석에서
  뺀 까닭과 같이, 카드가 바뀌면 가리키는 줄이 달라진다.
- 5e74be44 의 «the restored bundle's design»: F5 마지막 항목.
- 이 커밋들은 develop 에 들어가 공유 이력이므로 고치지 않는다. 이 항목에는 완료 기준을 두지 않는다.

### F9. `TestRunQueuedBudgetAfterBusyReturnsNoOtherRun` 이 예산 안에 `Run` 이 끝난다고 가정한다 (시험 결함)

이 항목의 줄 번호는 고치기 전 `e81e171f` 기준이다.

- 관측: 카드를 닫는 브랜치의 CI run 47584820155 (head b2df03dd)에서 이 시험이
  `queue_test.go:284: the request never retried after the busy run (2 gate reads)` 로 실패했다. 그 head 의
  Go 소스는 develop CI 47568884764 와 브랜치 CI 47583673811 이 초록이던 5776db52·0d796b48 과 같다.
- 시험(`internal/cirun/queue_test.go:262`, TASK-636 e59036e4)은 기다림 예산을 300ms 로 두고 시계를 세 번째
  읽을 때부터 집중 창을 돌려준다. 예산은 요청 열쇠를 만든 뒤 시작한다(`internal/cirun/queue.go:222-223`).
  첫 대기(`:260`, 시계 읽기는 `:308`)와 시작 판정(`:268`)이 두 번 읽고, `Run`(`:273`)이 root 가 바쁘다고
  돌아오면 `queuePoll`(시험에서 20ms, `queue_test.go:108`)을 기다리는 `select`(`:284-288`)로 간다.
- 예산 시작(`:222`)부터 그 `select` 까지 쓴 시간이 300ms 에 이르면 `:286` 이 `ErrQueueWait` 와 빈 보고를
  돌려준다. 시계를 두 번 읽고 `ErrQueueWait` 로 끝나는 반환은 이것 하나다. 동작은 맞고 앞선 `ErrQueueWait`
  단정은 통과했지만, 시계를 세 번째 읽기 전이라 `calls.Load() < 3` 단정이 실패한다.
- 그 사이의 단계는 막히지 않는 한 예산을 보지 않는다. flight 잠금(`:239`)과 `writeFlight`(`:255`), 열린 창의
  첫 대기, 대기열 잠금(`:263`)과 시작 판정, 그리고 `waitCtx` 가 아닌 `ctx` 로 도는 `Run` 이다. `Run` 은 root
  잠금으로 바쁨을 알기(`internal/cirun/cirun.go:323`) 전에 자원 승인 정책을 읽고 영수증을 쓴다(`:148` 부근).
  부하가 있는 러너에서 이 구간이 300ms 가까이 걸린 것으로 본다. `Run` 의 승인 작업이 큰 몫으로 보이나 그것만은
  아니다(추론, 재현하지 않음).
- 고침: 예산 컨텍스트를 `queueBudget`(`internal/cirun/queue.go`)으로 만들고, 시험은 그것을 바꿔 세 번째 시계
  읽기에서 예산을 끝낸다. 시험은 경과 시간이 아니라 그 사건으로 바쁨 뒤의 gate 대기에 닿고, 세 번째 읽기에 닿았는지
  단정한다(`calls >= 3`).

### F10. claim 전의 되돌림이 요청을 상태와 무관하게 `pending` 으로 덮어쓴다 (추론, 도달 미확인)

이 항목의 줄 번호는 `e81e171f` 기준이다.

- `revertPending`(`internal/cirun/request_store_drain.go:153-160`)은 현재 상태를 보지 않고 `pending` 으로
  쓴다. `markRunning` 은 `pending` 이 아닌 요청을 거절한다. 요청을 고른 뒤 claim 이 끝나기 전에 부르는
  되돌림은 두 곳이다. 승인 거절(`internal/cirun/drain_candidate.go:260`)과 claim 실패(`:263-267`)다. 그
  사이 다른 상태로 바뀐 요청이 `pending` 으로 되돌아갈 수 있다. 재확인 거절(`:275`)과 실행 단계의 되돌림
  (`:362-367`, 바쁨·신호·감시)은 이미 이 drain 이 `running` 으로 바꾼 뒤라 해당하지 않는다.
- 도달 여부는 확인하지 않았다. drain 은 잠금 아래에서 돌고, 요청을 취소하는 명령이 아직 없다. 재착지
  실행의 마지막 리뷰에서 범위 밖 후보로 나왔다.

### F11. 구조화 이벤트가 없는 출력의 시험이 잘린 파이프 기록을 받아들이지 않는다 (추론, 관찰 안 됨)

- `TestMetricsRunWithoutJSONMarksTestCoveragePartial`(`tools/internal/cimetrics/run_test.go:229-249`, `1b76c83b`
  기준)은 `/bin/sh -c "printf plain-output"` 을 돌리고 stdout 이 정확히 `plain-output` 이며 기록의 `Reason` 이
  `structured test events unavailable` 이고 `OutputDegraded` 가 거짓이라고 단정한다(`:239`, `:243`).
- F1 의 한도(`run.go:115`, 100ms)는 그대로다. 부하가 있는 러너에서 자식이 끝난 뒤 파이프 복사가 그 안에 끝나지
  않으면 `completedPipeCut` 이 실행을 성공으로 두지만, 기록은 `output_degraded` 이고 `Reason` 은 파이프 차단
  사유이며 출력이 잘릴 수 있다. 그러면 이 시험이 실패한다. F1 의 수정 전에는 같은 경우 실행이 실패로 끝나
  `observedRun` 에서 실패했으므로, 노출 자체는 새로 생긴 것이 아니다.
- 관찰한 실패는 없다. F1 수정의 리뷰에서 범위 밖 후보로 나왔다.

## Reproduction

1. F1: 부하가 있는 러너에서 `tools/internal/cimetrics` 시험을 돌린다. CI run 47545048425 와 47582818198 에서
   관측했고, 로컬에서는 재현하지 않았다.
2. F9: 부하가 있는 러너에서 `internal/cirun` 의 `TestRunQueuedBudgetAfterBusyReturnsNoOtherRun` 을 돌린다.
   CI run 47584820155 에서 관측했고, 로컬에서는 재현하지 않았다.

## Expected vs Actual

- F4 Expected: CI 가 성공하지 않은 커밋으로는 develop 을 갱신할 수 없다.
- F4 Actual: `bb40b661` 은 브랜치 CI 가 성공한 적 없이 develop 에 들어갔고 develop CI run 47538829828 이
  실패했다.
- F1 Expected: 0 으로 끝난 검사는 파이프 복사가 늦어도 성공으로 기록된다.
- F1 Actual: 자식이 종료하고 100ms 안에 파이프 복사가 끝나지 않으면 `exec: WaitDelay expired before I/O
  complete` 가 나서 실패로 기록된다.
- F9 Expected: 시험은 바쁜 root 를 본 뒤 다시 기다리는지를 예산 안의 소요 시간과 무관하게 판정한다.
- F9 Actual: 예산 시작부터 첫 `Run` 이 돌아오기까지 300ms 를 거의 다 쓰면 다시 기다리기 전에 예산이 끝나
  시험이 실패한다.

## 수정 근거

- F2. `b9c3ca3d`는 0.2.0 이하 원문을 보관했다. 본문은 694행, 58,059바이트이고
  이동 전후 원문 SHA-256이 일치한다.
- F5·F6. `e67dfaf9`에서 전체 파일 권한에 의존하는 합류 조건과 재대기 사유를 명시했다.
  `TestQueueJoinRequiresMatchingInputPermissions`는 같은 커밋의 파일을 0600, 0644, 0600으로 바꿔 합류를 비교한다.
- F7. `7990d489`의 `TestDrainWatchdogRecordsCanceledRun`은 실제 단계 시작 후 취소와 디스크 영수증을 비교한다.
  원격 실행 49565774072의 cirun 패키지가 통과했다.
- F10. `02f1e65b`는 실행권 확보 전 두 실패 경로의 상태 덮어쓰기를 제거하고 확보 뒤 되돌림은 유지했다.
- F11. `3bc08185`는 일반 파일로 파이프 지연 의존성을 없앴다. 원격 실행 49566840501의 tools/internal/cimetrics 패키지가 통과했다.

## Completion Criteria

- [x] F1: 완료된 검사의 `exec.ErrWaitDelay` 가 성공을 실패로 바꾸지 않거나, 바꾸는 조건이 문서에 있다 | verify: human — cimetrics 의 WaitDelay 처리와 시험을 확인한다
- [x] F2: `CHANGELOG.md` 가 DECISION-001 의 보관 트리거 아래로 내려가거나, 트리거를 바꾼 결정이 있다 | verify: human — `CHANGELOG.md` 크기와 보관 문서를 확인한다
- [x] F3: TASK-640 리뷰 NIT 3건을 고쳤다 | verify: human — 재착지 실행의 diff 를 확인한다
- [x] F4: develop 갱신이 CI 성공을 요구하고 admin 이 직접 push 에서 건너뛰지 못한다(TASK-641 완료) | verify: human — TASK-641 의 완료 기록을 확인한다
- [x] F5: 같은 커밋의 입력 지문이 git 이 기록하지 않는 파일 모드(umask·다시 쓴 권한)와 무관하거나, 그 의존이 문서에 있다 | verify: human — 지문 계산과 다른 umask·0600 파일의 합류 시험을 확인한다
- [x] F6: `Reason` 필드 주석이 `pending` 으로 돌아온 경로마다의 값과 맞거나, 두 되돌림 경로의 `Reason` 을 고정하는 시험이 있다 | verify: human — `request_store.go` 의 주석과 되돌림 시험을 확인한다
- [x] F7: 감시에 잘린 실제 `Run` 의 영수증이 `canceled` 임을 보는 시험이 있다 | verify: human — drain 감시 시험과 그 실행 기록을 확인한다
- [x] F9: `TestRunQueuedBudgetAfterBusyReturnsNoOtherRun` 의 다시 기다림 판정이 예산 시작부터 첫 `Run` 이 돌아오기까지의 소요 시간에 기대지 않는다 | verify: human — 시험의 시계·예산 구성을 확인한다
- [x] F10: claim 전의 두 되돌림(`e81e171f` 기준, 승인 거절 `drain_candidate.go:260`, claim 실패 `:263-267`)이 `pending` 이 아닌 요청을 덮어쓰지 않거나, 도달할 수 없다는 근거가 문서에 있다. claim 뒤의 되돌림(`:275`, `:362-367`)은 그대로 `running` 요청을 `pending` 으로 되돌린다(단순히 `pending` 일 때만 쓰게 하면 이것이 깨진다) | verify: human — 두 claim 전 경로, claim 뒤 되돌림과 그 시험을 확인한다
- [x] F11: `TestMetricsRunWithoutJSONMarksTestCoveragePartial` 이 파이프 복사의 지연과 무관하게 판정하거나, 그 노출이 문서에 있다 | verify: human — 시험의 단정과 cimetrics 의 파이프 처리를 확인한다
