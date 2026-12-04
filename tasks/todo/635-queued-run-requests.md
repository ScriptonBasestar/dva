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

1. **요청 기록** `dva resource request <profile> --root <절대경로> --head <40자 SHA> [--json]`: 프로필·root·정확한
   후보 커밋(head SHA)·요청 시각·요청자를 담은 요청 레코드를 상태 루트 `statedir.HostRoot()`
   (`<uid home>/.local/state/sb/dva` 아래 하위 디렉터리)에 0600 으로 쓰고 곧바로 끝난다. 어떤 프로필 단계도
   시작하지 않는다. 같은 root·profile·head 의 대기 중 요청은 하나로 합친다. 같은 열쇠의 요청이 이미 pass 나
   fail 로 끝났으면 새 요청을 만들지 않고 그 요청 ID 와 결과를 돌려준다. 실패한 시험의 재실행은 기록된 실패
   재실행 경로(`dva ci retry-failed`)가 맡는다. unknown·skipped 로 끝난 요청만 새 요청을 만든다.
2. **비우기** `dva resource drain --policy <절대경로>`(또는 `DVA_RESOURCE_POLICY`): 호스트 실행기(devenv
   launchd)가 부르는 명령이다. 정책이 없거나 잘못되면 요청을 꺼내기 전에 실패한다. 정책 없이 실행하는
   `when-policy-configured` 같은 모드는 두지 않는다. 창과 부하 조건을 만족할 때만 다음 요청을 꺼내, 기록된 head 를
   고정한 전용 작업 트리에서 프로필을 `background` 우선순위 admission 으로 실행한다. 입장 대기 한계는 아래 창
   경계 조건이 정한다. 결과 영수증은 요청 ID 와 head 를 함께 기록한다. 창 판단과 부하 기준값은 host 정책(설정)으로
   받고 DVA 에 하드코딩하지 않는다.
   전용 작업 트리는 `statedir.HostRoot()` 아래 drain 하위 디렉터리에 요청 ID 마다
   `git -C <root> worktree add --detach <경로> <head>` 로 만든다. 끝나면(pass·fail·skipped·unknown 모두)
   `git worktree remove --force` 로 지운다. 이 작업 트리는 root 의 공통 git 디렉터리
   (`git rev-parse --git-common-dir`)의 `worktrees/` 에 등록되므로, 등록 이름에 요청 ID 를 넣어 다른 작업
   트리와 구분하고, drain 시작 때 지난 drain 이 남긴 자기 등록만 정리한다.
3. **대기 목록** `dva resource pending [--json]`: 요청 레코드만 읽어 대기 중 요청을 보여 준다. lease·작업 트리·
   요청 상태를 바꾸지 않는다. `dva resource status` 는 lease 를 보여 주고 이 명령은 요청을 보여 준다.

역할 구분(사용자 결정 2026-12-04, «둘 다 유지»): foundation-devbox `docs/dev-loop-speed-direction.md` 의 D3·D7 은
통합 검증 큐와 호스트 실행기를 pipechain 에 둔다(ce-agent-kit TASK-581 의 제출·재개 포트). 이 카드의 대기열은
그와 별개로 **이 호스트의 미룬 테스트**만 다룬다. 통합 판정 튜플(저장소, 후보 SHA, 대상 SHA, 등급)의 제출과
순서·중복 제거는 맡지 않는다. 두 대기열이 같은 heavy 슬롯을 쓰므로 drain 은 같은 host admission 정책으로
입장한다.

설계 조건:

- 요청 저장소는 `statedir.HostRoot()` 다. `XDGRoot()` 는 쓰지 않는다. 요청은 에이전트 세션이 쓰고 drain 은
  launchd 가 읽는데, 두 환경의 `HOME`·`XDG_STATE_HOME` 이 다를 수 있다. CI 영수증과 resource admission 도
  같은 이유로 HostRoot 를 쓴다(`internal/cirun/cirun_report.go` «sessions must share UID-owned resource locks»).
- drain 이 쓰는 우선순위: 프로필은 각자 admission 우선순위를 선언하고(dev·commit 은 interactive) CLI 로
  덮어쓸 수 없다. drain 이 `background` 로 덮어쓰는 플래그를 더할지, 선언을 따를지 문서에 정한다. 덮어쓴다면
  interactive 프로필 요청에도 같은 규칙이 적용됨을 적는다.
- 요청 기록과 대기 목록은 테스트를 시작하지 않으므로 devenv 가드가 고정 꼴로 허용할 수 있어야 한다. 출력과
  종료 코드가 결정적이어야 한다. `dva resource drain` 은 쌓인 테스트를 띄우므로 devenv 가드가 거절한다
  (devenv TASK-218). 에이전트는 drain 을 부르지 않는다.
- drain 은 창 안에서 입장을 기다린다. MON-007 최초 기록에서 background `full` 94건 중 26건이 5분
  `wait_timeout` 뒤 timed_out 이었다.
- 창 경계는 devenv TASK-215 의 규칙(정본은 그 카드가 쓸 ADR-0013)을 따른다. 시각은 KST 이고 각 창은 시작
  포함·끝 제외다. drain 의 «작업» 은 꺼낸 요청 하나이고, «유효 한계» 는 입장 대기 한계 + 프로필 실행 제한 +
  중단 유예다. drain 은 요청을 꺼내기 전에 «지금이 [09:00, 16:00) 밖이고 지금 + 유효 한계 ≤ min(현재 창의 끝,
  다음 09:00)» 과, 중간 창(08:00–09:00, 16:00–02:00)이면 부하 조건을 확인한다. 아니면 꺼내지 않는다.
  drain 의 입장 대기 한계는 `dva.yml` 의 `wait_timeout` 대신 이 식이 허락하는 남은 시간(경계 − 지금 − 실행
  제한 − 중단 유예)이다. 입장이 허락된 순간 «지금 + 실행 제한 + 중단 유예 ≤ 같은 경계» 를 다시 확인한다.
  아니면 lease 를 놓고 요청을 대기 상태로 되돌리며, 이 되돌림은 재시도 횟수에 넣지 않는다.
  [09:00, 16:00) 안에서는 입장을 시도하지 않는다. 그래도 09:00 에 돌고 있으면 중단하고 unknown 으로 기록하며,
  이 중단은 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007 종료 조건 (a)). 실행 제한을 선언하지 않은
  프로필의 요청은 유효 한계를 잴 수 없으므로 꺼내지 않고 이유를 담은 skipped 로 기록한다. full 은 8–17분
  걸린다(`decisions/621-host-slot-serialization.md`).
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는
  ce-agent-kit 이 head 일치로 판정한다.
- drain 시점에 기록된 root 가 없거나 head 에 닿을 수 없으면(통합 뒤 worktree·브랜치 회수) 실행 실패가 아니라
  이유를 담은 skipped 상태로 기록한다.
- 중단·호스트 손실로 끝난 요청은 실패나 성공으로 바꾸지 않고 unknown 으로 남긴다. 자동 재시도 횟수와
  상한은 설정으로 둔다.

진행 중인 관련 브랜치: `dev/codex/mst/feat/bounded-resource-queue`(대기열 상한),
`dev/claude/mbp/fix/step-granular-admission`(단계 단위 입장과 양보). drain 의 대기·양보 설계는 먼저 들어간 쪽을
따른다.

관련: devenv TASK-215, devenv MON-007, `decisions/621-host-slot-serialization.md`,
`docs/ci-resource-admission.md`, `docs/ci-resource-recovery.md`.

## Completion Criteria

<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 기록과 drain 의 CLI·상태 형식이 문서에 적힌다 | verify: `/usr/bin/grep -q -F 'dva resource drain' docs/ci-resource-admission.md`
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 기록 명령은 어떤 프로필 단계도 시작하지 않는다 | verify: human — 단위 시험의 실행 기록에서 단계 시작 0건을 확인한다(시험은 대기열·CI·사용자가 돌린다)
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `/usr/bin/grep -q -F 'dva resource pending' docs/ci-resource-admission.md`
<!-- markdownlint-disable-next-line MD013 -->
- [ ] drain 은 창 밖이거나 부하 기준을 넘거나 유효 한계가 경계를 넘으면 요청을 꺼내지 않고, 입장 순간의 재확인에 걸리면 요청을 되돌린다 | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 요청 레코드가 `statedir.HostRoot()` 아래에 놓인다 | verify: human — 구현의 저장 경로 호출을 읽어 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 같은 root·profile·head 요청이 하나로 합쳐지고, 대기 목록 명령이 읽기 전용이다 | verify: human — 단위 시험의 사례를 읽어 확인한다
<!-- markdownlint-disable-next-line MD013 -->
- [ ] 결과 영수증이 요청 ID 와 검사한 head SHA 를 기록한다 | verify: human — drain 실행 영수증 1건을 읽어 확인한다
