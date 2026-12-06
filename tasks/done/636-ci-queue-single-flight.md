---
id: TASK-636
title: "ci: let dva ci wait its turn and share identical runs (--queue)"
type: feature
priority: P1
effort: M
exec-tier: strong
status: done
delivered-by: e59036e4
quality-review: pass
quality-review-evidence: "card ## Review Attempts 1 (Grok 4.7 separate session, VERDICT: PASS, v3 independent-ai-review on e59036e4)"
created: 2026-12-04
---

## Summary

사용자는 2026-12-04 대화에서 두 가지를 정했다. 세션의 에이전트가 테스트를 dva를 통해 대기열로 직접
실행할 수 있어야 하고, 같은 `dva ci` 요청이 여러 세션(예: 5개)에서 겹치면 한 번만 실행해 모든 요청이
결과를 받아야 한다.

지금 `dva ci`는 root 락이 잡혀 있으면 기다리지 않고 `busy`로 끝난다(`docs/53-ci-profiles.md`, «숨은 큐나
자동 재시도는 없다»). 그래서 여러 세션이 같은 검사를 부르면 하나만 돌고 나머지는 실패하거나, 각자 다시
시도해 같은 검사를 여러 번 돈다.

TASK-635(요청 기록과 host 창 drain)와의 구분: 635는 에이전트가 요청만 남기고 기다리지 않으며 drain이
나중에 돌린다. 이 카드는 호출한 세션이 그 자리에서 결과를 기다려 받는 동기 경로다. 둘 다 같은 host
admission 정책의 heavy 슬롯으로 입장한다.

### 변경

1차 구현(이 브랜치의 첫 커밋)은 `--queue <wait>`와 root별 flight 키였다. Grok 리뷰(BLOCKING 1, NIT 7)와
devenv ADR-0013(동기 대기 = `--queue --wait`, 실행 창 공유, worktree 공유 키) 합의에 따라 아래로 바꿨다.

- 플래그: `--queue`(bool) `--wait <duration>` `--schedule <path>`(`internal/cli/ci.go`). `--wait` 없는
  `--queue`는 비동기 대기열(TASK-635)을 가리키며 거부한다. `--wait`·`--schedule`은 `--queue` 없이 거부한다.
- 실행 창: `internal/cirun/schedule.go`의 `ReadSchedule`·`Schedule.Gate`·`EffectiveLimit`·`CheckPolicy`.
  TASK-635 drain과 같은 판정을 쓴다. 호스트 부하는 `hostload_{darwin,linux,other}.go`. 파일 검사는
  `resourceadmission.ReadHostFile`로 자원 정책과 공유한다.
- 요청 키 v2: `internal/cirun/requestkey.go`. Git common dir·worktree 상대 경로·subproject·프로필·HEAD·
  config 상대 경로·env_file(위치, 존재, 내용 sha256)·fresh, dirty면 입력 digest. root 절대 경로가 없어
  worktree 사이에 공유한다. 출력 `queue.key`.
- `RunQueued(ctx, opts, QueueRequest)`: `DVA_DEADLINE`을 먼저 묶는다(BLOCKING 수정). 키를 만든 뒤 대기 예산을
  잰다. flight 락 → 실행 창 → root queue 락 → 실행 창 재판정 → `Run`. 기록은 JSON(`state`, receipt 절대
  경로, 해석된 프로필 digest). 합류는 receipt가 도착 뒤에 끝났을 때만 한다.
- 예산 초과는 실행 없이 `ErrQueueWait`(실행 창 이유 포함), 상위 기한이 먼저면 그 기한 오류.
- 2차 Grok 리뷰(실행 창·worktree 공유 재작업 커밋 대상, PASS, NIT 5) 반영: 합류 직전에 키를 다시 만들어 비교(`.env`·HEAD 변경 시
  직접 실행), 텍스트 출력에 `key`, busy로 예산이 끝나면 남의 run ID를 내지 않음, `skipped`·`stale`
  비공유를 문서화, 반복 시각·창 보류 중 기한·재키 시험 추가.
- 3차 Grok 리뷰(rebase 뒤 head 대상, FAIL, BLOCKING 1) 반영: 거부 기준이 진행 중인 비-focus 구간을
  버리고 7일 고정 범위만 봐서, 일광 절약 해제 밤처럼 Gate가 시작시킬 heavy 요청을 거부했다.
  `LongestNonFocusSpan(from)`을 `LongestHeavyRoom(from, until)`로 바꿔 진행 중인 구간을 지금부터 세고
  범위를 max(대기, 7일)로 넓혔다. 분 단위로 Gate 판정과 비교하는 시험(일광 절약 해제·시작, 자정을
  넘는 focus)을 더했다. 재키 읽기 오류는 지금처럼 오류로 끝낸다(TASK-635가 `joinFlight`를 나눌 때 정한다).
  TASK-635 리뷰가 찾은 틈도 막았다: 지문은 root 하위 트리만 재므로, 하위 디렉터리 root에서 leader의
  HEAD가 기다리는 사이 옮겨가면 다른 커밋의 결과가 같은 키로 공유될 수 있었다. 합류는 receipt의
  `Commit`이 키의 `Head`와 같을 때만 하고, leader도 그때만 결과를 공유 기록에 남긴다.
- 4차 Grok 리뷰(FAIL, BLOCKING 1) 반영: 계약 2단계와 합류 조건이 leader·합류 쪽 커밋 검사를 적지
  않았다. 문서에 두 조건을 적고, HEAD가 옮겨간 leader가 기록을 `pending`으로 두는지 보는 시험을
  더했다(leader 조건을 지우면 실패함을 확인). 시작 행은 달력 조건만 통과한다는 뜻으로 고쳤다.
- 5차 Grok 리뷰(FAIL, BLOCKING 1) 반영: 대기열 밖 실행에 root가 막힌(busy) 뒤 다음 대기에서 예산이
  끝나면 그 busy 보고를 그대로 돌려줬다. 재시도로 넘어갈 때 보고를 비우고, 이를 재현하는 시험을
  더했다(수정 전 실패 확인). 새 시험의 빈 커밋에 작성자를 지정했다.
- TASK-635와 합의한 공개 API: `KeyLocation`, `Schedule.ModeAt`, `Schedule.NextFocusStart`(7일
  앞까지), `Schedule.LongestHeavyRoom(from, until)`. heavy 프로필은 max(`--wait`, 7일) 안 어느
  시작 시각에서도 다음 focus 전까지 유효 한도가 안 들어가면 기다리지 않고 거부한다. drain은 같은 패키지(`internal/cirun/drain.go`)에 두어 락 함수는 공개하지
  않는다.
- 문서: `docs/ci-queue.md`, `docs/53-ci-profiles.md` busy 문단, CHANGELOG.

### 시나리오 대응

| 상황 | 결과 |
|------|------|
| 같은 root·입력·프로필 요청 5개 | 실행 1회, 다섯 요청이 같은 run ID·결과 |
| 같은 HEAD의 다른 worktree, 같은 내용·권한 | 실행 1회, 같은 결과 |
| 다른 worktree, `.env` 내용 다름 | 키가 달라 각각 실행 |
| 같은 root, 입력 변경 | 키가 달라 차례로 각각 실행 |
| focus 창의 heavy 요청 | 보류, 예산이 먼저 끝나면 실행 없이 종료 |
| leader가 죽거나 timeout·취소 | 기다리던 요청이 직접 실행 |
| 기다리는 사이 `.env` 변경 | 합류하지 않고 직접 실행 |
| heavy 유효 한도가 max(대기, 7일) 안 어느 시작 시각에서도 다음 focus 전까지 안 들어감 | 바로 거부 |
| 뉴욕 일광 절약 해제 전날 16:30, 유효 한도 17h15m heavy | 남은 17h30m 안이라 거부하지 않음(부하 조건 충족 시 시작) |

### 후속(이 카드 범위 밖)

- devenv: ADR-0013(실행 창·대기열 규칙)과 가드 변경. 가드가 에이전트에게 어떤 대기열 경로를 허용할지는
  사용자가 정한다.
- TASK-635: 예산이 끝난 요청을 비동기 대기열로 넘기고 요청 ID를 주는 일.
- ce-agent-kit: 절차와 gate 증거 안내를 갱신한다.

### 검증 계획

- 구현 세션: `make build`, `make lint`, `make doc-check`, `go vet ./internal/cirun/ ./internal/cli/`.
- 시험: `go test ./internal/cirun/ -run 'RunQueued|JoinFlight'`와 `go test ./internal/cli/`. 이 작업 한정으로
  사용자가 실행을 허가했다(2026-12-04, devenv ADR-0011 §4 사용자 직접 지시 예외).
- 실행 결과(2026-12-04): 위 두 명령 통과, `-race` 통과. 부하 30–41(20코어)에서 `./internal/cirun/`
  전체 실행이 벽시계 시험(HostBridge·HostSlot·reuse probe timeout)에서 간헐 실패했다. 각각 단독
  실행은 통과하고 `-skip 'RunQueued|JoinFlight'`에서도 같은 실패가 나므로 이 변경 전부터 있던 것이다.
- 리뷰: 독립 리뷰는 Grok 4.7 다른 세션(사용자 호출 승인 2026-12-04).

## Completion Criteria

- [x] `--queue`·`--wait`·`--schedule` 플래그가 있다 | verify: `/usr/bin/grep -q 'DurationVar(&ciWait, "wait"' internal/cli/ci.go` (observed 2026-12-05)
- [x] `--wait` 없는 `--queue`는 TASK-635를 가리키며 거부했다(observed 2026-12-05). TASK-637(TASK-635 1단계)이 이 거부를 비동기 요청 접수로 대체했다(`1e28d2ac`, 재반영 `abc04ad4`; 아래 "대체 기록") | verify: `/usr/bin/grep -q 'intake := ciQueue && !cmd.Flags().Changed("wait")' internal/cli/ci.go` (observed 2026-12-06)
- [x] 대기열 진입 조건 거절이 구현된다 | verify: `/usr/bin/grep -q 'requires profile %q to declare admission' internal/cirun/queue.go` (observed 2026-12-05)
- [x] 실행 창 판정이 공유 함수다 | verify: `/usr/bin/grep -q 'func (s \*Schedule) Gate(' internal/cirun/schedule.go` (observed 2026-12-05)
- [x] 요청 키에 root 절대 경로가 없고 env_file 내용이 들어간다 | verify: `/usr/bin/grep -q 'state.Digest = hex.EncodeToString' internal/cirun/requestkey.go` (observed 2026-12-05)
- [x] 받는 시점에 입력 digest를 다시 잰다 | verify: `/usr/bin/grep -q 'now.Before != r.Attestation.Before' internal/cirun/queue.go` (observed 2026-12-05)
- [x] 도착 전에 끝난 실행은 받지 않는다 | verify: `/usr/bin/grep -q 'r.FinishedAt.Before(arrived)' internal/cirun/queue.go` (observed 2026-12-05)
- [x] 대기열 문서와 색인이 있다 | verify: `/usr/bin/grep -q '(ci-queue.md)' docs/README.md` (observed 2026-12-05)
- [x] busy 문단이 `--queue --wait`를 가리킨다 | verify: `/usr/bin/grep -q 'queue --wait' docs/53-ci-profiles.md` (observed 2026-12-05)
- [x] CHANGELOG에 적힌다 | verify: `/usr/bin/grep -q 'dva ci <profile> --queue --wait <max>' CHANGELOG.md` (observed 2026-12-05)
- [x] 시험이 통과한다 | verify: human — `go test ./internal/cirun/ ./internal/cli/ ./internal/config/ ./internal/resourceadmission/` 실행 기록을 확인한다

## Review Attempts

### 1. 2026-12-04 — reviewer: Grok 4.7 별도 세션(`grok:01a24213-a576-7922-aa30-c7727e819ff6`), executor: 실행 `ci-single-flight`(e59036e4)

- head `e59036e4`(base `5edfcff6`)에 대해 VERDICT: PASS, BLOCKING 없음. v3 `independent-ai-review` 증거로
  기록했고 `run-finish`가 그 증거로 develop에 통합했다. 앞선 리뷰 1–5차의 지적과 반영은 위 «변경» 에 있다.
- 2026-12-05 종결 확인(develop `6a1d335c`, 0.5.3 준비 커밋):
  - grep 기준 10개를 다시 실행해 모두 통과했다.
  - `DVA_CI_FRESH=1 dva ci core`(대기열 없이, 집중 시간대 실행은 사용자 허용): 정적 단계 8개 통과.
    test 단계에서 `internal/cirun` 이 FAIL했다. 실패는 host slot 시험 3개
    (`TestHostBridgeQueueWaitSeparateFromExecutionTimeout`, `TestHostSlotWaitExcludedFromStepTimeout`,
    `host_slot_test.go:277` 직렬 reuse)뿐이고 모두 100ms·1s 단계 예산 안의 `context deadline exceeded` 다
    (load 10–27). 실행은 프로필 timeout 10분에 걸려 끝났다.
  - 첫 시험은 이 카드 이전 커밋 `5edfcff6` 에서도 5회 중 2회 실패했다(load 27). 이 카드는 host slot 시험
    파일을 고치지 않았고, `resourceadmission/policy.go` 변경은 동작이 같은 `ReadHostFile` 추출이다.
    ISSUE-627 과 같은 부류의 기존 부하 의존 실패로 본다.
  - `go test ./internal/cli/ ./internal/config/ ./internal/resourceadmission/ -count=1` 은 통과했다.
  - 사용자가 2026-12-05 cirun 의 위 기존 실패를 이번 한정으로 수용했다(선택 «a»). 그래서 마지막 기준을
    체크했다. 부하 의존 시험 정리는 후보로만 보고했다(dva 의 발견 기록 경로가 선언되지 않음).
- 다음 전환: done.

## 대체 기록 (2026-12-06)

- 두 번째 완료 기준이 확인하던 거부 문구 `asynchronous queue (dva TASK-635)` 는 TASK-637(TASK-635 1단계)이
  `1e28d2ac` 에서 지웠다. `--wait` 없는 `--queue` 는 이제 요청을 기록하고 끝나는 비동기 접수다
  (`internal/cli/ci.go` 의 `intake := ciQueue && !cmd.Flags().Changed("wait")`). 이 카드가 계획한 대로
  TASK-635 가 그 자리를 채운 것이다.
- 옛 문구를 찾던 검증 조건 때문에 develop `56f2c3c4` 부터 `ce task gate` 가 실패했다. 기준 문장에 대체 사실을
  남기고, 검증 조건은 지금 계약(비동기 접수 분기)을 확인하도록 바꿨다. 다른 기준과 리뷰 판정은 바꾸지 않았다.
- 이 카드는 `blocks:` 가 없어 봉인 카드가 아니다(docs/406-sealed-card-correction.md 1절 조건 2).
