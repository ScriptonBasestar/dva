# 대체된 검사 조회

같은 검증 범위에서 A를 B로, B를 C로 대체했다면 `dva ci queue result A --json`으로 C의 상태를
조회한다. 원래 요청은 `cancelled`로 보존한다. 대체 결과는 버전 4이며 `replacement_chain`은
A부터 순서대로 나열한다. `resolved_request_id`와 `resolved_head`는 실제 대상이다.

| effective_result | 의미 | 종료 코드 |
|---|---|---|
| pending, running | 후속 요청 대기 또는 실행 중 | 2 |
| pass | 후속 검사 성공과 검증 의무 충족 확인 | 0 |
| fail | 후속 실패 영수증 확인 | 0 |
| unresolved | 연결, 조상 관계, 범위 또는 증거 확인 불가 | 2 |

종료 코드 0은 결과를 확인했다는 뜻이다. 의무 충족은 `satisfied`로 확인한다.
`evidence`의 ID와 바인딩은 후속 요청에만 적용한다. 이전 SHA 자체의 성공으로 기록하지 않는다.
`--standard`와 `--diagnostics`는 직접 증거만 제공한다. 원본의 직접 증거가 없으면 종료 코드 2다.

[이전 가능한 필수 검사](ci-queue-purpose.md)와 새 로컬 `latest-pending` 선택 검사는 후속 영수증의 프로필 지문도 대조한다.
표준 계약은 전체 범위 성공과 충족을 요구한다. 비표준 프로필은 성공한 단계만 있는 영수증을 요구한다.

`show`와 `explain`의 `resolution`도 같은 판정을 사용한다. `summary`의
`superseded_effective_results`는 이 판정의 집계다. 조회 예산을 넘긴 건은 `not_evaluated`로 분리한다.
보존 기한은 마지막 요청까지 고려한다. 저장된 연결이 없거나 영수증을 잃으면 성공을 추정하지 않는다.
같은 선택 검사를 다시 제출하면 검증된 후속 결과를 반환한다. 직접 재검사는 기존 재실행 규칙을 따른다.

## 필수 검증을 새 후보로 이전하기

[기본 정책](ci-queue-backlog.md)은 별도 설정 없이 후속 후보를 허용한다.
예를 들어 `dva ci coverage --queue --head <SHA> --base <BASE> --queue-purpose required`로 제출한다.
특정 커밋 자체가 필수인 푸시·배포 검사는 `--policy all`로 고정한다.
프로필의 필수 검사 전체를 고정하려면 `queue_required_policy: all`을 쓴다.
기존 요청, 사용자 지정, 실행·재시도 이력이나 별도 합류 의무가 있는 요청은 그대로 둔다.
현재 HEAD와 명시한 SHA 모두 로컬 요청끼리만 이전한다. 실행 중인 검사를 중단하지 않는다.
이전 허용 요청은 자기 ID에 연결된 영수증이 필요해 동기 실행의 영수증으로 끝내지 않는다.

같은 브랜치의 후속 후보를 제출하거나 `ci.queue_target`의 로컬 추적 참조를 갱신하고
통합 후보를 같은 정책으로 제출한다. 프로필 정의, 계약, 기준 커밋과 환경 입력이 일치해야 한다.
비교 범위가 있는 검사는 `queue_base_required: true`와 고정한 `--base`를 사용한다.
조상 관계가 없으면 양쪽이 단일 부모 커밋이고 새 부모가 기존 부모를 포함하며 변경 경로,
파일 모드와 전후 객체 ID가 모두 같은 경우에만 리베이스로 인정한다.
이전 키로 후속 결과를 확인한다. [대기 한도](ci-queue-capacity.md)로
거절된 새 의무는 접수되지 않았으므로 통합 후보의 검사 목록에 남긴다.
