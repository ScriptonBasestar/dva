---
id: ISSUE-629
title: "Findings from the TASK-637–640 integration and revert"
type: bug
priority: P2
effort: M
exec-tier: standard
status: todo
severity: medium
ownership: local
discovered-in: "Findings from the TASK-637–640 integration and revert"
discovered-at: 2026-12-06
created: 2026-12-06
---

## Summary

TASK-637–640 묶음을 통합했다가 되돌리면서 범위 밖이라 남긴 결함 세 가지(F1, F2, F5), 리뷰 NIT 3건(F3),
제안 하나(F4)를 모았다. F3 은 재착지 실행(`dev/claude/mst/fix/queue-reland`)에서 고쳤다. 카드 유형
`bug` 는 F1·F2·F5 를 따른 것이고, F4 는 결함이 아니다.

## 소유권 — 이 저장소

F1–F3 과 F5 는 이 저장소의 코드와 문서다. F4 는 확인된 결함이 아니라 제안이다. 판정 검사를 소유하는 `ce` 에
올릴지는 따로 정하고, 아직 어디에도 올리지 않았다.

## 배경

TASK-637–640 묶음(`98079092..bb40b661` 의 27 커밋)을 통합하고, 그 27 커밋을 선언해 한 커밋으로
되돌리는 과정에서 확인했지만, 그 실행의 범위 밖이라 고치지 않은 결함과 제안을 한 곳에 모은다. 항목마다
따로 카드로 올릴지는 처리하는 사람이 정한다.

## 발견 사항

### F1. cimetrics 의 100ms WaitDelay 가 성공한 검사를 실패로 바꿀 수 있다 (결함)

- `tools/internal/cimetrics/run.go:113` 이 `cmd.WaitDelay = 100 * time.Millisecond` 를 둔다.
  Go `os/exec` 의 WaitDelay 타이머는 컨텍스트가 끝날 때뿐 아니라 `Wait` 가 자식의 종료를 본 때에도
  시작한다. 자식이 끝난 뒤 파이프 복사가 100ms 안에 끝나지 않으면 `exec.ErrWaitDelay` 가 난다.
- 관측: 브랜치 CI run 47545048425 에서 `TestMetricsCompletedCheckWinsLaterCancellation` 이
  `run_unix_test.go:67: exec: WaitDelay expired before I/O complete` 로 실패했다. 명령은
  `/bin/sh -c "exit 0"` 이다. 그 run 의 head 는 선언 줄을 보태 다시 만들기 전의 되돌림 커밋이라 지금
  브랜치에 없다. 트리는 c549ee51 로, 통합된 되돌림 커밋 9d6e2140 과 run 47486580437 에서 초록이던
  98079092 의 트리와 같다. 같은 트리가 한 번은 통과했으니 부하에 따른 타이밍 실패로 본다(추론,
  재현하지 않음).
- `preserveCancellation`(`run.go:213-216`)은 취소가 있을 때만 `ErrWaitDelay` 에 취소를 묶고
  (`errors.Join`), 기록은 `run.go:183-186` 에서 `timed_out` 이나 `canceled` 가 된다. 취소가 없는 완료된
  실행의 `ErrWaitDelay` 는 그대로 `failed` 로 남는다(`run.go:180-182`, `run_test.go:31` «completed
  pipe failure unchanged»). 그래서 실제 CI 래퍼에서도 성공한 단계가 실패로 기록될 수 있다.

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

### F4. 통합 판정이 작업 head 의 CI 결과를 보지 않는다 (제안)

- dva CI 는 `dev/**` push 마다 돈다(`.github/workflows/ci.yml`). 하지만 통합 판정
  (`.ce/task-runtime.yaml` 의 `integration-judgment-runner` → `.gz-git/readiness/check` →
  `ce validate readiness`)은 head 의 CI 결론을 요구하지 않는다. `ce validate readiness --help` 가 밝히는
  단계는 바인딩, `commit-trailers`, `landed-reverts`, 플러그인 판 네 가지뿐이다(2026-12-06 설치본에서
  확인). 그래서 브랜치 CI 가 모든 push 에서 실패한 묶음이 develop 에 통합됐다(develop CI run
  47538829828 실패).
- 제안: `ce validate readiness` 가 source head 의 CI 성공을 필수 검사로 갖게 한다. 소유는 `ce`
  (ce-agent-kit) 쪽이며, 지원 여부는 확인하지 않았다.

### F5. 입력 지문이 파일 권한 전체를 담아 모드가 다르면 합류하지 못한다 (결함)

- 입력 지문은 파일 모드 문자열을 해시한다(`internal/cirun/ci_reuse.go` 의 `info.Mode().String()`,
  319·329·500·522·536 줄). 요청자 작업 트리의 파일 모드가 drain 이 checkout 한 모드와 다르면 같은 커밋이라도
  지문이 달라진다. 원인은 둘이다. 요청자와 drain 의 umask 가 다를 때, 그리고 도구가 커밋된 파일을 다른
  권한(예: 0600)으로 다시 쓸 때다. git 의 변경 판정은 실행 비트 밖의 모드를 보지 않으므로 두 경우 모두
  작업 트리는 깨끗하다.
- 결과: `joinFlight` 가 받을 수 없다고 판정해(`internal/cirun/queue.go` 480-482 줄) drain 이 요청을
  스스로 실행한다. 요청을 건너뛰지는 않고 중복 실행만 생긴다.
- 재착지 실행의 3c415db3 이 시험 fixture 의 0600 쓰기 때문에 이 의존을 드러냈다. fixture 는 이제
  checkout 과 같은 모드로 쓰므로 시험은 모드 차이를 다루지 않는다. 지문에 실행 비트만 담을지
  (git 이 기록하는 모드와 같게) 정해야 한다. 지문 형식을 바꾸면 기존 flight 기록과의 합류가 한 번 끊긴다.

## Reproduction

1. F1: 부하가 있는 러너에서 `tools/internal/cimetrics` 시험을 돌린다. CI run 47545048425 에서 한 번
   관측했고, 로컬에서는 재현하지 않았다.

## Expected vs Actual

- Expected: 0 으로 끝난 검사는 파이프 복사가 늦어도 성공으로 기록된다.
- Actual: 자식이 종료하고 100ms 안에 파이프 복사가 끝나지 않으면 `exec: WaitDelay expired before I/O
  complete` 가 나서 실패로 기록된다.

## Completion Criteria

- [ ] F1: 완료된 검사의 `exec.ErrWaitDelay` 가 성공을 실패로 바꾸지 않거나, 바꾸는 조건이 문서에 있다 | verify: human — cimetrics 의 WaitDelay 처리와 시험을 확인한다
- [ ] F2: `CHANGELOG.md` 가 DECISION-001 의 보관 트리거 아래로 내려가거나, 트리거를 바꾼 결정이 있다 | verify: human — `CHANGELOG.md` 크기와 보관 문서를 확인한다
- [x] F3: TASK-640 리뷰 NIT 3건을 고쳤다 | verify: human — 재착지 실행의 diff 를 확인한다
- [ ] F4: 통합 판정에 head CI 결과를 넣을지 `ce` 소유자가 정했다 | verify: human — 결정 기록을 확인한다
- [ ] F5: 같은 커밋의 입력 지문이 git 이 기록하지 않는 파일 모드(umask·다시 쓴 권한)와 무관하거나, 그 의존이 문서에 있다 | verify: human — 지문 계산과 다른 umask·0600 파일의 합류 시험을 확인한다
