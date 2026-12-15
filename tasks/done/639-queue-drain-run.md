---
id: TASK-639
title: "ci: drain queued requests in fresh worktrees under host admission"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
delivered-by: 5776db52
quality-review: pass
quality-review-evidence: "card ## Review Attempts 1 (Claude Opus 5.5 subagent, VERDICT: PASS, review-evidence 1348b94c on 5776db52)"
created: 2026-12-05
depends-on: ["637-queue-request-intake.md", "638-queue-window-and-share.md"]
---

## Summary

[TASK-635](635-queued-run-requests.md) 의 3단계다. `dva ci queue drain` 한 번(«drain 한 번»)이 요청을 요청
시각 순으로 꺼내, 요청마다 새 작업 트리(«작업 트리»)에서 host admission 으로 입장하고(«입장») `HeldLease`
로 실행한다(«cirun 변경»). 636 의 flight 잠금과 합류 판정을 같이 쓰는 자리와 잠금 순서(«동기 경로와 같이
쓰는 것» 의 drain 몫)도 이 카드의 것이다. 요청 레코드([TASK-637](637-queue-request-intake.md))와 창 질의·CPU
몫([TASK-638](638-queue-window-and-share.md))이 먼저 들어와야 한다. 본문의 heavy 꺼냄 조건·재확인·`exceeds_window`(TASK-640
«창 경계»)와 결과마다의 요청 상태 표(TASK-640 «결과 대응»)는 TASK-640 이 정하고
구현·검증한다. TASK-639 는 그 자리를 부르는 순서만 정한다. 시도 횟수 안의 `unknown` 처리는 «drain 한 번»
끝의 «`unknown` 과 시도 횟수» 다.

구현·리뷰 capability grade: 둘 다 `strong`.

본문을 읽는 규칙(절 이름 «…», 번호만 쓴 단계, «이 카드» 의 뜻)은 TASK-635 «단계 카드» 에 있다.

### 동기 경로와 같이 쓰는 것

TASK-636 과 나눈 일(TASK-635 의 같은 절) 가운데 이 단계의 것이다.

- **drain 의 자리.** drain 본체는 패키지 `cirun` 의 `internal/cirun/drain.go` 에 둔다. 그래야 636 의
  내보내지 않은 flight 함수(`waitLock`·`releaseLock`·`writeFlight`·`readFlight`·`joinFlight`·
  `resolvedProfileDigest`, `internal/cirun/queue.go:323–473`)와 기록 `flightRecord`(`:66–73`), develop
  에도 있는 `lockPath`(`internal/cirun/locks.go:27`)와 `tryLock`(`internal/cirun/os_unix.go:15`,
  `LOCK_NB`)을 그대로 쓴다. 636 에 flight·잠금 함수를 내보내라고 하지 않는다.
  `internal/cli` 는 명령·플래그·문서만 두고 `cirun` 의 drain 함수를 부른다.
- **잠금 순서.** 동기 `--wait` 는 flight(열쇠 K) → 창 판정(`Gate`) → root 의 queue 잠금(`waitLock(…,
  "queue", root)`) → `Run` 안의 입장(lease) 순서로 잡는다(636 `queue.go:216` → `:236` → `:239`·`:244` →
  `Run`). drain 은 flight(열쇠 K) → 입장(lease, drain 이 스스로 잡아 `HeldLease` 로 `Run` 에 넘긴다)이다.
  root 의 queue 잠금은 같은 root 의 동기 요청끼리 줄 세우는 것이고 drain 의 root 는 요청마다 새 작업 트리라
  잡지 않는다. 역순으로 잡는 경로가 없으므로 둘이 서로를 막아 멈추지 않는다. drain.lock·`requests/lock` 은
  이 순서 밖이다. drain.lock 은 drain 한 번 내내 쥐고 맨 먼저 잡으며, `requests/lock` 은 상태 바꿈 한 번만
  쥐고 그동안 다른 잠금을 잡지 않는다. drain 의 `Gate`(4.3)는 잠금이 아니므로 이 순서에 들지 않는다.
- **flight 잠금과 기록.** drain 은 레코드의 열쇠 K 로 636 의 flight 잠금(`waitLock(…, "flight", K)` 이
  `lockPath` 로 만드는 파일, 636 `internal/cirun/queue.go:216`·`:349–350`)을 잡고 같은 기록
  (`flightRecord{State, Receipt, Profile}`, `:66–73`)을 쓴다.
  잠금 디렉터리는 636 과 같은 `HostRoot()/ci` 아래다(`internal/cirun/cirun_report.go:264–274`).
  - drain 은 잠금을 기다리지 않고 잡는다(같은 파일에 `tryLock` 한 번). 잡지 못하면(동기 leader 가 같은 K 를
    실행 중) 요청을 `pending` 그대로 두고 drain 시도 기록에 `flight_busy` 를 남기고 다음 후보로 간다.
  - 잡았으면 636 `joinFlight`(`queue.go:420–473`)의 판정으로 받을 수 있는 결과인지 본다. 그 판정은 root 를
    비교하지 않는다. 기록이 `done` 이고, 해석된 프로필 digest·profile·subproject·fresh 가 같고, 상태가
    `succeeded`·`failed` 이고, 끝난 시각이 `arrived` 뒤이고, attestation 전후가 같고, 부른 쪽 root 에서 잰
    digest 가 같고, 다시 만든 열쇠의 `Digest()` 가 기다린 열쇠와 같고, 영수증의 `Attestation.Commit` 이 그
    열쇠의 `Head` 와 같아야 한다(`:425–471`, 마지막 조건은 8584d496 이 계약 문서에 적었다). drain 은
    `root` 로 자기 작업 트리를, `arrived` 로 요청 시각을, `wantKey` 로 K 를 넘긴다.
  - 636 의 마지막 재검사는 `requestKey(ctx, root, …)` 로 열쇠를 다시 만들고, 그 꼭대기는
    `KeyLocation(root)` 다(`requestkey.go:124`). drain 의 root 를 넘기면 꼭대기가 drain 트리가 되어,
    요청자 작업 트리 안의 `env_file` 이 꼭대기 밖 절대 경로로 남는다(`:156`). K 에는 요청자 꼭대기 기준
    상대 경로가 들어 있으므로 그런 요청은 한 번도 합류하지 못한다. 그래서 이 카드의 구현은 패키지 `cirun`
    안에서 `joinFlight` 의 `source KeySource` 인자를 열쇠 함수 `rekey func(Attestation) (RequestKey, error)`
    로 바꾼다(내보내지 않는다). `joinFlight` 는 자기가 잰 `now` 를 그 함수에 넘기고, 돌아온 열쇠의
    `Digest()` 를 `wantKey` 와 견준다. 동기 경로는 `requestKey(ctx, root, opts, source, a)` 를 부르는 함수를
    넘기므로 지금과 같다. drain 은 레코드 값(공통 디렉터리·상대 경로·subproject·profile·head·열쇠에 넣은
    설정 경로·fresh)과 실행 직전에 다시 잰 `EnvFileState` 목록으로 `RequestKey` 를 채우는 함수를 넘긴다.
    비동기 요청은 커밋을 돌리므로 `DirtyDigest` 는 비운다. 이 함수는 TASK-637 «요청 레코드» 의 «`env_file`» drain 판정이 쓰는
    것과 같다. 그래서 합류 직전 재검사가 `env_file_drift` 판정과 같은 열쇠 비교가 되고, 열쇠의 fresh 도
    레코드 값을 쓰므로 K 와 같다. 다르면 합류하지 않는다. 636 은 돌아온 열쇠의 `Head` 와 영수증의
    `Attestation.Commit` 이 다르면 받지 않으므로(`queue.go:469`) drain 이 레코드의 head 로 채운 열쇠로
    다른 커밋의 결과를 받지 않는다.
  - 시험: 636 `TestJoinFlightKeysTheRequestAgain`(`internal/cirun/queue_test.go:595`)은 새 인자에 맞춰
    부르는 꼴만 바꾸고 단정은 그대로 둔다(다른 `joinFlight` 시험 `:338`·`:674` 도 같다). 곧 동기 경로는
    기다린 쪽 root 에서 열쇠를 다시 만들고, 입력이 바뀌었으면 합류하지 않는다. drain 시험은 요청자 작업
    트리 안에 `env_file` 을 두고, drain root 를 요청자 root 와 다른 작업 트리로 한다. (1) 내용이 같으면
    합류한다. 나누기 전 코드에서는 이 시험이 실패한다. (2) 내용이 바뀌었으면 합류하지 않는다. (3) 커밋된
    설정 파일이 트리 안 다른 파일을 가리키는 링크여도 (1) 처럼 합류한다.
  - `joinFlight` 가 오류를 돌려주면(flight 기록·영수증 읽기, 입력 재측정, 열쇠 만들기) drain 은 실행하지
    않고 요청을 `pending` 그대로 둔다(시도 횟수 그대로). 작업 트리를 지우고 flight 잠금을 놓은 뒤
    `join_check_error` 로 멈추며 종료 코드는 3 이다. flight 파일을 읽을 수 없거나 영수증을 읽을 수 없거나
    깨졌으면 다음 drain 에서도 같은 오류를 내고, 후보는 요청 시각 순이라 그 요청이 대기열 전체를 막는다.
    그래서 다음 후보로 넘어가지 않고 운영자가 그 기록과 영수증을
    고치게 한다(`docs/ci-resource-recovery.md`). JSON 이 아닌 flight 기록은 `readFlight`(`queue.go:401–411`)가
    빈 기록으로 돌려주므로 실행이다. 재측정의 일시 오류도 이 멈춤이고 다음 drain 에서 풀린다. 값이
    달라졌으면 `env_file_drift` 판정이 가른다.
  - 받을 수 있으면 실행하지 않는다. 요청은 `pass`·`fail`, 이유 `joined`, 영수증 경로는 그 영수증이고, 시도 횟수에 넣지
    않는다.
  - 그 밖이면 기록을 `pending` 으로 쓰고 실행한다. 영수증 상태가 `succeeded`·`failed` 이고 영수증의
    `Attestation.Commit` 이 레코드의 head 와 같으면 `done` 과 영수증 절대 경로·프로필 digest 로 바꾼 뒤
    잠금을 놓는다(636 `queue.go:267–275` 와 같은 꼴과 조건, 이 leader 커밋 검사는 8584d496 이 계약 문서에 적고
    시험 `queue_test.go:641` 로 고정했다). 같지 않으면 `pending` 그대로 놓아 기다리던 쪽이 스스로 실행한다.
    `done` 이면 같은 K 를 기다리던 동기 요청은 이 결과를 받는다.
  - drain 이 K 를 잡은 동안 입장 대기를 하므로, 같은 K 의 동기 요청은 lease 를 쥐지 않고 flight 잠금에서
    기다린다.
- **영수증 경로.** 영수증은 이미 `HostRoot()/ci` 아래다(`internal/cirun/cirun_report.go:264–274`). 그래서
  drain 작업 트리를 지워도 영수증 경로는 남는다.

### drain 한 번

1. 다음 가운데 하나면 아무것도 바꾸지 않고 종료 코드 2 로 끝난다.
   - 환경에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS`·`DVA_FILE`·`DVA_CI_SUPERVISOR`·`DVA_RESOURCE_SUPERVISED`·`DVA_CI_PARENT_RUN`(`config.CIParentRunEnv`,
     `dva ci` 단계 안에서 돈다는 뜻)이 있음.
   - policy 파일이 없거나 잘못됨, `ReadSchedule` 이 거절함, policy 의 `max_heavy` 가 1 보다 작음,
     `CheckPolicy(aging_interval)` 가 거절함(`try_wait` 이 `aging_interval` − 2s 보다 큼).
   - git 의 `cat-file -h` 에 `-Z` 가 없음(TASK-637 «요청 레코드»).
   이 확인 가운데 신호를 받는 것은 git 확인뿐이다. 신호가 그 확인을 끊으면 아무것도 바꾸지 않고 `signaled`
   (종료 코드 4)로 끝나고, 다른 거절은 신호와 겹쳐도 종료 코드 2 다.
   drain 은 supervisor 로 자신을 넘기지 않는다(`internal/cli/ci.go:97` 의 `DVA_CI_SUPERVISOR` 경로에서 뺀다).
   drain 은 경계를 스스로 정하고 꺼낸 실행에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 를 넘기지 않는다.
   `DVA_FILE` 은 설정을 작업 트리 밖에서 읽게 하므로 받지 않는다. 형식이 잘못된 `DVA_DEADLINE` 은 루트가 명령
   전에 종료 코드 1 로 끝낸다(`internal/cli/root.go`). drain 은 `HostRoot()/drain/` 과
   `HostRoot()/drain/worktrees/` 를 0700 으로 만들고, 둘 다 `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고
   소유자·모드가 맞는지 확인한다.
2. `HostRoot()/drain/drain.lock` 에 배타 flock 을 기다리지 않고 잡는다. 못 잡으면 아무것도 바꾸지 않고 상태
   `already_running`, 종료 코드 0 으로 끝난다. launchd 는 한 label 의 실행을 겹치지 않으므로 이것은 수동 호출과의
   경합이다. 잠금은 실행 내내 잡는다.
3. 이전 drain 의 흔적: 남은 `running` 요청은 결과 `drain_lost`(`unknown`, 시도 횟수에 넣음, 표는 TASK-640
   «결과 대응»)로 처리한다. 작업 트리는 요청이
   아니라 경로로 정리한다.
   - `HostRoot()/drain/worktrees/` 바로 아래의 `^[0-9a-f]{16}$` 이름 디렉터리와 `<h>.claim`·`<h>.claim.tmp`
     파일만 본다. 그 밖의 이름은 건드리지 않는다.
   - `<h>.claim.tmp`(쓰기와 rename 사이에 죽어 남은 임시 파일)는 다음 쓰기가 덮으므로 drain 을 막지 않지만,
     쌓이지 않도록 여기서 drain.lock 아래에서 지운다. 판정에는 쓰지 않고 그 짝 경로의 판정은 `<h>.claim`
     으로만 한다.
   - 경로마다 짝 파일 `<h>.claim`(아래 «작업 트리»)을 읽는다. 짝 파일이 없는 경로는 «작업 트리» 의 흔적
     정리대로 그냥 지운다. 짝 파일이 있으면 claim ID 로 정한다. claim ID 는 비었거나 `^[0-9a-f]{32}$`
     (`ClaimDigest` 와 같은 꼴)여야 하고, 아니면 경로 조합에 쓰지 않고 남긴다.
   - 지울 수 있는 경로는 다음이다. claim ID 가 비었다(입장 전에 죽음). `resourceadmission` 의 `Liveness` 가
     `Ended` 다. claim 이 없다(`errors.Is(err, fs.ErrNotExist)`: `Complete` 가 지웠거나 `sweepUnheldClaims`·
     `dva resource recover` 가 보관함으로 옮김, `internal/resourceadmission/liveness.go`).
   - 다만 claim 이 없을 때는 그 claim 의 복구 영수증(`<claim dir>/<claim ID>.recovery-receipt`,
     `releaseClaim`, `internal/resourceadmission/liveness.go`)을 본다. 운영자가 끝났는지 모르는 실행을
     받아들였으면(`RecoverUnknown`, `internal/resourceadmission/recovery.go`) 남은 프로세스가 그 트리에 쓸 수
     있기 때문이다. 이 판정은 `resourceadmission` 에 새로 내보내는 함수로 둔다. 그 함수의 약속:
     - 영수증이 없으면(`fs.ErrNotExist`, 예 `Complete` 는 영수증 없이 claim 을 지운다) 지울 수 있다.
     - `O_NOFOLLOW` 로 열고 현재 사용자 소유의 일반 파일이며 모드가 0400 인지 본다(`releaseClaim` 이 쓴 뒤
       0400 으로 바꾸므로 0600 만 받는 `openPrivateRegular`·`readRecoveryFile` 은 쓰지 않는다). 64 KiB 상한
       안에서 읽는다(claim 은 8192, 증거는 16384 바이트까지라 base64 와 봉투를 더해도 넘지 않는다). 묶음을
       풀어 `schema` 가 `dva-resource-recovery/1` 인지 보고, 그 안의 `evidence_base64` 를 JSON 으로 풀되
       `workload_state` 만 읽고 모르는 필드를 허용한다(`DisallowUnknownFields` 로 `UnknownRecoveryEvidence` 에
       풀면 스윕·`recover` 영수증이 모두 오류가 되어 트리가 묶인다).
     - 증거의 `workload_state` 가 `"unknown"` 이면(`UnknownRecoveryEvidence`) 남긴다. 다른 증거(스윕·`recover`
       의 `RecoveryEvidence`, `workload_ended`)면 지울 수 있다.
     - 그 밖의 읽기·풀기 오류는 남기고, 그 오류를 drain 시도 기록의 이유로 남긴다.
   - 남긴 경로는 운영자가 지운다(`docs/ci-resource-recovery.md` 에 적는다). 지울 수 있는 경로는 «작업 트리» 의
     지우기로 작업 트리를 지우고 짝 파일을 지운다. 짝 파일만 있고 경로가 없어도 같은 지우기로 등록을 지운다.
     그 밖의 경로는 둘 다 남긴다. 곧 `Liveness` 가 `Ended` 가 아닌 claim(`NeedsOperator` 포함,
     `sweepUnheldClaims` 가 quarantine 으로 보는 claim)과 `Liveness` 의 그 밖의 읽기 오류다.
   - `drain_lost` 로 `pending` 에 되돌린 요청은 이 drain 의 후보다. 보존 기간이 지난 끝난 레코드를 지운다. 짝
     파일은 레코드가 아니므로 레코드를 지워도 남는다.
4. 되풀이: 호스트 표본을 읽는다. 스왑이 상한 이상이거나, 지금 창이 `load` 이고 부하가 상한 이상이면 어떤
   후보도 시작할 수 없으므로 `load_high` 로 멈춘다. `focus` 창은 heavy 만 보류하므로 drain 전체를 멈추지
   않는다. `pending` 요청을 요청 시각 순으로 하나씩 후보로 본다. 후보마다 이 순서다.
   0. 그 요청의 작업 트리 경로가 남아 있으면(3 이 남긴 경로나 이 drain 이 지우지 못하고 남긴 경로)
      `pending` 그대로 두고 drain 시도 기록에 이유 `worktree_retained` 를 남기고 다음 후보로 간다.
   - 거르기: 레코드에 남은 class·코어 수·입장 대기·실행 제한(요청 때의 짐작값이나 앞 drain 의 4.2 값, 4.2
     값이 앞선다)으로 4.3 의 조건을 먼저 본다. 맞지 않으면 작업 트리를 만들지 않고 넘긴다. 다만 그 값으로
     heavy 가 `exceeds_window`(TASK-640 «창 경계») 이면 넘기지 않고 4.1 로 간다(넘기면 4.3 판정에 닿지 못해
     `pending` 으로 남는다). 이것은 거르기일 뿐이다. 맞으면 4.1→4.2→4.3 을 다시 한다(head 설정이나
     `ci-budgets.yml` 이 다를 수 있다). 거르기는 4.0 뒤, 4.1 앞에 한다. 그래서 둘 다 걸리면 4.0 의
     `worktree_retained` 만 남는다. 거르기로 넘긴 후보도 4.3 에서 맞지 않은 것과 같은 이유로 drain 시도
     기록을 남긴다(같은 이유가 이어지면 늘리지 않는 규칙도 같다).
   1. 작업 트리를 만든다(아래 «작업 트리»). 공통 디렉터리나 head 에 닿을 수 없거나 만든 트리가
      sparse-checkout 이면 `skipped` 다. 그 밖에 git 이 만들지 못하면 일시 오류일 수 있으므로 `unknown`(이유
      `worktree_add_failed`, 시도 횟수에 넣음)이다. 이 `unknown` 은 `running` 을 거치지 않고 아래 «`unknown` 과 시도 횟수»
      의 규칙(시도 횟수 +1, 상한이면 끝남)을 따르고, 4.4 의 `unknown` 처럼 이 drain 에서 다시 후보로
      보지 않는다. 짝 파일을 쓰지 못하면 `store_error`(5)다. 실패한 `add` 가 남긴 경로와 짝 파일은 다음 후보로
      가기 전에 «작업 트리» 의 지우기로 지운다(claim ID 가 비어 지울 수 있다).
   2. 설정을 읽어 프로필·class·코어 수·입장 대기·실행 제한을 정한다(아래 «cirun 변경» 의 설정 읽기, «입장» 의
      class, TASK-638 «CPU 몫» 의 코어 수 선언). 실패(`admission` 과 OCI·`child_ci`·`host_slot` 단계를 함께
      쓴 프로필 포함), `admission` 블록 없음(`admission_required`), 작업 트리에 없는 입력(아래 «작업 트리»),
      몫보다 큰 작업(`exceeds_queue_share`)은 `skipped` 다. `skipped` 면 다음 후보로 가기 전에 작업 트리와 짝 파일을
      지운다. class·코어 수·입장 대기·실행 제한은 요청과 head 마다
      레코드에 남긴다.
   3. heavy 이고 4.2 의 값으로 `exceeds_window`(TASK-640 «창 경계») 이면 작업 트리와 짝 파일을 지우고
      `skipped`(이유 `exceeds_window`)로 끝내고 다음 후보로 간다. 아니면 지금 시각으로 TASK-640 «창 경계» 의 꺼냄
      조건을 본다. 작업 트리와 설정 읽기에 든 시간은 실행 예산에 넣지 않는다(조건을 이 뒤의 시각으로
      보므로). 맞지 않으면 작업 트리를 지우고 `pending` 으로 두고 다음 후보로 간다. 이유(창 판정의 보류
      까닭이나 `window_boundary`)는 drain 시도 기록에 남는다. 같은 이유가 이어지면 기록을 늘리지 않고
      마지막 줄의 횟수와 시각만 바꾼다. 시도 기록은 요청마다 최근 20 줄까지다.
   4. 맞으면 «동기 경로와 같이 쓰는 것» 의 flight 잠금을 K 로 잡는다. 잡지 못하면 작업 트리를 지우고
      `flight_busy` 로 다음 후보로 간다. 받을 수 있는 `done` 기록이 있으면 작업 트리를 지우고 그 결과를
      받는다(`joined`). 합류 판정이 오류면 작업 트리를 지우고 잠금을 놓고 `join_check_error` 로 멈춘다.
      아니면 꺼내(`running`) 입장·실행하고 결과를 기록한 뒤 flight 기록을 고치고 잠금을 놓고 4 의 처음으로
      간다. 이 drain 의 4.4 실행이 `unknown` 으로 `pending` 에 되돌린 요청은 이 drain 에서 다시 후보로
      보지 않는다(3 의 `drain_lost` 는 후보다). 다음 시도는 다음 drain 이다.

   맞는 후보가 없으면 `idle`(대기 없음)이나 `deferred`(대기는 있으나 맞는 것 없음, `focus` 창의 heavy 포함)로
   멈춘다.
   - 다음이 있었고 멈춘 상태의 종료 코드가 0 이면(`load_high`·`contended`·`idle`·`deferred`·
     `self_quarantined`) 상태는 `worktree_retained` 다. 곧 3 에서 남긴 경로, 이 drain 이 지우지 못하고 남긴
     작업 트리(quarantine 으로 일부러 남긴 트리는 들지 않는다), 4.0 에서 건너뛴 후보다. 멈춘 원래 상태는
     멈춤 문서의 `stop_reason` 에 남는다(운영자가 남은 트리를 봐야 한다). 종료 코드가 0 이 아닌 상태는
     그대로다.
   - 멈춤 문서는 남긴 경로마다 (경로, 이유)를 `retained` 에 싣는다. 살아 있는 레코드가 없는 경로(예
     `drain_lost` 가 `max_attempts` 에 닿음)의 영수증 읽기 오류도 여기서 보인다.
   - 입장 대기 한계·재확인 거절·시도 사이나 재확인의 부하·스왑 초과·`busy` 로 요청을 되돌리면 같은 요청을
     곧바로 다시 꺼내지 않고 멈춘다. 부하·스왑 초과면 `load_high`, 나머지는 `contended` 다. 첫 단계 전 감시
     취소(TASK-640 «창 경계»)도 `contended` 다.
   - 다른 프로세스의 quarantine 으로 막히면 `quarantine_blocked` 로 멈춘다.
   - 합류 판정(`joinFlight`)이 오류를 돌려주면 `join_check_error` 로 멈춘다(4.4).
   - 이 drain 이 방금 자기 실행을 quarantine 했으면 다음 후보를 보지 않고 `self_quarantined` 로 멈춘다. drain
     프로세스가 아직 살아 있어 다음 heavy 입장이 그 claim 에 막히기 때문이다
     (`internal/resourceadmission/liveness.go`). drain 이 끝나면 다음 drain 의 3 이 그 claim 을 다시 판정한다.
5. 출력은 멈춘 상태와 처리 건수, 그리고 `QueueCoreShare()`·`QueuePointShare(policy)`·`runtime.NumCPU()`
   다(MON-007 이 몫을 다시 정할 근거). 종료 코드:
   - 0: `load_high`·`idle`·`deferred`·`contended`·`already_running`·`self_quarantined`.
   - 3: `quarantine_blocked`·`join_check_error`·`worktree_retained`. 운영자 복구가
     필요하다(`docs/ci-resource-recovery.md`). 다만 재측정의 일시 오류로 낸 `join_check_error` 는 다음 drain 에서
     저절로 풀린다(4.4).
   - 4: `signaled`(1 의 git 확인, 6).
   - 2: `config_error`(1, «입장» 의 그 밖의 입장 오류).
   - 5: `store_error`(레코드·짝 파일 저장 오류). 문서를 내기 전의 저장소 오류도 5 다.
   요청의 실행 결과는 종료 코드에 넣지 않는다. 0·1 밖의 코드는 새 타입 종료 오류(`drainExit`)로 낸다. 루트의
   종료 처리(`internal/cli/root.go`)는 지금 `resourceChildExit`(`internal/cli/resource.go`)를 `--json` 실패
   출력(`emitFailureJSONFor`, `"exit_code": 1` 고정) 전에 `os.Exit` 한다. drain 은 0·2·3·4·5 종료에서 멈춤
   문서(상태·처리 건수·`exit_code`)를 표준 출력에 하나 낸다. 그래서 실패 봉투는 나오지 않는다
   (`output.StdoutHasDocument`). `drainExit` 는 그 문서를 낸 뒤 그 코드로 끝난다. 1 은 루트가 명령 전에
   끝내는 오류(형식이 잘못된 `DVA_DEADLINE`, cobra 인자 오류)와 타입 없는 내부 오류뿐이다. 1 일 때는 멈춤
   문서를 내지 않고 루트의 실패 처리(`--json` 이면 실패 봉투)를 따른다.
   - 전역 `--dry-run` 은 잠금만 잡고, 작업 트리를 만들지 않고, 창·부하 판정과 후보 목록을 보인다. 레코드에
     남은 class·입장 대기·실행 제한이 있는 후보는 그 값으로 꺼냄 조건을 보인다. 없는 후보는 작업 트리 없이
     알 수 없으므로 `limit_unknown` 으로 보인다. 레코드 값으로 heavy 가 `exceeds_window`(TASK-640 «창 경계») 인
     후보는 `exceeds_window` 로 보인다. 이것은 레코드 값으로 한 짐작이고 실제 실행은 4.2 의 값으로 정하며
     (4.3), `--dry-run` 은 레코드를 바꾸지 않는다.
   - `--dry-run` 에서 3 의 흔적 판정은 읽기만 한다. 실제 실행이 지울 경로는 지운 것으로 보고, 실제 실행이
     남길 경로만 `retained` 에 싣고, 그 때문에 바뀔 멈춤 상태를 `stop_reason` 과 함께 보인다(실제 실행과 같은
     결과를 보이도록). 상태·lease·작업 트리·flight 기록을 바꾸지 않는다.
6. drain 이 SIGTERM·SIGINT·SIGHUP 을 받으면(`dva ci` 와 같은 집합, `internal/cli/ci.go`) 실행 중 요청을
   취소한다. 첫 단계 전이면 `pending` 으로 되돌리고, 뒤면 `unknown` 이다. «cirun 변경» 의 정리 판정대로 lease
   를 끝내거나 quarantine 하고, quarantine 이 아니면 작업 트리를 지우고, flight 잠금과 drain 잠금을 놓고
   `signaled` 로 끝난다.

**`unknown` 과 시도 횟수.** `unknown` 은 시도 횟수가 `max_attempts` 미만이면 같은 요청 ID 로 `pending` 에
돌아가고, 닿으면 끝난 상태 `unknown` 이다. 결과는 영수증 경로·이유와 함께 레코드에 남고, 영수증의 `request` 와
레코드가 서로를 가리킨다. 결과마다 요청 상태와 시도 횟수에 넣는지를 정한 표는 TASK-640 «결과 대응» 에 있다.

### 입장

drain 이 lease 를 직접 잡는다(`resourceadmission.Acquire` 의 TASK-638 «CPU 몫» 변형, `Pool` 은 `queue`). `cirun` 의 입장
receipt(`admission_observe.go`)를 쓰지 않으므로 drain 의 대기 만료가 MON-007 이 세는 `timed_out` 입장 기록과
섞이지 않는다.

- 꺼내지 않는 프로필: OCI 단계나 `child_ci` 단계가 있는 프로필에 `admission` 을 함께 쓰면 설정을 읽는
  단계(`validateCIProfile`, `internal/config/ci.go`)가 거절하므로 `config_error` 로 `skipped` 다. drain 도
  head 설정을 같은 검사로 읽으니 따로 이유를 두지 않는다. `admission` 이 없으면 `admission_required` 가
  먼저다.
  - 컨테이너는 docker 데몬 안에 살고(`internal/cirun/ociexec/docker.go`), `child_ci` 자식의 단계는 새 프로세스
    그룹에서 돌아(`procgroup.Start`) lease 에 프로세스 증거가 남지 않는다. 그래서 drain 이 죽으면 claim 이
    자동으로 풀리는데 실행은 남는다. 이 프로필을 대기열에 넣으려면 먼저 lease 에 그 증거를 남기는 일이 따로
    필요하다.
  - 이 제외가 닫지 못하는 틈이 있다. 보통 단계가 admission·`host_slot` 없는 `dva ci` 를 부르면 그 자식의
    단계도 새 프로세스 그룹이라 lease 에 남지 않는다. 지금의 프로필 입장도 같은 한계다.
- class 는 프로필 `admission.class` 다(`internal/config/ci.go:61`, `heavy`·`light`). `host_slot` 단계는
  `admission` 과 함께 쓸 수 없어 설정을 읽는 단계에서 `config_error` 로 `skipped` 다(ISSUE-626,
  `internal/config/ci.go` 의 `profile admission and host_slot cannot be combined`). `admission` 이 없으면
  `admission_required` 가 먼저다. 그래서 drain 이 실행하는 프로필에는 `host_slot` 단계가 없다.
- 우선순위는 프로필 선언과 상관없이 `background` 다. 입장 대기 한계는 TASK-640 «창 경계» 의 W 다.
- aging(ADR-0013 5절):
  - 열린 창: 입장 시도는 W 기한의 `Acquire` 한 번이다. W 는 `aging_interval` 을 넘을 수 있고, 그동안 대기
    항목은 aging 으로 우선순위가 오른다. 그 창은 사용자가 유휴 시간으로 정한 시간이므로 받아들인다.
  - 열린 창 밖: 입장 시도 한 번은 `try_wait`(≤ `aging_interval` − 2s) 기한의 `Acquire` 다. 만료되면 대기
    항목이 지워지고 `retry_interval`(벽시계) 뒤 새 항목으로 다시 시도하며, 처음 시도부터 W 가 지나면 요청을
    되돌린다. 그래서 drain 의 대기 항목은 `QueuedAt` 이 `try_wait` 보다 오래되지 않고 `aging_interval` 에
    닿지 않으므로, 오래 기다린 요청이 사람의 대화형 입장을 앞지르지 않는다.
  - 열린 창 밖의 시도마다 먼저 스왑과 창 판정(지금 창이 `load` 면 부하 포함, heavy 면 B)을 본다. 부하·스왑이
    넘으면 요청을 되돌리고 `load_high` 로, 창 판정이 거절하면(예 `focus` 창에 들어선 heavy) 되돌리고
    `contended` 로 멈춘다. 아직 실행을 시작하지 않았으므로 «시작할 때만 본다» 와 맞다.
  - 대기 항목 스키마의 바꿈은 TASK-638 «CPU 몫» 의 `Pool`·`Cores` 뿐이다. 같은 호스트의 옛 dva 바이너리도 같은
    순위를 계산한다(`internal/resourceadmission/admission.go` 의 `score`·aged heavy 예약).
- lease 를 받으면 곧바로 짝 파일에 claim ID 를 채우고(«작업 트리» 의 짝 파일), 그 다음 레코드에 쓴다
  (`requests/lock` 아래, `cirun.Run` 앞). 짝 파일이 먼저인 것은 작업 트리를 지킬 근거가 짝 파일이기 때문이다.
  둘 중 하나라도 쓰지 못하면 lease 를 끝내고(`Complete`) 작업 트리를 지우고 요청을 `pending` 으로 되돌리고
  `store_error`(5)로 끝난다. 요청을 되돌리는 쓰기도 실패하면 다음 drain 의 3 이 `drain_lost` 로 처리한다. 그 뒤
  TASK-640 «창 경계» 의 재확인을 하고, 거절되면 lease 를 끝내고(`Complete`) 요청을 되돌린다.
- `QuarantineBlockedError` 는 운영자가 복구할 때까지 되풀이되는 호스트 상태다. 요청을 시도 횟수 그대로
  되돌리고 drain 을 멈춘다.
- 대기열 상한(`dev/codex/mst/feat/bounded-resource-queue` 가 들어가면 그 `ErrQueueFull`)과 «policy 가 기존
  상태와 다름» 오류(다른 실행이 옛 policy 로 lease 를 잡고 있음)는 경합으로 보고 다음 시도까지 기다린다. 이
  오류는 문자열뿐이었으므로 이름 붙은 오류 `ErrPolicyMismatch`(`internal/resourceadmission/admission.go:21`)
  를 더해 `errors.Is` 로 가린다. 그 밖의 입장 오류(policy 읽기 등)는 요청을 되돌리고 종료 코드 2 로 끝난다.

### cirun 변경

- `cirun.Options`(`internal/cirun/cirun_report.go`)에 필드 셋을 더한다. CLI 로 열지 않는다.
  - `HeldLease`: drain 만 쓴다. drain 이 잡은 `*resourceadmission.Lease` 와 그 class·코어 수, 그리고 입장에 쓴
    policy 다(`Lease` 는 디렉터리·ID·잠금만 들고 있고 `worker_limits` 는 policy 에 있다).
  - `Request`: drain 만 쓴다. 영수증에 남길 요청 정보다.
  - `QueueShare`: 636 의 동기 leader 가 켠다. 프로필 입장이 TASK-638 «CPU 몫» 의 `Pool`·`Cores` 로 입장하고 worker
    총량을 코어 수로 묶는다.
- `HeldLease` 가 있으면 `cirun.Run` 은 프로필 입장을 하지 않고, 프로필 입장 경로가 lease 에 하는 일을 그
  lease 에 한다(`internal/cirun/cirun.go`).
  - 문맥에 `resourceCleanupTracker{lease}` 를 넣어 단계 프로세스 그룹이 lease 에 증거로 남게 한다
    (`internal/cirun/resource_cleanup.go`).
  - TASK-638 «CPU 몫» 의 worker 총량과 `DVA_RESOURCE_WORKER_LIMIT` 를 같은 방식으로 적용한다. `Options.WorkerEnvironment`
    는 drain 도 `dva ci` 처럼 `CARGO_BUILD_JOBS`·`RUST_TEST_THREADS` 가 소유 환경에 있는지로 채운다
    (`internal/cli/ci.go`).
  - 단계 환경에 `DVA_RESOURCE_SUPERVISED=1` 을 넣는다.
  - lease 를 끝내거나 quarantine 하지는 않는다. 대신 정리 확인 여부(`isUncertain`)를 `cirun.Run` 이 돌려주는
    `Report` 의 새 필드 `CleanupUncertain` 으로 돌려준다. drain 은 그 값이 참이면 `Quarantine()`, 거짓이면
    `Complete()` 를 부르고, quarantine 이면 작업 트리를 지우지 않는다.
  - 영수증의 `admission` 에는 결과 `held` 와 claim ID 를 남긴다(정리 미확인이면 `quarantined`).
- `host_slot` 단계: held lease 는 그 슬롯을 대신하지 않는다. 위 «입장» 대로 drain 의 프로필에는 `host_slot`
  단계가 없다. 그런 프로필은 `Run` 의 설정 해석이 먼저 «profile admission and host_slot cannot be combined» 로
  거절하고(`internal/config/ci.go:255`), `admission` 없는 프로필의 `host_slot` 단계는 `Run` 이 `host_slot` 해석
  전에 «held resource lease cannot run host_slot step» 으로 거절한다.
- 단계 안에서 부른 `dva ci`·`dva resource run` 이 admission 이나 `host_slot` 을 쓰면 지금의 바깥 lease 아래와
  같이 거절되어 `fail` 이 된다. 거절 문구는 «nested resource admission is unsupported»
  (`internal/cirun/cirun.go:108`, `dva resource run` 은 `internal/cli/resource.go:63`)와 «nested
  host_slot resource admission is unsupported»(`internal/cirun/host_slot_bridge.go:51`·`:61`)다.
  단계 안의 `dva ci --queue` 는 TASK-637 «입구» 의 2 가 거절한다. 단계 단위 입장과
  양보(`dev/claude/mbp/fix/step-granular-admission`)가
  들어가도 `HeldLease` 실행은 양보·재입장하지 않는다.
- 영수증 `Report` 에 `request` 객체(요청 ID, 요청 root, head, 시도 번호)를 더한다. `MarshalJSON` 과
  `UnmarshalJSON` 의 wire 구조체(`internal/cirun/cirun_report.go`)에 `omitempty` 로 넣는다. 옛 바이너리는
  `json.Unmarshal` 이 모르는 필드를 무시하므로 읽을 수 있다. `cirun.Run` 이 영수증을 쓰기 전에 오류로
  돌아오면(옵션·설정 검증 등) 영수증이 없다. 그때 레코드의 영수증 경로는 비고 이유에 오류가 남는다.
- `Report.Root` 는 지금처럼 실행 root(drain 작업 트리 안의 경로)다. 잠금·`receiptActive`·`parentRun`·reuse
  cache·fingerprint·`RepositoryLocalID` 의 뜻은 그대로다. 요청자는 결과를 요청 레코드의 영수증 경로로 찾는다
  (요청 입구와 `dva ci queue show`·`list --all` 이 보인다). `dva ci history` 의 root 별 이력
  (`history_analysis.go`·`history_summary.go`)에는 요청 root 로 drain 실행이 나오지 않는다. 이것은 이 카드의
  범위 밖이다.
- 설정 읽기: drain 은 `dva ci` 와 같은 순서로 읽는다(`internal/cli/ci.go`: `loadConfig(config.ForCI())`,
  `ciSubprojectDeclared(c, "", subproject)` 로 요청의 subproject 확인, `ResolveCIProfile`,
  `newOwnedConfigEnvironment`, `envIncompleteError`).
  - subproject 는 `Options.Subproject`, fresh 는 `Options.Fresh`(요청의 fresh 또는 프로필의 `fresh`)로
    넘긴다. 요청에는 `--project` 가 없으므로 자식 설정을 읽는 `ciOwner` 는 쓰지 않는다. 시작 디렉터리는
    `<작업 트리>/<상대 경로>` 이다.
  - `loadConfig` 는 처음 읽은 설정을 패키지 전역 `cfg` 에 두고 다음 호출에 그대로 돌려준다
    (`internal/cli/root.go`). 그래서 drain 은 전역을 쓰지 않고, 후보마다 TASK-637 «요청 레코드» 의 `config.Load(…,
    config.FromFile(config.DiscoverFile(…)))` 를 새로 부르는 함수를 쓴다. drain 프로세스의 현재 디렉터리는
    바꾸지 않는다. `DiscoverFile` 은 위로 `/` 까지 올라간다. drain 은 `DVA_FILE` 도 받지 않는다(«drain 한
    번» 1).
  - `EvalSymlinks(c.FilePath())` 나 덮어쓰기·`modules:` 파일을 푼 경로가 `EvalSymlinks(<작업 트리>)` 안이
    아니면 `skipped`(이유 `config_outside_head`)다.
  - `DiscoverFile` 이 돌려준 경로가 `filepath.Join(EvalSymlinks(<작업 트리>), <레코드의 설정 파일 경로>)` 와
    다르면 `skipped`(이유 `config_drift`)다. 두 쪽 모두 앞부분만 링크를 푼 경로이고 파일 이름은 글자 그대로다
    (`findConfig` 는 `filepath.Abs` 만, `ConfigFileInDir` 는 `filepath.Join` 만 한다,
    `internal/config/load.go`·`config.go`). 그래서 `HostRoot()` 가 링크 아래여도, 커밋된 `svc/dva.yml` 이 트리
    안 다른 파일을 가리키는 링크여도 같다.
  - drain 은 `EvalSymlinks(<작업 트리>)` 를 꼭대기로도, 시작 디렉터리의 앞부분으로도 쓴다(`HomeDir` 가 링크
    아래여도 `filepath.Rel` 이 꼭대기 안 경로를 밖으로 보지 않게). 디렉터리가 아니라 파일을 푸는 것은 head
    에 커밋된 `dva.yml` 이 밖을 가리키는 심볼릭 링크일 수 있어서다. 작업 트리 조상의 `dva.yml` 이 실행
    root·프로필이 되지 않게 하기 위해서다.
  - 사용자 수준 설정과 `ci-budgets.yml`(`internal/config/ci_budget.go`)은 drain 프로세스의 환경에서 읽는다.
    요청자의 환경은 복사하지 않는다(비밀이 섞일 수 있다). 그래서 devenv 의 launchd 설정은 `HOME`·`PATH`·
    `XDG_CONFIG_HOME` 을 사용자 로그인 세션과 같게 준다(devenv TASK-215). drain 은 그 세 값을 drain 시도
    기록에 남긴다.

### 작업 트리

- 경로는 `HostRoot()/drain/worktrees/<sha256(공통 디렉터리) 앞 16자>` 다. 요청 root 로 정하지 않는다. 열쇠가
  root 를 담지 않아 합쳐진 요청의 root 는 처음 요청자의 것일 뿐이기 때문이다.
  - 같은 저장소의 요청은 같은 경로를 쓰고 실행 root 는 그 아래 상대 경로다. 그래서 실행 root 별 reuse
    cache(`internal/cirun/ci_reuse.go` 의 `sha256(root)` 디렉터리)가 저장소·상대 경로마다 하나로 남고 어느
    작업 트리가 요청했든 다시 맞는다. 다만 `outputs` 를 선언한 단계는 출력 상태를 확인하므로(`loadReuse`)
    작업 트리를 지운 뒤에는 다시 맞지 않는다.
  - 그 대신 남긴 경로 하나(«drain 한 번» 3)는 그 저장소의 모든 요청(작업 트리·상대 경로·프로필과 상관없이)을
    4.0 에서 `worktree_retained` 로 묶는다. 남긴 경로는 운영자가 지울 때까지 그 저장소의 실행을 막는다.
  - drain 은 한 번에 하나라 경로가 겹쳐 쓰이지 않는다.
- 만들기: 먼저 짝 파일(아래)을 claim ID 없이 쓴다. 그 뒤 `git -c core.hooksPath=/dev/null --git-dir=<공통
  디렉터리> worktree add --force --force --detach <경로> <head>` 를 부른다. 공통 디렉터리는 요청 때 남긴
  것이고, 환경은 `GIT_*` 를 뺀 것이며, 요청자 저장소의 `post-checkout` 훅을 돌리지 않는다.
  - 이 경로는 drain 만 쓰므로 `--force` 두 번으로 죽은 drain 이 남긴 같은 경로의 등록(없어졌거나 잠긴 것)을
    덮는다(`git help worktree` 의 `--force`). 그래서 남은 등록이 다음 요청을 `skipped` 로 만들지 않는다.
  - 요청자의 작업 트리가 이미 회수되어도 공통 디렉터리가 있으면 만든다. 공통 디렉터리나 head 에 닿을 수
    없으면 `skipped`, 그 밖의 실패는 `unknown`(이유 `worktree_add_failed`)이다(«drain 한 번» 4.1).
- 새 작업 트리는 공통 디렉터리의 설정을 읽고, `worktree add` 가 주 작업 트리의 `info/sparse-checkout`·
  `config.worktree` 를 옮겨 올 수 있다. 그래서 만든 뒤 작업 트리에서 `config --type=bool core.sparseCheckout` 이
  참이면 작업 트리를 지우고 `skipped`(이유 `sparse_checkout`)다. head 의 파일이 빠진 트리라 단계가 `fail` 로
  고정될 수 있기 때문이다.
- partial clone 의 빠진 객체나 LFS 내용은 checkout 이 내려받는다. launchd 환경에서 내려받지 못해 `add` 가
  실패하면 위의 `worktree_add_failed` 이고 `max_attempts` 안에서만 다시 본다. LFS 포인터 파일이 내용 대신
  남아 단계가 잘못 실패하지 않도록 `add` 에 다음을 준다.
  - `-c filter.lfs.required=true`: smudge 를 하지 못하면 checkout 이 실패한다.
  - `-c filter.lfs.smudge="git-lfs smudge -- %f"`·`-c filter.lfs.process="git-lfs filter-process"`:
    설정의 `--skip-smudge` 를 덮는다.
  `GIT_LFS_SKIP_SMUDGE` 는 `GIT_*` 를 뺀 환경이라 들어오지 않는다. LFS 를 쓰지 않는 저장소에는 영향이 없다.
- 작업 트리에 없는 입력: 새 작업 트리에는 git 이 무시하는 파일과 서브모듈 내용이 없다. 그런 입력이 필요한
  요청은 단계가 실패해 `fail` 로 고정되지 않도록 꺼내기 전에 `skipped` 로 가린다.
  - head 에 `.gitmodules` 가 있으면 이유 `submodules` 다. 서브모듈을 쓰는 단계를 가리지 못하므로
    `.gitmodules` 가 있는 head 를 모두 건너뛰는 것은 의도다.
  - `env_file` 은 drain 작업 트리에 없다(흔히 gitignore 되어 head 에 없다). 그래서 drain 은 레코드의 요청자
    위치에서 다시 재고 읽는다. 다시 잰 (L, `EnvFileState`) 목록이 레코드와 다르면 이유 `env_file_drift` 다
    (TASK-637 «요청 레코드» 의 «`env_file`»). 요청 때 있던 필수 파일이 없어지면 있음이 바뀐 것이라 역시 `env_file_drift` 다.
  - head 에 없는 꼭대기 안 설정 입력은 요청이 이미 `ignored_input` 으로 돌려보냈다.
  - 단계가 읽는 그 밖의 무시된 파일은 가리지 못한다. 그런 단계의 실패는 `fail` 이고, 요청자는 `--rerun` 이
    아니라 무시된 입력을 없애는 것으로 고친다.
- 짝 파일: `worktree add` 앞에 `HostRoot()/drain/worktrees/<h>.claim`(claim ID, 공통 디렉터리, 요청 ID, 0600)을
  claim ID 없이 쓰고, lease 를 받으면 `cirun.Run` 앞에 claim ID 를 채워 rename 으로 바꾼다.
  - 임시 파일 `<h>.claim.tmp` 는 `O_CREAT|O_TRUNC|O_NOFOLLOW`(`O_EXCL` 아님)로 연다. 쓰기와 rename 사이에 죽어
    남은 임시 파일이 다음 쓰기를 막지 않게 한다. rename 이 일어나지 않았으므로 `<h>.claim`(이나 그 없음)이
    정본이다.
  - 쓰지 못하면 짝 파일이 없는 작업 트리를 만들지 않는다. lease 를 받은 뒤 채우지 못하면 lease 를
    끝내고(`Complete`) 작업 트리를 지우고 요청을 `pending` 으로 되돌리고 종료 코드 5 로 끝난다.
  - 정리를 확인하고 작업 트리를 지운 뒤에만 짝 파일을 지운다. 레코드는 지금 시도만 담고 보존 기간에
    지워지므로, 남긴 작업 트리를 지킬 근거는 레코드가 아니라 이 파일이다.
- 지우기: 실행이 끝나 `cirun.Run` 이 돌아오고 lease 를 놓은 뒤 `git --git-dir=<공통 디렉터리> worktree remove
  --force --force <경로>` 로 지운다(잠긴 등록도 지운다).
  - 경로가 이미 없으면 git 이 거절할 수 있으므로 그때는 등록을 남기고 다음 만들기의 `--force --force` 가 덮게
    한다.
  - 공통 디렉터리가 사라졌거나, 경로가 있는데 git 이 지우지 못하면(`git worktree add` 중에 죽어 `<경로>/.git`
    이 없거나 잘린 반쯤 만든 트리는 `remove` 의 검사에 걸린다) 지울 수 있는 경로만 직접 지운다. 지울 수 있는
    경로는 «drain 한 번» 3 과 같다(claim ID 가 비었거나, `Liveness` 가 `Ended` 이거나, claim 이 없음). 이
    drain 이 방금 `Complete` 로 놓은 lease 의 claim 도 없는 claim 이다.
  - 직접 지우기는 `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고 `HostRoot()/drain/worktrees/` 바로 아래인지
    확인한 뒤, 그 아래 디렉터리에 소유자 쓰기 권한을 더하고(심볼릭 링크는 따르지 않는다, 읽기 전용 Go 모듈
    캐시 같은 0555 디렉터리) `os.RemoveAll` 로 지운다. 등록은 다음 만들기의 `--force --force` 가 덮게 둔다.
    지웠으면 그 뒤 짝 파일을 지운다.
  - 그래도 지우지 못하면 경로와 짝 파일을 모두 남긴다. 그 저장소(공통 디렉터리)의 요청은 4.0 에서
    `worktree_retained` 로 보인다. `add` 는 비지 않은 경로를 어느 옵션으로도 덮지 않으므로 이 지우기가 없으면
    그 저장소의 요청이 4.0 에 영영 걸린다. 전역 `git worktree prune` 은 부르지 않는다.
- 이전 drain 의 흔적 정리는 `HostRoot()/drain/worktrees/` 아래 경로만 다룬다. 남길지는 짝 파일의 claim ID
  로 정한다(«drain 한 번» 3). quarantine 이거나 운영자가 필요하면(죽은 drain 의 프로세스 그룹이 남았을 수 있다,
  `sweepUnheldClaims`) 지우지 않고 남긴다. 그 경로를 쓰는 저장소의 요청은 꺼내지 않고 건너뛴다(«drain 한 번»
  4.0, `pending` 그대로). quarantine 이 복구된 뒤의 drain 이 지운다. 짝 파일을 `worktree add` 앞에 쓰므로
  짝 파일이 없는 경로는 git 에 등록되지 않았고 띄운 프로세스도 없다. 그 경로는 git 없이 지우기의 직접 지우기
  (`Lstat` 확인 포함)로 지운다.

## Completion Criteria

- [x] drain 의 CLI·종료 코드가 문서에 적힌다 | verify: `rg -q -F 'dva ci queue drain' docs/ci-resource-admission.md` (observed 2026-12-06)
- [x] 둘째 기다림 명령이 없다(요청 ID 로 기다리는 하위 명령을 두지 않음) | verify: human — `dva ci queue --help` 의 하위 명령이 `list`·`show`·`window`·`drain` 뿐이고 `dva resource --help` 에 `wait` 가 없음을 확인한다
- [x] 같은 열쇠의 살아 있는 요청과 끝난 결과는 새 요청을 만들지 않고, `--rerun` 은 열쇠마다 1회뿐이며, 같은 저장소의 다른 작업 트리에서 같은 커밋·상대 경로·프로필을 요청하면 같은 요청 ID 를 받고 실행은 한 번이고, `--fresh` 요청은 fresh 가 아닌 요청과 다른 열쇠이고, 대문자 head 는 소문자 head 와 같은 열쇠이고, `${VAR}` 나 꼭대기 밖 파일로 `env_file` 목록이 다르거나 같은 위치의 `env_file` 내용(무시된 `.env` 포함)이 다르면 다른 열쇠이며, 열쇠의 fresh 는 `--fresh` 또는 프로필 `fresh` 이고, 열쇠는 636 `RequestKey{…}`·`KeyLocation`·`Digest()` 로 만들어(이 카드에 따로 계산·새 열쇠 함수가 없음) 깨끗한 작업 트리에서 v2 배열의 sha256 과 같다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [x] drain 은 같은 K 를 동기 leader 가 잡고 있으면 `flight_busy` 로 넘기고, 636 의 받는 판정에 자기 작업 트리와 요청 시각(`arrived`), 그리고 레코드 값과 다시 잰 `env_file` 목록으로 만든 열쇠를 넘겨(패키지 안에서 재검사의 열쇠 함수를 부른 쪽이 주게 나눔) 받을 수 있는 `done` 기록이면 실행하지 않고 `joined` 로 받고(`joinFlight` 의 `source` 를 열쇠 함수로 바꾸고, 레코드의 열쇠 설정 경로로 열쇠를 만들며, 636 `TestJoinFlightKeysTheRequestAgain` 의 단정을 지키고, 요청자 트리 안 `env_file` 과 다른 drain root 로 합류·비합류·설정 링크 시험을 더함) 판정이 오류면 작업 트리를 지우고 잠금을 놓고 `join_check_error`(종료 3)로 drain 을 멈추며, 자기 실행 뒤 `done` 과 영수증 절대 경로를 써 같은 K 의 동기 요청이 그 결과를 받는다, drain 본체는 패키지 `cirun` 의 `internal/cirun/drain.go` 에서 636 의 내보내지 않은 flight 함수와 `tryLock` 을 쓰며(636 에 flight·잠금 함수 내보내기를 요구하지 않음), 잠금은 flight → 창 판정 → root 의 queue 잠금 → `Run` 의 입장 순서로만 잡는다 | verify: human — 코드 검토와 비동기·동기 합침 시험의 결과를 확인한다
- [x] drain 은 환경 변수(`DVA_FILE`·`DVA_CI_SUPERVISOR`·`DVA_RESOURCE_SUPERVISED`·`DVA_CI_PARENT_RUN` 포함)·policy·schedule 오류나 `max_heavy` < 1 이면 아무것도 바꾸지 않고, 두 번째 drain 은 `already_running` 이며, 멈춤 상태(`self_quarantined` 포함)와 종료 코드가 위와 같고, 멈춤 문서의 `exit_code` 가 종료 코드와 같고, 요청 입구도 1·2·5, `list`·`show` 도 2·5 를 타입 종료로 내며, `--dry-run` 은 상태·lease·작업 트리·flight 기록을 바꾸지 않는다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [x] 대기열 lease(drain, `QueueShare` 동기 leader, `dva resource run --queue-share`)는 `running` 인 대기열 lease 의 코어 수 합 + 자기 코어 수 ≤ ⌊논리 CPU / 2⌋(최소 1)이고 class 무게 합 + 자기 class 무게 ≤ ⌊`capacity` / 2⌋ 일 때만 입장하고, 기존 `capacity`·`max_running`·`max_heavy` 판정도 그대로 받으며, 몫에 막혀 기다리는 항목은 뒤의 항목을 막지 않고, 사람의 light 입장은 점수 몫 때문에 막히지 않으며(heavy 자리는 `max_heavy` 1 이라 보장하지 않음), 코어 수는 `admission.cores`·`--cpu` 이거나 없으면 light 1·heavy 코어 몫 전체이며, `--cpu` 는 `--queue-share` 없이 거절되고, 어느 몫보다 큰 작업은 `exceeds_queue_share` 이며, 대기열 lease 의 worker 총량은 코어 수를 넘지 않고, 옛 dva 가 새 대기 항목을 읽는다 | verify: human — 입장 시험의 결과를 확인한다
- [x] `HeldLease` 실행은 프로필 입장을 하지 않고 `host_slot` 단계를 거절하며, 영수증에 `request` 와 `held` 입장을 남긴다 | verify: human — drain 실행 영수증 1건과 시험 결과를 확인한다
- [x] `HeldLease` 실행의 단계 프로세스 그룹이 lease 에 증거로 남고 worker 총량이 적용되며, 정리 미확인이면 drain 이 lease 를 quarantine 하고 작업 트리를 남긴다(신호로 멈출 때도) | verify: human — 정리 미확인 시험과 lease 상태를 확인한다
- [x] head 설정에 `admission` 블록이 없으면 `admission_required`, `admission` 과 OCI·`child_ci`·`host_slot` 단계를 함께 쓴 프로필은 `config_error` 로 `skipped` 다 | verify: human — 프로필 분류 시험의 결과를 확인한다
- [x] claim ID 가 실행 전에 레코드와 짝 파일에 남고, 이전 drain 의 흔적 정리가 짝 파일의 claim 상태에 따라 작업 트리를 지우거나 남기며, 남긴 경로의 요청은 `pending` 그대로다(레코드가 지워진 뒤에도) | verify: human — 충돌 복구 시험의 결과를 확인한다
- [x] 죽은 drain 이 남긴 작업 트리 등록과 반쯤 만든 트리(짝 파일 쓰기 뒤, `worktree add` 중·뒤), git 이 지우지 못하는 트리(claim 이 비었거나 `Ended` 이거나 놓여 없는 것, 읽기 전용 디렉터리 포함)가 다음 요청을 `skipped` 로 만들거나 `pending` 에 묶지 않고, 남긴 경로의 요청은 `worktree_retained` 를 기록하고 drain 은 `worktree_retained`(3)로 멈추며, `workload_state` `unknown` 으로 복구된 claim 의 트리와 영수증을 읽지 못한 트리는 지우지 않되 스윕이 놓은 claim(기계 증거 영수증)·운영자 `recover`(`RecoveryEvidence`) 영수증이나 영수증 없는 claim 의 트리는 지우고, 영수증의 `schema` 가 다르거나 64 KiB 를 넘으면 남기고, `--dry-run` 은 실제 실행이 남길 경로만 `retained` 에, 그에 따른 `stop_reason` 을 읽기만 해서 보이고, 남은 `<h>.claim.tmp` 가 다음 짝 파일 쓰기를 막지 않고, 3 에서 남기거나 이 drain 이 지우지 못하고 남기거나 4.0 에서 건너뛴 뒤 0 으로 멈출 상태는 `worktree_retained` 와 `stop_reason`·`retained` 가 되되 이 drain 의 quarantine 으로 일부러 남긴 트리만 있으면 `self_quarantined` 그대로이며, 꼴이 틀린 claim ID 와 이름이 다른 항목은 지우지 않고 남은 `<h>.claim.tmp` 는 지우며, 실패한 `add`·`skipped` 의 트리는 다음 후보 전에 지워지고, `list` 는 요청마다 마지막 시도 이유를 보이고, `docs/ci-resource-recovery.md` 가 남긴 트리를 지우는 운영자 절차를 적으며, `worktree add` 의 일시 실패는 시도 횟수 안의 `unknown` 이다 | verify: human — 충돌 복구 시험의 결과를 확인한다
- [x] drain 작업 트리 경로는 공통 디렉터리로 정해지고, sparse-checkout 이 켜진 작업 트리는 `sparse_checkout` 으로 `skipped` 이며, LFS 내용을 받지 못한 `add` 는 `worktree_add_failed` 다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [x] 요청 root 가 head 의 디렉터리가 아니거나 요청이 찾은 설정 파일이 head 에 없으면 `ignored_input` 이고, drain 이 찾은 설정 파일이 레코드의 글자 경로와 다르면(조상의 `dva.yml`) `config_drift` 로 `skipped` 이되 링크 아래의 `HostRoot()` 와 커밋된 설정 링크는 `config_drift` 가 아니며, 요청자 작업 트리에 없는 필수 env 파일은 요청이 `env_incomplete`(2)로 거절하고(내용의 올바름은 보지 않는다), 한 입력이 여러 규칙에 걸리면 정한 순서를 따르며, `cat-file -Z` 답의 `blob` 만 있음이고 `tree`·`commit`·`submodule` 은 없음이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [x] 요청과 drain 은 저장소 밖(`/` 포함)에서도 `git cat-file -h` 로 `-Z` 를 시험하고, 없으면 요청은 플래그 모양·환경 검사 뒤 설정 찾기·root·head 검증 전에 2(`config_error`), drain 은 아무것도 바꾸지 않고 2 로 끝난다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [x] 보존 기간이 지난 끝난 레코드는 drain 이 지운다 | verify: human — 단위 시험의 실행 기록을 확인한다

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
- 2026-12-06 종결 확인(develop `de4acf81`): 명령 기준 1개를 다시 실행해
  통과했다.
- 둘째 기다림 명령 기준: 설치본(`5776db52`)의 `dva ci queue --help` 하위 명령이
  `drain`·`list`·`show`·`window` 뿐이고 `dva resource --help` 에 `wait` 가 없음을
  2026-12-06 확인했다.
- 사용자가 2026-12-06 위 CI 기록을 `verify: human` 기준의 시험 기록으로 수용했다
  (TASK-639 의 `HeldLease` 영수증 기준과 정리 미확인 quarantine 기준 포함). 그래서 그
  기준들을 체크했다.
- 다음 전환: done.
