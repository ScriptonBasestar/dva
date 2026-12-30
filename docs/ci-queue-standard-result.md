# 비동기 요청의 표준 CI 증거

`dva ci queue result <요청 ID> --standard --json`은 버전 3 응답을 선택한다.
같은 잠금 안에서 요청과 종료 영수증을 대조한 뒤 유효한 표준 CI 필드가 기록된
경우에만 `standard` 객체에 `contract`, `contract_revision`, `entrypoint`,
`scope`, `satisfied`를 제공한다. 과거 영수증이나 선택 프로필의 응답에는
객체가 없다. 원본 영수증이나 작업 경로는 노출하지 않는다.

`attempt_id`는 검증된 영수증 ID이고 `outcome`은 그 영수증의 succeeded 또는
failed다. `satisfied: true`는 전체 범위의 성공한 표준 진입점을 의미하며,
미완료·실패한 요청을 성공으로 추정하지 않는다. 다른 커밋의 결과를 재사용하지
않도록 [요청 binding](ci-queue-observations.md#한-요청의-종료-결과-확인)도 확인한다.

기본 버전 1과 `--diagnostics` 버전 2는 바뀌지 않으며, `--standard`와
`--diagnostics`는 함께 사용할 수 없다.

## 통합 전 성공 판정

검증기는 먼저 `dva ci queue show <요청 ID> --with-binding --json`에서 저장소와
하위 프로젝트, 후보 SHA, 기준 SHA, 프로필을 신뢰하는 대상 정책과 대조한다.
모두 일치하면 **그 응답의** `binding`을 다음 명령에 전달한다.

```sh
dva ci queue result "$id" --require-standard-pass "$binding" --json
```

종료 코드 0은 같은 요청의 직접 영수증이 현재 표준 계약 리비전에서
`succeeded`, 전체 범위, `satisfied: true`를 충족한다는 뜻이다. 성공 응답은 버전 3이다.
요청이 바뀌거나 표준 성공 조건이 빠지면 종료 코드 2로 거절한다. 대체 요청을 따라가지 않는다.
저장소 오류는 종료 코드 5다. 이 옵션은 단독으로 사용한다. 요청 비교값만으로
실행 장비의 신뢰나 보호된 원격 작업의 성공을 입증할 수 없다.

## 비동기 큐 전용 프로필

외부 검증기를 기존 `steps[].run`으로 선언하고 프로필에 `queue_only: true`를 지정하면
DVA CLI는 커밋을 고정하는 비동기 접수만 허용한다. 직접 실행, 단계 선택 실행과
`--queue --wait`는 거절한다. `--plan --json`의 `profile.queue_only`와
`dispatch.execution_location`(`queue`)으로 확인한다. `--lookup`과 `--dry-run`은 허용한다.
`admission`이 필요하고 `external_git_inputs`와 함께 쓸 수 없다. 병합할 때 한 곳에서
활성화하면 다른 설정에서 해제할 수 없다.

특정 후보와 기준을 검증할 때는 `queue_base_required: true`를 함께 선언하고
`dva ci integrate --queue --head "$candidate" --base "$target" --queue-purpose required --policy all`
처럼 요청한다. 접수 후에는 위의 표준 CI 증거를 확인한다.
이 설정은 외부 프로그램 자체의 직접 호출을 차단하지 않는다. 통합 정책은 허용하는 증거를
별도로 검증해야 한다. 이미 원격 스케줄러가 소유하는 작업에는 별도 프로필을 사용한다.
