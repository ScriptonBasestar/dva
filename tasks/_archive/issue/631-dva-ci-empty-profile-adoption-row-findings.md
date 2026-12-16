---
id: ISSUE-631
title: "Findings: dva ci empty profile argument and the stale adoption-table dev row"
type: bug
priority: P2
status: done
severity: low
ownership: local
discovered-in: "TASK-644/TASK-646 review; run dev/claude/mst/fix/dva-doccheck-command-grep"
discovered-at: 2026-12-07
created: 2026-12-07
resolution: fixed
resolved-at: 2026-12-16T10:48:25Z
resolution-summary: "Resolved as fixed."
---

## Summary

TASK-644(`dva ci` 기본 프로필 `dev`)과 TASK-646(`dev` 를 정적 검사로 줄이고 시험을 `affected` 로 옮김)을
다루는 동안 범위 밖이라 고치지 않은 결함 두 가지(F1, F2)를 모은다. 둘 다 그 작업 전부터 있던 것이며, 이
카드를 올린 실행(`dev/claude/mst/fix/dva-doccheck-command-grep`)은 둘을 고치지 않는다.

## 소유권 — 이 저장소

F1 은 이 저장소의 CLI 코드, F2 는 이 저장소의 문서다. `ce` 에는 올리지 않는다.

## 발견 사항

### F1. `dva ci ""` 가 기본 프로필을 쓰지 않고 이름이 필요하다는 오류로 끝난다 (결함)

- `internal/cli/ci.go:145-148` 은 인자가 없을 때만 `config.DefaultCIProfileName`(`dev`)을 쓰고, 인자가
  있으면 빈 문자열이라도 그대로 프로필 이름으로 넘긴다.
- 프로필 해석 `ResolveCIProfile`(`internal/config/ci.go:133-136`)은 빈 이름을 `dev` 로 바꿔 `dev` 프로필을
  돌려주지만, 실행 옵션에는 빈 `name` 이 그대로 들어간다(`internal/cli/ci.go:162`
  `cirun.Options{… ProfileName: name …}`). 그래서 명시한 빈 인자(`dva ci ""`)는 `ci profile name is
  required`(`internal/cirun/cirun.go:35-36`)로 실패한다. 해석과 실행이 서로 다른 이름을 쓰고, 인자를
  생략한 경우와 결과가 다르며, 메시지는 기본값이 있다는 사실과 맞지 않는다.
- TASK-644 이전부터 있던 동작이며 TASK-644 가 바꾸지 않았다. 이 실행에서 명령을 다시 돌려 재현하지는
  않았다(코드 경로로 확인).
- 정할 것: 빈 인자를 기본값으로 볼지, 빈 이름을 CLI 에서 더 분명한 메시지로 거절할지.

### F2. `docs/ci-lifecycle-adoption.md:49` 가 `dev` 프로필이 영향 패키지 시험을 돈다고 적는다 (문서 결함)

- 그 표는 TASK-608 의 기준 revision `a19ee6569d172dd2fba41236368965ba36dc0e17` 에 고정된 관찰이다
  (`docs/ci-lifecycle-adoption.md:44`). 49 줄의 «편집 중» 행은 `dva.yml` 의 `dev` 가 `DVA_BASE` 로 영향
  패키지를 고른다고 적는다.
- TASK-646 뒤 `dev` 는 정적 검사만 돌고(`dva.yml:102` «Static edit-loop checks (no tests)»), 영향
  패키지 시험은 `affected` 프로필(`dva.yml:148-155`)에 있다. 그 행만 읽으면 지금의 `dev` 를 잘못 안다.
- 정할 것: 행의 문구를 지금 상태로 고칠지, 기준 revision 의 역사적 관찰임을 행에 주석으로 남기고
  지금의 위치(`affected`)를 덧붙일지.

## Reproduction

1. F1: `dva ci ""` 를 실행한다. 인자를 생략한 `dva ci` 와 달리 `ci profile name is required` 로 끝난다.
2. F2: `docs/ci-lifecycle-adoption.md:49` 와 `dva.yml` 의 `dev`·`affected` 프로필을 비교한다.

## Expected vs Actual

- F1 Expected: 빈 프로필 인자는 `dev` 기본값을 쓰거나, 빈 이름이라는 점을 분명히 밝히는 메시지로 거절된다.
- F1 Actual: `ci profile name is required` 로 실패한다.
- F2 Expected: 표의 «편집 중» 행이 지금의 `dev`(정적)·`affected`(시험) 구분과 맞거나 역사적 관찰임이 드러난다.
- F2 Actual: 행이 `dev` 가 `DVA_BASE` 로 영향 패키지 시험을 고른다고 적는다.

## Completion Criteria

- [x] F1: `dva ci ""` 가 `dev` 기본값을 쓰거나 빈 프로필 이름을 분명한 메시지로 거절한다 | verify: human — `internal/cli/ci.go` 의 프로필 이름 처리와 그 시험을 확인한다
- [x] F2: `docs/ci-lifecycle-adoption.md` 의 «편집 중» 행이 지금의 `dev`(정적)·`affected`(시험) 구분과 맞거나 기준 revision 의 역사적 관찰임을 밝힌다 | verify: human — 그 행과 `dva.yml` 의 `dev`·`affected` 프로필을 비교한다

## 확인 근거

- F1은 `internal/cli/ci.go`의 명시적 공백 검사와 `internal/cli/ci_test.go`의 직접 CLI 시험으로 확인한다.
- F2는 [현행 계약과 TASK-608 당시 관찰](../../../docs/ci-lifecycle-adoption.md)을 분리했다.

## Resolution evidence

- F1: `TestCIRejectsExplicitBlankProfileName` verifies that a whitespace-only explicit profile is rejected with `CI profile must not be blank`; implementation is in `internal/cli/ci.go`.
- F2: `docs/ci-lifecycle-adoption.md` separates the historical TASK-608 observation from the current contract.
- Candidate `e567570850b6c0034a85969fdb76e3fa451a5570` passed Develop checks, run [49778539383](https://github.com/ScriptonBasestar/dva/actions/runs/49778539383).
