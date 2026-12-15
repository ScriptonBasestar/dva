# 비동기 요청의 검증 목적과 대체 범위

`--queue-purpose required`(필수)와 `--queue-purpose user`(사용자 지정)는
프로필의 자동 만료와 대체를 막는다. `optional`은 선택 검사다. 목적을 생략하면
기존 프로필 정책을 유지한다. 생략한 과거 요청을 선택 검사로 추정하지 않는다.
접수와 목록·상세 JSON의 `queue_purpose`, `queue_series`는 최초 접수 값을 나타낸다.
실행 키는 바뀌지 않는다. 같은 키로 합류한 요청은 원래 목적과 무관하게 자동 정리하지 않는다.

`queue explain`은 대기 중인 요청의 `replacement_retention_reason`에 목적,
합류 이력, 대체 설정, 소유자 또는 실행·보류 이력 중 확인된 사유를 표시한다.
`requires_pair_verification`은 요청 자체에서 막는 사유를 찾지 못했다는 뜻이다.
새 요청과의 범위·기준·조상 관계 및 잠금 안 재검사는 별도로 필요하며 대체를
승인하거나 예약을 취소하지 않는다.

[일반적인 고정 커밋 보존 규칙](ci-queue-observations.md)에는 명시적으로 대체를 요청한 경우만 예외가 있다.
저장소가 `purpose: feedback`과 `queue_supersede_pending: true`를 함께 선언하고
호출자가 `--queue --head <전체 SHA> --queue-purpose optional --queue-series <이름>`을
함께 지정하면 같은 Git 공통 디렉터리의 다른 작업 트리에서도 같은 이름의 선택 검사끼리
대체할 수 있다. 이름은 같은 검증 의무를 공유하는 작업 단위마다 고유하게 정한다.
영문·숫자로 시작하는 1~64자의 영문·숫자·점·밑줄·하이픈만 쓰며 비밀값을 넣지 않는다.

추적 파일은 지정한 커밋과 일치해야 한다. fresh·rerun·동기 대기는 허용하지 않는다.
소유자, 프로필, 하위 프로젝트, 상대 경로, 설정 경로, 비교 기준, 객체 형식과 환경 입력이
같아야 한다. 명시한 시리즈에서만 실행 전 집중 시간대 보류를 미시도로 인정하며 그 밖의
판단 이력은 보존한다. 합류·실행 이력, 조상 관계와 잠금 안 재검사는 그대로 적용한다.
대체된 요청은 `cancelled`로 남는다. 새 기록은 `show --json`의 `superseded_by`에
바로 다음 요청 ID를 저장한다. `dva ci queue explain <요청 ID> --json`은 구기록의
정해진 취소 문구에서도 ID를 읽는다. `list --review`의 비교는 작업 트리별이다.
`summary --json`의 `retained_superseded_by_final_state`는 대체로 취소된 원래 요청마다
연결을 따라 마지막 요청의 상태를 집계한다. 연결이 끊기거나 순환하면 `unresolved`로 센다.
후속 검사가 성공해도 이전 커밋의 통과 증거로 쓸 수 없다.
