# CI 선언 조회와 정적 검사 provider

`dva ci <profile> --plan --json`은 프로젝트 CI 선언을 `dva-ci-plan/1` JSON으로
조회한다. 환경 파일, 조건, 재사용 probe, 검사 명령과 CI 감독자를 실행하지 않으며
단계 환경 값은 `[redacted]`로 표시한다. 모듈·override와 로컬 CI 예산 정책은 읽는다.
`budget_kind`는 예산 조회에 쓰는 kind와 그 출처(`project`, `name`, 없으면 빈 값)를
보인다([예산 상속](ci-budget.md)).
결과는 조회 시점의 선언이며 안전성 판정이나 이후 실행의 입력 일치 증거가 아니다.
기존 `--dry-run`은 실행 환경을 반영한 미리보기이고 `--lookup`은 재사용 조회다.

`dva ci commit --static-only --plan --json`과 `dva ci commit --static-only --json`은
프로젝트 CI 선언을 읽지 않고 호스트가 등록한 단일 정적 검사 provider를 호출한다.
등록은 OS 계정 홈의 `.config/dva/static-provider.json`에 schema
`dva-static-provider-registration/1`, `executable`, `sha256`을 둔다. 실행 파일은
호스트 CLI 설치 디렉터리 `.local/share/ce/bin`에 있어야 한다. DVA는 고정된 해시로
검증한 복사본을 실행하며 `DVA_BASE`와 HEAD를 commit ID로 전달한다. provider는 checkout
신원, 작업 트리, 스냅샷, 검사 도구와 선택 기준을 검증해야 한다. 등록이나 provider가
없거나 결과가 불일치하면 거부한다.

provider는 `plan|execute --checkout <절대경로> --base <commit> --head <commit> --workspace <절대경로> --json`
인자를 받고 `dva-static-provider/1` JSON을 반환한다. 결과의 `checks`, `skipped_checks`,
`full_required`, `eligible`, `reason_code`는 선택된 검사와 남은 범위를 나타낸다.
execute는 같은 스냅샷에서 새로 계획하고 실행한다. 실행 시간 예산은 최대 2분이며,
실행 영수증은 호스트 상태의 `ci-static`에 별도로 기록한다. 정적 검사 통과는 일반
commit 또는 full 통과가 아니다.

provider는 DVA가 만든 workspace 안에 임시 스냅샷을 둔다. DVA는 프로세스 그룹이 끝난
후 이 디렉터리를 회수한다. DVA 자체의 비정상 종료나 그룹을 이탈한 자손의 정리는
보장하지 않는다. provider의 도구 신뢰 계약과 격리 범위는 provider 소유자가 정한다.
