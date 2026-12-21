---
id: TASK-657
title: "DVA 장비 간 검증 합류와 로컬 큐 결과 동기화"
type: feature
priority: P1
origin-key: "federation-ci-v1"
status: doing
created: 2026-12-21
---

## Summary

DVA와 Pipechain, GitLab CI가 저장소·후보·기준·프로필·환경·정책별 실행권을 공유한다. 신뢰한 실행자의 증빙만 수락하고 실패와 성공을 각 대기열에 전파한다. 원격 장비 선택, 취소 분리, 오프라인 복구, 로컬 전용 호환성을 포함한다.

## Completion Criteria

- [ ] GitLab CI, Pipechain 및 다른 장비에서 동일한 검증이 실행 중이면 합류하고 재접속 후에도 검증된 결과를 각 요청에 반영한다 | verify: human — 동시 요청 10건의 실행 ID와 서명된 결과를 대조한다
- [ ] 연결 단절 시 중복 실행을 막고 실제 종료를 확인한 뒤에만 재배정한다 | verify: human — 장비 단절과 복구 전후의 실행 이력을 대조한다
