---
id: ISSUE-634
title: "require-ci ruleset does not require every CI job"
type: bug
priority: P1
status: todo
severity: medium
ownership: local
discovered-in: "dva-retire-v045-candidate integration of b39ac0a0 with a failed CI job"
discovered-at: 2026-12-08
created: 2026-12-08
---

## Summary

develop·master 를 지키는 `require-ci` ruleset(25476604) 이 CI workflow 의 일부 job 만 요구해서, 다른 job 이 실패한
SHA 도 받아들인다. 이 카드는 기록이며 아직 고치지 않는다.

## 소유권 — 이 저장소

workflow(`.github/workflows/ci.yml`)와 `require-ci` ruleset 은 이 저장소의 설정이다. GitHub 은 설정대로 동작했고
`ce` 통합도 ruleset 이 받아들인 push 만 했으므로 외부에 올리지 않는다.

## 관찰 (2026-12-08, 읽기 전용 조회)

- `GET /repos/ScriptonBasestar/dva/rulesets/25476604`: required contexts 는 `lint`, `test`, `commit-subjects` 뿐이고
  strict false, bypass 없음, 대상 `~DEFAULT_BRANCH`·`refs/heads/develop`.
- `.github/workflows/ci.yml` 의 job 은 `test`, `commit-subjects`, `lint`, `config-env-platform`(matrix),
  `goreleaser-snapshot` 이다. 뒤의 두 job 은 요구되지 않는다.
- 결과: `b39ac0a0600e3d6c64b18b102e857f55460b6b8d` 의 branch CI run 47867427007 에서
  `config-env-platform (ubuntu-latest, 3.13.1)` 이 실패했는데도 CE 통합의 develop fast-forward push 가 받아들여졌다.
  [CI 이벤트 경로](../../docs/ci-event-routing.md) 의 «push한 SHA에 세 검사가 성공해 있어야» 는 사실이지만,
  workflow 전체의 성공을 보장하지는 않는다.

## 근본 해결 방향

- 이름을 하나씩 ruleset 에 더하면 matrix 이름(`config-env-platform (ubuntu-latest, 3.13.1)`)이나 job 추가 때마다
  ruleset 이 어긋난다. 표준 방식대로 workflow 에 집계 job 하나(`needs:` 로 모든 job, `if: always()`, needs 결과 중
  success 가 아닌 것이 있으면 실패)를 두고, ruleset 은 그 집계 job 과 기존 세 context 를 요구한다.
  skip 을 성공으로 세지 않는다.
- workflow 변경은 이 저장소의 작업으로, ruleset 갱신은 에이전트 인증이 쓰기에서 HTTP 403 이므로 저장소 관리
  권한이 있는 사용자가 적용한다(TASK-641 과 같은 경로). 적용 뒤 같은 API 로 읽기 전용 확인해
  [CI 이벤트 경로](../../docs/ci-event-routing.md) 에 관찰을 더한다.

## Reproduction

1. `dev/**` 작업 브랜치에 push 해 `config-env-platform` 이나 `goreleaser-snapshot` job 만 실패하고 `lint`·`test`·
   `commit-subjects` 는 성공한 SHA 를 만든다(관찰한 사례: b39ac0a0, run 47867427007).
2. 그 SHA 로 develop 을 fast-forward push 한다(`ce task run-finish`).

## Expected vs Actual

- Expected: workflow 의 job 하나라도 실패한 SHA 는 develop·master 에 들어가지 못한다.
- Actual: ruleset 이 세 context 만 확인해 push 가 받아들여졌다.
