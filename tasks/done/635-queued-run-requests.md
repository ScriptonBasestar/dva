---
id: TASK-635
title: "ci: queue CI run requests with dva ci --queue and drain them in the KST windows"
type: feature
priority: P1
effort: L
exec-tier: strong
status: done
delivered-by: 5776db52
quality-review: pass
quality-review-evidence: "stage cards TASK-637–640 ## Review Attempts 1 (Claude Opus 5.5 subagent, VERDICT: PASS, review-evidence 1348b94c on 5776db52)"
created: 2026-12-04
depends-on: ["637-queue-request-intake.md", "638-queue-window-and-share.md", "639-queue-drain-run.md", "640-queue-window-boundary-outcomes.md"]
---

## Summary

개발 장비의 에이전트는 테스트를 시작하지 않는다(devenv ADR-0011). 미룬 테스트를 돌릴 유휴 실행은 입력 유휴
45분을 기다리다 거의 돌지 못한다(devenv MON-007 최초 기록: 2026-12-04 기준 83시간 미실행). 정본 결정은 devenv
ADR-0013(«미룬 테스트는 dva 대기열과 KST 시간대 창에서 돈다», 2026-12-04, ce-devenv 브랜치
`dev/claude/mst/docs/adr-0013-queue-windows`, develop 에 8bf223de8 로 통합)이다. 이 카드가 따르는
사용자 결정(2026-12-04)은 다음과 같다.

- 입구는 하나다. 선택지 «--queue / --wait (Recommended)» 와 «--queue가 비동기지? 비동기가 기본값으로 하고
  동기실행을 … 파라미터를 붙이도록 만들어야한다. 그게 특별한 경우다.» 를 따른다.
  - `dva ci <profile> --queue` 는 요청을 넣고 요청 ID 를 돌려주는 비동기 기본값이다. 이 카드가 맡는다.
  - `dva ci <profile> --queue --wait <최대대기>` 는 결과를 기다리는 동기 특수 경우다. dva TASK-636 이
    맡는다.
  - 따로 `dva resource request` 같은 입구를 두지 않는다.
- 창(`Asia/Seoul`)은 세 가지다(ADR-0013 1절).
  - 02:00–08:00 은 열린 창이다.
  - 09:00–16:00 은 집중 창이다. «집중근무시간에 무시되는건 heavy만이고», heavy 가 아닌 일은 CPU 몫 안에서
    돈다.
  - 그 밖은 5분 평균 load 가 기준 아래일 때만 시작한다.
  - 창과 기준은 schedule 파일에 있다. 읽기와 판정은 636 이 `internal/cirun` 에 두고 이 카드가 부른다
    («동기 경로와 같이 쓰는 것»).
- CPU 몫은 «cpu 20이면 10정도는 풀어주면 여기서 큐를 돌리면 된다», «항상 절반은 아니고 작업스펙에 따라
  조율필요. 적절히» 에서 온다. ADR-0013 3절(develop d452720f1)이 모든 창에서 함께 걸리는 두 상한으로 정하고 이 카드에
  맡겼다(TASK-638 «CPU 몫»). 선언한 코어 수의 합은 논리 코어의 절반 이하, 입장 점수는 전체의 절반 이하다.
- 중복 기준은 «중복 기준 root 빼는 걸로» 다. 같은 내용의 요청은 작업 트리가 달라도 한 번만 돈다.
- 큐의 역할은 «둘 다 유지» 다. foundation-devbox `docs/dev-loop-speed-direction.md` 의 D3·D7 은 통합 검증
  큐와 호스트 실행기를 pipechain 에 둔다(ce-agent-kit TASK-581 의 제출·재개 포트). 이 카드의 대기열은 **이
  호스트의 미룬 테스트**만 다룬다. 통합 판정 튜플(저장소, 후보 SHA, 대상 SHA, 등급)의 제출과 순서·중복 제거는
  맡지 않는다. 두 대기열이 같은 heavy 슬롯을 쓰므로 drain 은 같은 host admission 정책으로 입장한다.

지금 DVA 에는 실행을 «요청만 기록» 하는 경로가 없다. `dva resource run` 과 `admission` 을 선언한 `dva ci`
프로필은 입장을 기다린 뒤 그 자리에서 실행한다(`docs/ci-resource-admission.md`). 이 카드는 다음을 더한다.
devenv 가드가 이 이름을 글자 그대로 판정하므로(devenv TASK-220, TASK-215 범위 3) 이름을 바꾸면 가드도 같이
바꾼다.

1. **요청** `dva ci [profile] --queue [--subproject <이름>] [--head <커밋>] [--fresh] [--rerun]`(TASK-637
   «입구»): 요청 레코드를 쓰거나 이미 있는 요청·결과를 돌려주고 곧바로 끝난다. 어떤 프로필 단계도 시작하지
   않는다.
2. **대기 목록** `dva ci queue list [--all]`: 요청 레코드만 읽어 대기·실행 중 요청을 요청 시각 순으로, 요청마다
   마지막 drain 시도 이유(예 `worktree_retained`)와 함께 보인다. `--all` 은 보존 기간 안의 끝난 요청도
   보인다.
3. **요청 조회** `dva ci queue show <요청 ID>`: 요청 하나의 상태·이유·영수증 경로를 보인다. 요청한 작업
   트리가 회수된 뒤에도 요청 ID 만으로 결과를 찾는다(ADR-0013 7절의 «다음 에이전트 세션이 영수증을 확인»).
4. **비우기** `dva ci queue drain --policy <절대경로> --schedule <절대경로>`(`--policy` 는
   `DVA_RESOURCE_POLICY`, `--schedule` 은 `DVA_CI_SCHEDULE` 로도 받는다): 호스트 실행기(devenv launchd,
   ADR-0013 4절의 30분 주기)가 부르는 한 번의 비우기다. TASK-639 «drain 한 번» 을 따른다.

모두 루트의 전역 `--json` 으로 한 줄 JSON 을 낸다(`dva --json ci --queue …` 도 같은 꼴이다).

이 카드는 TASK-636 뒤에 구현한다. schedule 읽기·창 판정과 중복 열쇠는 636 이 `internal/cirun` 에 두는
함수를 부르고 베끼지 않는다(«동기 경로와 같이 쓰는 것»).

### 단계 카드

구현은 아래 네 단계 카드로 나눈다. 637 과 638 은 서로 기대지 않고, 639 는 둘 뒤에, 640 은 639 뒤에
구현한다(카드의 `depends-on`). 카드마다 아래 목록의 절과 Completion Criteria 를 가진다. 이 카드에는 사용자
결정(위), 636 과 나눈 일의 처음 문단과 «636 이 내보낸 것» 이 남고, 이 카드의 기준은 네 단계 카드가 끝나는
것뿐이다.

- 기준을 두는 자리: 기준 하나는 한 카드에만 있다. 기준은 그 기준의 모든 조건을 검증할 수 있는 가장 이른
  단계의 카드에 둔다. 한 단계에서 검증할 수 있다는 것은 그 카드의 본문과 그 카드가 `depends-on` 으로 기대는
  카드들의 본문이 기준의 모든 조건을 정한다는 뜻이다. 그래서 뒤 단계가 정하는 규칙(예 drain 의
  `config_drift` 판정)을 하나라도 묶는 기준은, 그 기준이 나온 절이 앞 단계 카드에 있어도 뒤 단계 카드에 둔다.
- 앞 단계 카드가 뒤 단계에서야 구현되는 규칙을 정의하면, 그 자리에 그 규칙을 구현·검증하는 카드를 적는다.
- 단계 카드 본문을 읽는 규칙: 단계 카드는 이 카드의 본문을 단계로 나눈 것이다. 사용자 결정, 이름, 636
  file:line 의 기준 커밋과 «636 이 내보낸 것» 은 이 카드에 있다. 본문의 «…» 는 절 이름이고, 읽는 카드에 없는
  절은 아래 목록에서 찾는다. 번호만 쓴 단계(1–6, 4.0–4.4)는 «drain 한 번»(TASK-639)의 단계다. 단계 카드
  본문의 «이 카드» 는 TASK-635 묶음 전체를 뜻한다.
- 이 카드의 기준 넷은 `tasks` 아래에서 단계 카드의 `status: done` 을 찾는다. 단계 카드를 `tasks/_archive/YYYY-MM/`
  로 보관해도 그 줄이 남아야 기준이 선다. 카드를 지우는 마감(`done-finalize`, `tasks/README.md`)을 쓰면 이
  기준은 깨진다.

- [TASK-637](637-queue-request-intake.md) 요청 입구와 레코드: «이름과 자리»·«입구»·«요청 레코드»·«요청 상태와 중복»·«조회», 그리고
  «동기 경로와 같이 쓰는 것» 의 중복 열쇠·636 이 정할 것.
- [TASK-638](638-queue-window-and-share.md) 창 질의와 CPU 몫: «창 질의»·«CPU 몫»·«schedule 파일», 그리고
  «동기 경로와 같이 쓰는 것» 의 schedule 읽기·창 판정·CPU 몫 참가.
- [TASK-639](639-queue-drain-run.md) drain 실행: «drain 한 번»·«입장»·«cirun 변경»·«작업 트리», 그리고
  «동기 경로와 같이 쓰는 것» 의 drain 의 자리·잠금 순서·flight 잠금과 기록·영수증 경로.
- [TASK-640](640-queue-window-boundary-outcomes.md) 창 경계와 결과 대응: «창 경계»·«결과 대응»·«그 밖».

### 동기 경로와 같이 쓰는 것

TASK-636 과 나눈 일이다(2026-12-04 합의, ADR-0013 1·9절, Consequences «dva 카드 정합»). 이 카드는 636 이
`internal/cirun` 에 둔 함수를 부르고 같은 계산을 따로 두지 않는다. 아래 «636» 의 file:line 은 develop 에
들어온 636 커밋 b47a8154 «fix(ci): refuse heavy work only when no start fits its wait»(2026-12-05)
이다. `internal/cirun/queue.go`·`internal/cirun/queue_test.go`·`docs/ci-queue.md` 는 그 뒤
8584d496(leader 커밋 검사의 계약 문서와 시험)과 e59036e4(다시 기다리기 전 busy 보고 비움)가 바꾸었으므로
e59036e4 로 잰다. 636 의 나머지 파일은 두 커밋에서 같다. 줄이 바뀔 수 있으므로 구현 때는
이름(`ReadSchedule`·`Gate`·`EffectiveLimit`·`CheckPolicy`·`SampleHost`·`RequestKey`)으로
다시 찾는다. 636 이 내보낸 넷(`KeyLocation`·`ModeAt`·`NextFocusStart`·`LongestHeavyRoom`,
아래 «636 이 내보낸 것»)도 이름으로 쓴다. 이 카드의 구현은 636 이 들어온 뒤에
시작한다. 636 은 `--queue --wait <최대> [--schedule <경로>]` 만 맡고 `--wait` 없는 `--queue` 는
TASK-635 를 이름으로 대며 거절한다(`internal/cli/ci.go:304`). 비동기 `--queue`, drain, CPU 몫, 창 질의는
이 카드의 것이다. 636 은 heavy 상한과 ADR-0006 점수 계산을 바꾸지 않는다.

- **636 이 내보낸 것.** foundation-devbox-24 와 합의한 이름이다. 커밋 «feat(ci): gate queued runs by
  schedule and share across worktrees» 에는 없었고 «feat(ci): rekey queued joins and export schedule
  lookups» 가 더했다. `LongestHeavyRoom` 은 b47a8154 가 `LongestNonFocusSpan` 을 바꾼 것이다.
  - `KeyLocation(ctx, root) (commonDir, top, relPath string, err error)`: 열쇠의 Git 풀이
    (`requestkey.go:93–116`). 요청 입구와 넘김이 `RequestKey{…}` 를 채울 때 쓴다. 열쇠 함수는 따로
    내보내지 않는다.
  - `(*Schedule).ModeAt(now) string`(`schedule.go:287–305`). drain 은 꺼낼 때 창 이름을
    `GateDecision.Mode` 로 얻으므로, `Gate` 를 부르지 않는 벽시계 감시의 시도 기록에만 쓴다.
  - `(*Schedule).NextFocusStart(now) time.Time`(`:310–325`): 7일 앞까지 본다. drain 의
    W(TASK-640 «창 경계»)와 `dva ci queue window` 의 `next_focus_start` 에 쓴다.
  - `(*Schedule).LongestHeavyRoom(from, until time.Time) time.Duration`(`:334–379`): [from, until]
    안의 비-`focus` 시각 t 에서 `NextFocusStart(t)` − t 의 최댓값이다. 이미 들어선 비-`focus` 구간은 `from`
    부터 잰다(실제 시각, DST 반영, `wallInstant` `:198–219` 와 같은 규칙). drain 의 `exceeds_window`
    판정에 쓴다. drain 이 `Windows` 문자열로 따로 계산하지 않는다.
  flight·잠금 함수는 drain 이 패키지 `cirun` 안에 있으므로(TASK-639 «동기 경로와 같이 쓰는 것» 의 «drain 의 자리») 내보내지 않아도 된다.

관련: devenv ADR-0013, devenv TASK-215, devenv TASK-220, devenv MON-007, dva TASK-636,
`decisions/621-host-slot-serialization.md`, `docs/ci-resource-admission.md`,
`docs/ci-resource-recovery.md`, `docs/ci-budget.md`.

## Completion Criteria

- [x] 1단계 TASK-637 이 끝난다 | verify: `rg -q -g '637-*.md' '^status: done' tasks` (observed 2026-12-06)
- [x] 2단계 TASK-638 이 끝난다 | verify: `rg -q -g '638-*.md' '^status: done' tasks` (observed 2026-12-06)
- [x] 3단계 TASK-639 가 끝난다 | verify: `rg -q -g '639-*.md' '^status: done' tasks` (observed 2026-12-06)
- [x] 4단계 TASK-640 이 끝난다 | verify: `rg -q -g '640-*.md' '^status: done' tasks` (observed 2026-12-06)

## Review Attempts

### 1. 2026-12-06 — 단계 카드로 종결

- 단계 카드 TASK-637–640 이 재착지 실행 `queue-reland`(`5776db52`)로 develop 에 들어가
  done 이 됐다. 리뷰와 시험 기록은 각 단계 카드의 «Review Attempts» 에 있다.
- 기준 4개(단계 카드의 `status: done`)를 2026-12-06 다시 실행해 모두 통과했다.
- 다음 전환: done.
