# 대체된 선택 검사 조회

같은 검증 범위에서 A를 B로, B를 C로 대체했다면 `dva ci queue result A --json`으로 C의 상태를
조회한다. 원래 요청은 `cancelled`로 보존한다. 대체 결과는 버전 4이며 `replacement_chain`은
A부터 순서대로 나열한다. `resolved_request_id`와 `resolved_head`는 실제 대상이다.

| effective_result | 의미 | 종료 코드 |
|---|---|---|
| pending, running | 후속 요청 대기 또는 실행 중 | 2 |
| pass | 후속 표준 검사의 전체 범위 성공과 충족 확인 | 0 |
| fail | 후속 실패 영수증 확인 | 0 |
| unresolved | 연결, 조상 관계, 범위 또는 증거 확인 불가 | 2 |

종료 코드 0은 결과를 확인했다는 뜻이다. 선택 검사 충족은 `satisfied`로 확인한다.
`evidence`의 ID와 바인딩은 후속 요청에만 적용한다. 이전 SHA 자체의 성공으로 기록하지 않는다.
`--standard`와 `--diagnostics`는 직접 증거만 제공한다. 원본의 직접 증거가 없으면 종료 코드 2다.

`show`와 `explain`의 `resolution`도 같은 판정을 사용한다. `summary`의
`superseded_effective_results`는 이 판정의 집계다. 조회 예산을 넘긴 건은 `not_evaluated`로 분리한다.
보존 기한은 마지막 요청까지 고려한다. 저장된 연결이 없거나 영수증을 잃으면 성공을 추정하지 않는다.
같은 선택 검사를 다시 제출하면 검증된 후속 결과를 반환한다. 직접 재검사는 기존 재실행 규칙을 따른다.
