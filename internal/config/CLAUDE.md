# internal/config — DVA Configuration

`dva.yml` 파싱·병합·검증 담당. 모든 설정 타입 정의.

## Core Types

[config.go](config.go)의 `Config`와 `PlanConfig`, [lifecycle.go](lifecycle.go)의
`LifecycleEntry`, [environment.go](environment.go)의 `Environment`를 참조한다.
이전 선언을 변환할 때는 [마이그레이션](../../docs/42-migration-and-compatibility.md)과
[migrate.go](migrate.go)를 확인한다.

## Plugin Resolution

러너 선언과 호환 경로는 [lifecycle.go](lifecycle.go)의 `GetRunnerConfig`와
`ResolvePluginFromName`에서 확인한다. 실행 계획의 선택 규칙은
[계획 해석](../../docs/31-execution-plan-resolution.md)을 따른다.

## Merge and Validation

[병합 규칙](../../docs/30-config-merge-semantics.md)과 [merge.go](merge.go)를 함께 본다.
[스키마 검사](validate_schema.go), [의미 검증](validate.go), [진단](validate_warnings.go)의
각 책임을 확인한다.

## Reserved Commands (reserved.go)

`IsReservedCommand(name)` — `interaction:` 키가 내장 커맨드와 충돌하는지 확인.
`cli/root.go`의 동적 커맨드 등록에서 사용.

## env_file Handling (envfile.go)

[envfile.go](envfile.go)에서 입력 정규화, CI 대상 선택과 dotenv 파싱을 확인한다.
환경별 적용 순서는 [사용자 레퍼런스](../../USAGE.md)를 따른다.
