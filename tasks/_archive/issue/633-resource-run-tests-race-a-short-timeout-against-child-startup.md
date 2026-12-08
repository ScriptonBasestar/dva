---
id: ISSUE-633
title: "Resource run tests race a short timeout against child startup"
type: bug
priority: P1
status: done
severity: medium
ownership: local
discovered-in: "branch CI run 47867427007 on b39ac0a0 (config-env-platform 3.13.1)"
discovered-at: 2026-12-08
created: 2026-12-08
resolution: fixed
resolved-at: 2026-12-08T01:41:58Z
resolution-summary: "Resolved as fixed."
---

## Summary

`internal/cli` 의 resource 실행 시험 두 개가 짧은 실행 timeout 과 자식 프로세스 시작을 경주시켜, 부하가 있는
runner 에서 코드 변경 없이 실패한다. ISSUE-634 의 선행 작업이다(통합 판정이 모든 job 을 요구하기 전에 없앤다).

## 소유권 — 이 저장소

두 시험과 resource 실행 코드는 이 저장소의 `internal/cli` 에 있다. Go 나 runner 의 결함이 아니라 시험이
고정 시간에 기대는 설계 문제이므로 외부에 올리지 않는다.

## 관찰 (2026-12-08)

- 같은 commit `b39ac0a0600e3d6c64b18b102e857f55460b6b8d`(문서만 바꾼 변경) 에서 작업 브랜치 push CI run
  47867427007 의 `config-env-platform (ubuntu-latest, 3.13.1)` job 이 실패했고, 같은 SHA 의 develop push CI 와
  직전 develop `db30f158` 의 CI 는 성공했다. 같은 run 의 `test` job 도 같은 패키지를 통과했다.
- `TestResourceRunTimeoutAndSignal/signal` (`internal/cli/resource_test.go:90`): `--execution-timeout 100ms` 안에
  `/bin/sh -c 'kill -TERM $$'` 가 신호를 보내지 못해 143 대신 124 로 끝났다
  (`exit=child exited 124 stderr=resource waiting class=light priority=normal`).
- `TestResourceTimeoutRecordedGrandchildGoneOrQuarantined` (`internal/cli/resource_unix_test.go:19`):
  `--execution-timeout 300ms` 가 자식 셸이 손자 PID 를 쓰기 전에 만료되어 `open …/pid: no such file or directory`.

## 원인 (코드에서 추론)

두 시험 모두 판정이 «자식이 정해진 일을 마치는 시간 < 고정 timeout» 에 달려 있다. 시간 여유는 runner 부하에
따라 사라지므로 재시도나 timeout 늘리기로는 확률만 바뀐다.

## 근본 해결 방향

- signal 사례는 timeout 을 검사하지 않는다. `--execution-timeout` 은 필수 인자라 남기되, 판정에 관여하지 않는
  안전망으로만 충분히 길게 두어 경주 자체를 없앤다(확률을 바꾸는 완화가 아니다).
- grandchild 사례는 timeout 만료 시점을 시험이 통제해야 한다. resource 실행의 timeout 타이머를 주입 가능하게
  하고(시계·타이머 seam), 시험은 PID 파일이 생긴 뒤에 만료를 일으킨다. 벽시계 sleep 으로 기다리지 않는다.
- 수정 뒤 두 시험을 `-count` 반복과 `-race` 로 branch CI 에서 확인한다.

## Reproduction

1. 부하가 있는 Linux runner 에서 `internal/cli` 의 두 시험을 실행한다(관찰한 사례: run 47867427007 의
   `config-env-platform (ubuntu-latest, 3.13.1)` job 의 Unit suite).
2. 자식 셸의 시작과 첫 동작이 100ms·300ms 실행 timeout 보다 늦으면 실패한다. 같은 SHA 의 다른 run 은 통과한다.

## Expected vs Actual

- Expected: signal 사례는 143 으로 끝나고, grandchild 사례는 timeout 뒤 PID 파일을 읽어 손자 정리를 확인한다.
- Actual: signal 사례가 124(timeout)로 끝났고, grandchild 사례는 PID 파일이 없어(`no such file or directory`) 실패했다.

## Completion Criteria

- [x] signal 사례의 timeout 이 판정에 관여하지 않는다 | verify: `/usr/bin/grep -q 'name: "signal", timeout: "1m"' internal/cli/resource_test.go`
- [x] 실행 timeout 의 만료 시점을 시험이 정한다 | verify: `/usr/bin/grep -q 'resourceExecutionContext(ctx, execution)' internal/cli/resource.go`
- [x] 두 시험이 branch CI 에서 통과한다 | verify: human — 수정 head 의 branch CI run 에서 `test`·`config-env-platform` 성공

## 결과 (2026-12-08)

- 수정 head `623c1fae` 의 branch CI run 47963446848 에서 여섯 job(`config-env-platform` 두 조합 포함)이
  모두 성공했다. 로컬에서는 테스트를 실행하지 않았다(개발 호스트 정책).
- 독립 리뷰가 timeout 사례에 남은 창을 짚었다. 부모가 약 1초 멈추면 `/bin/sleep 1` 이 먼저 정상 종료할 수
  있었다. 자식을 `/bin/sleep 60` 으로 바꿔 한도에서 죽이므로, 시간 비용 없이 그 창도 닫았다. 이 card 를
  닫는 head 의 CI 는 통합 검증이 다시 확인한다.
- 이 card 를 archive 하자 2026-11-20 에 비운 `tasks/_archive/` 가 다시 생겨, 존재할 때 150장 이상을 요구하던
  `TestArchiveFrontmatter_sweepsTheRealCorpus` 가 실패했다(run 47966165527). 다른 corpus 도달 floor 처럼 1장으로
  낮췄다. 이 시험은 크기가 아니라 도달을 판정한다.
