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
