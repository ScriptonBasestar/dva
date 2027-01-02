---
id: ISSUE-634
title: "CI success means different things on each integration route, and develop runs cancel each other"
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

develop·master 에 들어가는 경로마다 «CI 성공» 의 뜻이 달라서, job 하나가 실패한 SHA 가 develop 에 들어갔다.
또 develop 의 연속 push 가 서로의 CI 를 취소해 끝까지 검사되는 실행이 없을 수 있고, 수동 실행은 기존 push
실행을 멈추지 않는다. 검사 시간을 늘리지 않고 한 정의와 한 실행 규칙으로 정리한다. 2026-12-08 처음 기록한
«ruleset 이 일부 job 만 요구» 는 이 문제의 한 면이라 범위를 다시 잡았다(사용자 검토).

## 소유권 — 이 저장소

workflow(`.github/workflows/ci.yml`), `require-ci` ruleset, CE 통합 설정(`.ce/`)은 이 저장소의 설정이다.
GitHub 과 `ce` 는 설정대로 동작했으므로 외부에 올리지 않는다.

## 관찰 (2026-12-08, 읽기 전용 조회)

| 경로 | «CI 성공» 판정 | 결과 |
|---|---|---|
| 서버 ruleset `require-ci`(25476604) | `lint`·`test`·`commit-subjects` 세 context, strict false, bypass 없음 | 다른 job 이 실패한 SHA 의 develop push 를 받아들인다 |
| CE CI 증거 경로(TASK-655, `tools/cievidence`) | push run 의 모든 job 성공 | 올바르다 |
| CE 리뷰 경로(정책 `ci-or-review`) | CI 를 보지 않는다 | b39ac0a0 이 이 경로와 ruleset 을 함께 지나 들어왔다 |

- `b39ac0a0600e3d6c64b18b102e857f55460b6b8d` 의 branch CI run 47867427007 에서
  `config-env-platform (ubuntu-latest, 3.13.1)` 이 실패했는데도 develop fast-forward push 가 받아들여졌다.
  실패 원인은 시험의 시간 경주(ISSUE-633)였다.
- `ci.yml` 의 동시성은 `ci-<이벤트>-<ref>` 그룹에 `cancel-in-progress: true` 다. develop 에 연속 push 하면 앞
  실행이 취소되어, 통합이 이어지는 동안 develop 에서 끝까지 도는 실행이 없을 수 있다. `workflow_dispatch` 는
  그룹이 달라 같은 ref 의 push 실행을 멈추지 않는다.
- 마지막 CI(f18c4735)에서 `test` 가 약 8분 20초로 가장 길고, 나머지 job 은 2분 30초 안에 끝났다.

## 원인

«성공» 정의가 ruleset 의 context 목록, 검증기의 job 목록, 리뷰 경로(없음)에 따로 있다. 목록이 workflow 를
따라가지 않으면 어긋나고, 리뷰 경로는 서버 판정에만 기대는데 서버 판정이 workflow 일부만 본다.

## 해결

1. **한 정의**: workflow 에 집계 job `ci-ok` 를 둔다. `needs:` 로 모든 job 을 받고 `if: always()` 로 돌며,
   needs 중 `success` 가 아닌 것(skip 포함)이 있으면 실패한다. ruleset 은 `ci-ok` 하나를 요구한다. 그러면
   리뷰 경로로 통합해도 develop push 에서 서버가 같은 판정을 한다. `ci-ok` 는 결과 판정만 해 몇 초에 끝나고,
   가장 긴 `test` 가 이미 필수라 통합 대기 시간은 그대로다.
2. **실행 규칙**(GitHub `concurrency`: 그룹마다 실행 하나·대기 하나, 새 대기가 이전 대기를 대신한다)
   - develop·master push: 앞 실행을 끝까지 돌리고, 그동안 온 push 는 가장 최근 하나만 대기한다. 최근 SHA 는
     앞 commit 을 모두 포함하므로 합친 상태로 한 번 다시 돈다.
   - `workflow_dispatch`: 같은 ref 의 기존 실행을 멈추고 새로 돈다. develop·master push 는 돌던 수동 실행을
     취소하지 않고, 대기 중인 수동 실행은 더 최신 SHA 를 담은 push 가 대신한다.
   - `dev/**` push: 최신 head 만 의미가 있으므로 지금처럼 앞 실행을 취소한다.
   - PR·merge queue: 입력이 달라([CI 이벤트 경로](../../docs/ci-event-routing.md) «중복과 취소») 별도 그룹을 둔다.
3. **선행**: ISSUE-633 의 시험 경주를 먼저 없앤다. 그대로 두면 1 이 가끔 통합을 막는다.
4. **ruleset 갱신**: 에이전트 인증은 ruleset 쓰기에서 HTTP 403 이라(TASK-641) 저장소 관리 권한이 있는
   사용자가 required context 를 `ci-ok` 로 바꾼다. `ci-ok` 가 develop 에 들어가 성공한 뒤에 바꾼다. 먼저 바꾸면
   어떤 SHA 도 `ci-ok` 를 갖지 못해 통합이 모두 막힌다. CE CI 증거 경로는 이미 모든 job 을 요구하므로
   `ci-ok` 도 그 안에 든다.

받아들이는 한계: develop 의 중간 SHA 는 자체 develop 실행 없이 지나갈 수 있다. 각 SHA 는 작업 브랜치에서
검사되었고 합친 결과는 마지막 실행이 검사한다. 같은 SHA 를 develop 에서 다시 돌리는 중복은 남긴다.
skip 을 성공 증거로 쓰지 않는다는 문서 계약 때문에 건너뛰지 않고 합쳐서 줄인다.

## Reproduction

1. `dev/**` 작업 브랜치에 push 해 `config-env-platform` 이나 `goreleaser-snapshot` job 만 실패하고 `lint`·`test`·
   `commit-subjects` 는 성공한 SHA 를 만든다(관찰한 사례: b39ac0a0, run 47867427007).
2. 그 SHA 를 리뷰 증거로 `ce task run-finish` 해 develop 에 fast-forward push 한다.
3. develop 에 몇 분 간격으로 두 번 통합한다. 앞 develop 실행은 `cancelled` 로 끝난다.

## Expected vs Actual

- Expected: workflow 의 job 하나라도 실패한 SHA 는 어느 경로로도 develop·master 에 들어가지 못한다. 연속 develop
  push 는 돌던 실행을 끝내고 최신 SHA 로 한 번 더 돈다.
- Actual: ruleset 이 세 context 만 확인해 push 가 받아들여졌다. 연속 develop push 는 앞 실행을 취소한다.

## Completion Criteria

- [x] `ci-ok` 집계 job 이 있다 | verify: `/usr/bin/grep -q '^  ci-ok:' .github/workflows/ci.yml`
- [x] develop·master push 는 돌던 실행을 취소하지 않는다 | verify: human — ci.yml 의 concurrency 식과 cilabels 회귀 검사
- [x] ISSUE-633 이 해결되었다 | verify: human — 633 카드의 결과 절(`tasks/_archive/issue/633-…`)
- [ ] master ruleset(`require-ci`)이 `ci-ok` 를 요구한다 | verify: human — 사용자 적용 뒤 `GET /repos/ScriptonBasestar/dva/rulesets/25476604` 관찰을 docs/ci-required-checks.md 에 기록

## 진행 (2026-12-08)

- 3(선행): ISSUE-633 을 고쳐 develop `88154423` 에 통합했다.
- 1·2: `ci-ok` job, 동시성 식, cilabels 회귀 검사, CE CI 증거 정책의 `requiredJobs` 를 이 card 의 작업
  브랜치에서 바꿨다. 첫 branch CI(`611f7691`)에서 `ci-ok` 가 다른 job 과 함께 성공했다. ruleset 관찰 기록은
  크기 상한 때문에 [필수 검사 ruleset 관찰](../../docs/ci-required-checks.md)로 옮겼다.
- 4 가 남는다: develop 에서 `ci-ok` 가 성공한 뒤 사용자가 ruleset 을 바꾸고, 그 관찰을 기록하면 닫는다.

## 진행 (2027-01-03)

- 4 를 master 로 한정한다. develop 은 PR 없이 직접 통합하며 작업 브랜치 push 는 `ci-ok` 를 만들지 않으므로
  develop 에 `ci-ok` 를 요구하면 통합이 막힌다([develop 통합](../../docs/ci-event-routing.md#develop-통합)).
