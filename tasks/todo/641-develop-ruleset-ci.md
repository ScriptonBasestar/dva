---
id: TASK-641
title: "Require green CI on develop through the require-ci ruleset"
type: feature
priority: P2
effort: S
exec-tier: human
status: todo
created: 2026-12-06
---

## Summary

develop 에 CI 가 실패한 커밋이 들어갈 수 있다(ISSUE-629 F4). TASK-637–640 묶음
`bb40b661`(2026-12-06 00:48 +0900)은 브랜치 CI 가 어느 push 에서도 성공하지 않았는데 develop 에
통합됐고, develop CI run 47538829828 이 실패했다.

원인은 저장소 ruleset `require-ci`(id 25476604)의 범위다. 2026-12-06 에 읽기 전용으로 조회했다.
- 대상이 `~DEFAULT_BRANCH`(master)뿐이라 통합 브랜치 develop 은 보호받지 않는다.
- 저장소 admin 역할(RepositoryRole 5)의 bypass 가 `always` 다. 조회한 `gh-s` 계정은 admin 이고
  `current_user_can_bypass: always` 라 master 에서도 검사를 건너뛸 수 있다. 실제로 건너뛴 사례는 관찰하지
  않았다. 에이전트의 git push 자격이 같은 계정이라는 것은 추론이다.
- [CI 이벤트 경로](../../docs/ci-event-routing.md) 는 2026-11-16 에 같은 설정을 관찰해 "모든 쓰기 경로의
  강제 차단이나 최신 target 결합 검증 보장이 아니다" 라고 적었지만 고치지 않았다.

GitHub 의 required status checks 규칙은 직접 push 에도 적용된다. 커밋을 먼저 다른 ref 에 push 해
검사를 통과시켜야 보호 브랜치를 갱신할 수 있다. 이 저장소의 통합은 fast-forward 다. `56f2c3c4` 에는
브랜치 run 47587199578 과 develop run 47588196824 의 검사가 같은 SHA 로 함께 붙어 있다. 그래서 브랜치
CI 결과가 그대로 develop 갱신의 근거가 된다.

`ce` 는 대상 저장소가 선언하는 `integration-ci-verifier` 와 `integration-authorization-policy:
ci-and-review` 를 이미 지원한다. 하지만 forge CI run 을 v3 증거로 바꾸는 계약은 없고, 선례 두 곳
(ce-agent-kit, ce-devenv)은 모두 로컬 프로필 실행을 증거로 쓴다. 새 계약을 만드는 대신 forge 의 기존
장치로 고친다. dva 의 `.ce/task-runtime.yaml` 은 그대로 `ci-or-review`(기본값)이고, dva 에 검증기가
없으므로 `ce` 는 리뷰 증거나 사용자 승인(`--approve-message`, `--authorization-record`)으로 승인한다.
forge 가 CI 를, `ce` 가 리뷰나 사용자 승인을 요구하므로 합쳐서 "CI 와, 리뷰 또는 사용자 승인이 모두
있어야 통합" 이 된다. 2026-12-06 에 사용자가 정한 목표(ci-and-review)를 이 조합으로 이룬다. `ce` 의
`ci-and-review` 와는 다르다. 그쪽은 사용자 승인만으로 CI 없이 통합할 수 있지만, 이 조합에서는 CI 가
조건 없이 필요하다(효과 참조).

## 범위

1. 선행: ISSUE-629 F1(cimetrics WaitDelay)과 F9(busy-retry 시험의 예산 시간)를 먼저 고친다. 규칙을 켠
   뒤에는 이 간헐 실패가 재시도 비용이 아니라 통합 차단이 된다. 현재 `gh-s` 인증의 `run rerun` 은
   `Resource not accessible by personal access token` 으로 거부되어(run 47545048425, 47582818198),
   에이전트가 실패한 run 을 다시 돌리려면 새 커밋이나 새 `dev/**` push 가 필요하다.
2. `require-ci` 의 대상에 `refs/heads/develop` 을 더한다. 필수 검사는 지금처럼 `lint`, `test`,
   `commit-subjects`(GitHub Actions, integration 15368)로 둔다.
3. admin 역할의 bypass 를 직접 push 에서 닫는다(`bypass_mode` 를 `pull_request` 로 바꾸거나 bypass
   를 없앤다). 같은 ruleset 이라 master 에도 적용된다. master 는 2026-11-27 의 `44ae60fd` 이후 움직이지
   않았고 develop 의 조상이다. [수동 릴리스 런북](../../docs/52-manual-release-runbook.md) 은 master 를
   push 하지 않고 tag 만 push 하며, 브랜치 대상 ruleset 은 tag push 를 다루지 않는다. 릴리스 커밋을
   source branch(develop)에 올리는 단계는 새 규칙을 따른다. PR 병합은 `pull_request` 모드라면 admin 이
   여전히 우회할 수 있다. 긴급 우회는 ruleset 을 바꾸는 기록된 조작으로만 한다.
4. [CI 이벤트 경로](../../docs/ci-event-routing.md) 의 관찰 단락에 바뀐 설정과 날짜를 새 관찰로 더한다.
   2026-11-16 관찰은 그대로 둔다.

## 효과

- develop 이 움직이면 rebase 한 head 는 새 CI 가 끝나야 통합된다. 통합이 rebase·merge 로 새 SHA 를
  만들면 그 SHA 에는 검사가 없어 push 가 거절된다. 이것은 의도한 닫힌 실패다.
- 검사가 아직 돌거나 실패한 head 의 `run-finish` 는 push 에서 거절된다(GH013). CI 를 기다리거나 고친다.
  간헐 실패로 보고 우회하지 않는다.
- `ce` 의 사용자 승인(`--approve-message`)이나 승인 기록(`--authorization-record`)의 `accept-failed`·`accept-unrun` 처분으로는 더 이상
  빨간 head 를 develop 에 올릴 수 없다. 실패한 검사를 받아들여 통합하려면 그 검사를 고치거나 ruleset 을
  기록된 조작으로 바꿔야 한다.
- ruleset 변경은 이 저장소의 모든 사람과 에이전트(Codex 실행 포함)의 쓰기 경로를 바꾼다. 적용 전에
  사용자의 확인을 받는다.

## Completion Criteria

- [ ] 선행: ISSUE-629 F1(cimetrics WaitDelay)과 F9(busy-retry 시험의 예산 시간)이 고쳐져 그 항목이 체크됐다 | verify: human — ISSUE-629 의 F1·F9 기준과 그 수정 커밋을 확인한다
- [ ] `require-ci` 가 develop 에 lint·test·commit-subjects 를 요구한다 | verify: `gh-s api repos/ScriptonBasestar/dva/rules/branches/develop --jq '[.[]|select(.type=="required_status_checks" and .ruleset_id==25476604)|.parameters.required_status_checks[].context]|sort==["commit-subjects","lint","test"]' | /usr/bin/grep -qx true`
- [ ] admin 역할이 직접 push 에서 `require-ci` 를 건너뛰지 못한다 | verify: `gh-s api repos/ScriptonBasestar/dva/rulesets/25476604 --jq '[.bypass_actors[]|select(.bypass_mode!="pull_request")]|length==0' | /usr/bin/grep -qx true`
- [ ] `docs/ci-event-routing.md` 에 바뀐 설정의 새 관찰이 날짜와 함께 있고 2026-11-16 관찰은 그대로다 | verify: human — 문서 diff 를 확인한다
