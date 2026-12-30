# CI 실행 전 명령 분류

`dva ci queue classify --effect -- queue list --consolidation --json`은 마지막
`--` 뒤에 `ci` 다음의 인자를 받아 대상 명령을 실행하지 않고 JSON을 출력한다.
프로젝트 설정, Git 이력, 요청 저장소를 조회하지 않는다. 기존 `classify --`의
고정 커밋 제출 판정과 별도 계약이다.

```json
{"schema":"dva-ci-effect/1","effect":"read-only","args":["queue","list","--consolidation","--json"]}
```

`read-only`는 등록된 이력·로그 및 큐 조회 중 명시적으로 검토한 형식이다.
`queue-intake`는 고정 커밋 비동기 제출, `execution`은 검사 실행 가능 경로,
`queue-mutation`은 큐 변경 가능 경로다. 미지원 형식은 `unknown` 또는 보수적인
실행·변경 분류를 받는다. 분류는 인자의 실행 성격만 나타내며 성공이나 권한을 보장하지 않는다.
소비자는 종료 코드, 스키마, 인자 배열과 순서를 대조하고 확인되지 않은 응답으로 권한을 넓히지 않는다.
