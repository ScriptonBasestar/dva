# 현재 저장소의 비동기 CI 결과 조회

`dva ci queue list --followups --json`은 현재 Git 복제본에 속한 보존 요청을 접수순으로
반환한다. Git 공통 디렉터리를 기준으로 연결된 작업 트리를 함께 조회한다. 제출한 작업 트리를
지운 뒤에도 요청이 남아 있으면 조회할 수 있다. 별도 복제본은 같은 커밋이어도 제외한다.

응답은 `schema_version` 1과 `requests` 배열이다. 보존 요청이 없으면 빈 배열을 반환한다.
각 항목에는 다음 일곱 필드만 있다.

- `request_id`, `head`, `profile`은 요청 ID, 전체 커밋 SHA, 프로필이다.
- `requested_at`은 UTC 접수 시각이다. `state`는 저장한 요청 상태다.
- `binding`은 현재 계정이 소유한 요청 레코드의 SHA-256이다. 같은 ID라도 상태가 바뀌면
  값이 달라진다. 조회 시점의 비교값으로만 사용한다.
- `outcome`은 아래 표에 따라 분류한다.

| 요청 상태 | outcome | 판정 |
| --- | --- | --- |
| `pending`, `running` | 빈 문자열 | 실행 대기 또는 진행 중 |
| `pass`, `fail` | `succeeded`, `failed` | 해당 요청의 직접 영수증을 검증한 결과 |
| `cancelled` | `canceled`, `superseded` | 취소 또는 유효한 후속 요청 ID가 있는 대체 |
| `unknown`, `skipped`, 증거 불충분 | `unavailable` | 결과 미확인 |

[단독 실행 결과 조회](ci-queue-observations.md#한-요청의-종료-결과-확인)와 같은 방식으로
요청과 영수증을 대조한다. 대체된 요청에 후속 실행 결과를 옮기지 않는다. 조회 성공은
종료 코드 0이며, 각 검사의 성패는 `outcome`으로 확인한다. Git 공통 디렉터리 또는 요청
저장소를 읽지 못하면 5로 종료한다. 전체 JSON 출력이 필요하며 다른 목록 모드나 필터와
함께 쓸 수 없다. 조회는 보존 기간을 연장하거나 요청을 다시 실행하지 않는다.
