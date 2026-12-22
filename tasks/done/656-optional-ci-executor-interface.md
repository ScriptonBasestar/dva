---
id: TASK-656
title: "선택형 CI executor 인터페이스"
type: feature
priority: P2
status: done
quality-review: pass
quality-reviewed-at: 2026-12-23
quality-review-evidence: "Independent R3 review PASS on develop 086adffb. Executor tests passed without skips in GitHub Actions runs 50709647679 (00a072fe) and 51095003926 (086adffb)."
created: 2026-12-20
---

## Summary

외부 실행 조정기가 기존 CI 큐를 선택적으로 사용할 수 있도록 [실행기 설계](../../docs/490-executor-interface.md)를 구현한다. 선행 조건은 공개적으로 소비 가능한 공통 실행기 계약의 확정과 적합성 사례다. 구현은 DVA의 큐와 결과 소유권 및 독립 CLI 사용을 유지한다.

## Completion Criteria

- [x] 등록된 실행기가 CI 요청, 조회, 재실행을 기존 큐 계약에 따라 처리한다 | verify: human — 제출과 조회 및 재실행 사례를 검토한다
- [x] 불명확한 실행 결과와 중복 요청에서 새 실행을 추측하지 않는다 | verify: human — 중단 및 중복 사례를 검토한다

## 구현과 검증

- executor-v1 1.0.0의 비동기 큐 작업을 독립 실행 파일로 제공한다. 설치자가 등록한
  단일 대상과 프로필만 받으며 CLI와 동일한 입력 검사, 요청 잠금과 중복·재실행 한도를 쓴다.
- `TestExecutorQueueLifecycle`은 임시 Git 저장소에서 등록 정보, 검증, 접수, 조회,
  중복 합류와 실패 후 재실행을 비교한다. 원본 영수증이 없을 때 성공을 거부한다.
  `TestExecutorUncertainResultNeverResubmits`는 미확정과 원본 소실,
  `TestExecutorClosedWire`는 중복 키, 다른 대상과 미등록 필드를 다룬다.
- 선택 빌드와 정적 검사로 컴파일과 의존 방향을 확인했다. 큐 동작 테스트는 변경
  패키지를 선택하는 원격 검사 대상이다. 설치 시 실서비스 대상은 등록하지 않는다.
