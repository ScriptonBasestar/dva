# CI 실행 전 명령 분류

`dva ci queue classify --effect -- queue list --consolidation --json`은 마지막
`--` 뒤에 `ci` 다음의 인자를 받아 대상 명령을 실행하지 않고 JSON을 출력한다.
프로젝트 설정, Git 이력, 요청 저장소를 조회하지 않는다. 기존 `classify --`의
고정 커밋 제출 판정과 별도 계약이다.

```json
{"schema":"dva-ci-effect/1","effect":"read-only","args":["queue","list","--consolidation","--json"]}
```

`read-only`는 `--budget push --json` 같은 이벤트 예산 조회와 등록된 상태·이력·로그 및 큐 조회 중 명시적으로 검토한 형식이다.
`queue-intake`는 고정 커밋 비동기 제출과 [통합 검사 경로 선택](ci-route.md), `execution`은 검사 실행 가능 경로,
`queue-mutation`은 큐 변경 가능 경로다. 미지원 형식은 `unknown` 또는 보수적인
실행·변경 분류를 받는다. 분류는 인자의 실행 성격만 나타내며 성공이나 권한을 보장하지 않는다.
소비자는 종료 코드, 스키마, 인자 배열과 순서를 대조하고 확인되지 않은 응답으로 권한을 넓히지 않는다.

이력·상태·로그와 큐 조회에는 필터와 ID 뒤에 JSON 형식(`-o json`, `--output json`),
정보량(`--summary` 또는 `--full`), 배치(`--compact` 또는 `--pretty`), 로그 수준
(`--quiet` 또는 `--verbose`)을 각각 한 번 지정할 수 있다. `--json`과 `--llm`도 지원한다.
`history --timing-summary`는 소요 시간 집계이므로 `--full`과 함께 쓸 수 있다.
`--summary`는 정보량만 선택한다. 조회 한도 `--limit`과 요약 표시 한도 `--max-rows`를 구분한다.
`queue show --with-binding`은 명시적인 전체 JSON이 필요하다.
`queue window --class heavy --execution-timeout 30m --compact`는 한 줄만 지원한다.
출력 옵션은 제출·실행·변경 명령의 분류를 조회로 바꾸지 않는다.

대기 중인 선택 요청의 대체는 두 가지로 구분한다.

- `queue-supersede-pending`은 `queue supersede --keep <요청 ID> [--json]`이다.
- `queue-supersede-refresh`는 `queue supersede --keep <요청 ID> --refresh-target [--json]`이다.
  대체 전에 origin을 확인하고 현재 복제본의 원격 추적 참조를 fast-forward할 수 있다.

두 형식 모두 단독 변경 명령이다. 실행 중단 옵션, 중복 옵션, 잘못된 ID 등은 이 두 분류를
받지 않는다. 기존 소비자는 인식하지 못하는 분류를 거부해야 한다.

## 실행 상태 조회

`dva ci queue classify --effect -- status --active-only --root /work/app --json`은
`read-only`다. `status` 단독 조회와 반복 가능한 절대 경로 `--root`·`--root=경로`를
지원한다. `--active-only`와 `--delta`는 각각 루트가 필요하며 함께 사용할 수 없다.
`--json`과 두 모드 플래그는 각각 한 번만 허용한다. 잘못된 조합은 `unknown`이다.
분류는 표준 입력이나 상태 저장소를 읽지 않는다. 실제 `--active-only` 조회는
종료 영수증의 파일 식별 정보를 캐시할 수 있으며 검사를 시작하지 않는다.
