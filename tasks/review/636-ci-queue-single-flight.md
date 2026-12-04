---
id: TASK-636
title: "ci: let dva ci wait its turn and share identical runs (--queue)"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
created: 2026-12-04
---

## Summary

사용자는 2026-12-04 대화에서 두 가지를 정했다. 세션의 에이전트가 테스트를 dva를 통해 대기열로 직접
실행할 수 있어야 하고, 같은 `dva ci` 요청이 여러 세션(예: 5개)에서 겹치면 한 번만 실행해 모든 요청이
결과를 받아야 한다.

지금 `dva ci`는 root 락이 잡혀 있으면 기다리지 않고 `busy`로 끝난다(`docs/53-ci-profiles.md`, «숨은 큐나
자동 재시도는 없다»). 그래서 여러 세션이 같은 검사를 부르면 하나만 돌고 나머지는 실패하거나, 각자 다시
시도해 같은 검사를 여러 번 돈다.

TASK-635(요청 기록과 host 창 drain)와의 구분: 635는 에이전트가 요청만 남기고 기다리지 않으며 drain이
나중에 돌린다. 이 카드는 호출한 세션이 그 자리에서 결과를 기다려 받는 동기 경로다. 둘 다 같은 host
admission 정책의 heavy 슬롯으로 입장한다.

### 변경

- `dva ci <profile> --queue <wait>`를 더한다(`internal/cli/ci.go`). 플래그가 없으면 동작이 바뀌지 않는다.
- `cirun.RunQueued`(`internal/cirun/queue.go`)가 `Run` 바깥을 감싼다.
  - 거절: `<wait>` ≤ 0, 프로필 `admission` 없음, `DVA_RESOURCE_POLICY` 없음, nested(부모 run 환경),
    composition child. `--lookup`·`--dry-run`·`--plan`·`--static-only`와 같이 쓸 수 없다.
  - flight 키: 정규화한 root, receipt 디렉터리, 프로필 이름, 해석된 프로필 JSON, subproject, fresh,
    실행 전 Git 입력 digest. 키별 flock을 `lockDirectory` 아래에 둔다.
  - leader는 기록을 `pending`으로 쓰고, `Run`이 최종 receipt를 쓴 뒤 `succeeded`·`failed`이면 `done <id>`로
    바꾼 다음 락을 놓는다.
  - 기다린 요청은 `done <id>`이고 receipt의 root·프로필·subproject·fresh가 같고, 상태가 succeeded/failed이며,
    attestation의 전후 digest와 받는 시점에 다시 잰 digest가 모두 같을 때만 그 결과를 받는다(joined). 아니면
    직접 실행한다. joined는 leader의 report와 같은 종료 결과를 돌려주고 receipt를 쓰지 않는다.
  - leader만 root별 queue flock을 잡고 `Run`을 부른다. 그래서 대기 중에 host lease를 쥐지 않는다. 대기열
    밖 실행이 root·`locks` 락을 잡아 `busy`가 나면 대기 예산 안에서 다시 시도한다. `nested`·
    `composition_child`는 그대로 즉시 오류다.
  - `<wait>`는 대기열에서 보낸 시간만 제한한다. 프로필 timeout과 admission `wait_timeout`은 그대로다.
- `Report.Queue`(`queue.role`: leader/joined, `queue.waited`)는 명령 출력에만 있고 receipt에는 쓰지 않는다.
- 문서: `docs/ci-queue.md`(새 문서), `docs/53-ci-profiles.md` busy 문단, `docs/README.md` 색인, CHANGELOG.

### 시나리오 대응

| 상황 | 결과 |
|------|------|
| 같은 root·입력·프로필 요청 5개 | 실행 1회, 다섯 요청이 같은 run ID·결과 |
| 서로 다른 worktree, 같은 내용 | root가 달라 공유하지 않는다. heavy 슬롯이 순서를 정하고 저장소 범위 재사용 step은 공유 캐시를 쓴다 |
| 같은 root, 입력 변경 | 키가 달라 차례로 각각 실행 |
| leader가 죽거나 timeout·취소 | 기다리던 요청이 직접 실행 |

### 후속(이 카드 범위 밖)

- devenv: ADR-0011의 부분 대체 ADR과 가드(`guard_test_runners`·`guard_check_budget`)가 `dva ci <profile>
  --queue`를 허용하도록 바꾼다. 이 기능이 든 dva 릴리스 설치 뒤에 한다.
- ce-agent-kit: 절차와 gate 증거 안내를 갱신한다.

### 검증 계획

- 구현 세션: `make build`, `make lint`, `make doc-check`, `go vet ./internal/cirun/ ./internal/cli/`.
- 시험: `go test ./internal/cirun/ -run 'RunQueued|JoinFlight'`와 `go test ./internal/cli/`. 이 작업 한정으로
  사용자가 실행을 허가했다(2026-12-04, devenv ADR-0011 §4 사용자 직접 지시 예외).
- 실행 결과(2026-12-04): 위 두 명령 통과, `-race` 통과. 부하 30–41(20코어)에서 `./internal/cirun/`
  전체 실행이 벽시계 시험(HostBridge·HostSlot·reuse probe timeout)에서 간헐 실패했다. 각각 단독
  실행은 통과하고 `-skip 'RunQueued|JoinFlight'`에서도 같은 실패가 나므로 이 변경 전부터 있던 것이다.
- 리뷰: 독립 리뷰는 Grok 4.7 다른 세션(사용자 호출 승인 2026-12-04).

## Completion Criteria

- [ ] `--queue` 플래그가 있다 | verify: `grep -q 'DurationVar(&ciQueue, "queue"' internal/cli/ci.go`
- [ ] 대기열 진입 조건 거절이 구현된다 | verify: `grep -q 'requires profile %q to declare admission' internal/cirun/queue.go`
- [ ] joined는 succeeded/failed만 받는다 | verify: `grep -q 'status == "succeeded" || status == "failed"' internal/cirun/queue.go`
- [ ] 받는 시점에 입력 digest를 다시 잰다 | verify: `grep -q 'now.Before != r.Attestation.Before' internal/cirun/queue.go`
- [ ] 대기열 문서와 색인이 있다 | verify: `grep -q '(ci-queue.md)' docs/README.md`
- [ ] busy 문단이 `--queue`를 가리킨다 | verify: `grep -q 'ci-queue.md' docs/53-ci-profiles.md`
- [ ] CHANGELOG에 적힌다 | verify: `grep -q 'dva ci <profile> --queue <wait>' CHANGELOG.md`
- [x] observed 2026-12-04 (8개 시험 통과, -race 통과) 같은 요청 5개가 실행 1회와 같은 결과를 받고, 실패도 공유하고, 대기열 밖 root 점유를 기다리고, 예산 초과는 그 요청만 끝나고, `pending`·입력 변경이면 다시 실행하고, 거절 조건이 실행하지 않는다 | verify: human — `go test ./internal/cirun/ -run 'RunQueued|JoinFlight'` 실행 기록을 확인한다
