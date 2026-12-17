# 비동기 대기열 정책

각 CI 프로필에서 검증 의무에 맞춰 설정한다. 기존 프로필은 명시적 변경 전까지
[기존 대체 조건](ci-queue-purpose.md)을 유지한다.

```yaml
queue_policy: latest-pending
queue_priority: low
queue_debounce: 10m
queue_max_wait: 1h
```

- `latest-pending`은 실행 중인 a1을 유지하고 아직 시작하지 않은 a2~a4를 a5로 대체한다.
- `latest-only`는 실행 중인 선택 검사에도 중단을 요청한다. 중단해도 안전한 검사에만 쓴다.
- `all`은 서로 다른 커밋을 보존한다. 동일 실행 키는 항상 기존 요청과 결과를 공유한다.

새 정책과 기존 `queue_supersede_pending`은 함께 지정하지 않는다. 교체 정책의 기본 목적은
optional이다. required와 user는 교체하지 않는다. checkout과 명시한 HEAD가 현재 브랜치 끝일 때
같은 작업 트리에서 같은 브랜치의 조상끼리 묶는다. 다른 작업 트리에서는 명시적 선택 시리즈를
지정한다. 비교 기준, 환경, 프로필, 검사 범위가 다르거나 다른 의무가 합류한 요청은 보존한다.

`dva ci full --queue --policy latest-pending`처럼 요청별로 재정의할 수 있다.
`dva ci queue supersede --keep REQUEST_ID --include-running`은 같은 범위의 교체 가능한 조상만 처리한다.
실행 중단은 drain에 요청하며 정리가 끝나야 취소가 확정된다. 이미 끝난 결과는 유지한다.
취소는 성공 증거가 아니다. `--include-running` 생략 시 대기 중인 조상만 처리한다.

우선순위는 urgent, high, normal(기본), low 순이다. 대기 15분마다 한 단계 올라가며
같은 등급은 저장소별 실행 기회를 고려한다. `--priority urgent`와 `--no-debounce`는
신규 요청의 묶음 대기를 건너뛴다. 실행 창과 자원 제한은 유지한다.
마지막 변경 후 queue_debounce와 첫 요청 후 queue_max_wait 중 이른 시각부터 검사 대상이다.
두 값을 함께 지정하고 최대 대기는 24시간 이내로 설정한다. 재시도에는 묶음 대기를 적용하지 않는다.

### 집중 시간대의 비동기 heavy 검사

시간표에 `"focus_heavy_workers": 2`를 지정하면 비동기 drain은 집중 시간대에도
heavy 검사 한 건을 자원 입장 정책에 따라 처리한다. 해당 시간대에 시작된 heavy
검사의 전체 worker 수는 이 값으로 제한한다. 값은 0부터 64까지이며 생략하거나
0이면 기존 집중 시간대 heavy 차단을 유지한다. CPU 부하, 스왑 및 메모리 압력
검사는 계속 적용된다. 집중 시간대 이전에 시작한 heavy 검사는 기존 경계를 넘지
않는다. 동기 대기와 직접 실행의 시간표 동작은 바뀌지 않는다.
