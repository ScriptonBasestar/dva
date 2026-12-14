# CI 실행 영수증의 설정과 대기 시간

실행 receipt의 선택적 `provenance` 버전 1은 root에 상대적인 주 설정 파일명
`config_path`, 해석된 프로필의 SHA-256 `profile_sha256`, 실행 경로
`trigger`, 적용된 프로필 제한 `execution_timeout`과 입장 대기 제한
`admission_wait_timeout`을 기록한다. 빈 제한은 명시하지 않는다. 지문은 설정
파일 바이트 전체가 아닌 해석된 프로필의 JSON 해시이며 환경변수 값을 담지 않는다.
외부 deadline은 기존 `external_deadline`에서 확인한다. 요청 ID는 기존
`request.id`를 쓴다. `direct`, `queue_wait`, `queue_drain`을 구분하며,
직접 실행에서 호출자가 `DVA_CI_TRIGGER=scheduled`를 지정하면 `scheduled`로
기록한다. 이는 참고용 호출자 주장으로 실행 주체의 신원 증명이 아니다. 대기열
실행 경로가 항상 이 값보다 우선한다. 과거 receipt에 provenance가 없으면
해당 정보는 알 수 없다.

`admission.wait_duration`은 자원 lease 대기 시간이다. 장비 상태 판정을 기다린
경우 `admission.device_wait_duration`은 별도로 기록하며 장비 대기 중 제한 시간이
끝나더라도 보존한다. 두 값은 목적이 다르며 필드가 없으면 0으로 해석하지 않는다.
대기열 처리기가 이미 획득한 lease를 넘긴 경우의 대기 시간은 처리기 기록을 확인한다.
