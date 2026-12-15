# DVA 자체 저장소의 commit 검사 파일럿

## 이벤트와 실행 경계

공통 단계와 증거 기준은 ce-agent-kit의 `quality.verification-workflow`가 소유한다.
DVA의 [이벤트 계약](ci-lifecycle.md)과 [프로필 선언](../dva.yml)은 각 이벤트의 실행 범위를 정한다.

| 시점 | 실행 | 보장 범위 |
|---|---|---|
| 편집 중 | 개발 피드백, 좁은 native 정적 검사 또는 `dva ci dev` | `dev`가 선언한 정적 검사에는 저장소 전체 형식·vet 검사도 포함된다. |
| 로컬 커밋 | `commit`, T1 커밋 무결성과 [메시지 훅](../.githooks/commit-msg) | 메시지 검사는 훅이 설정된 곳에서 실행한다. staged 테스트가 필요한 수동 경로는 아래의 `dva ci commit`이다. |
| 작업 브랜치 push | T2 정적 피드백, `dva ci dev` | 저장소 전용 pre-push는 미선언이고 호스트가 T2 적용을 맡는다. `dva ci affected`의 변경·역의존 테스트는 별도 실행 경로다. |
| 원격 push·PR·merge queue | [호스팅 CI](../.github/workflows/ci.yml) | 불변 후보의 native 검사 결과를 발급한다. 필수 상태 검사 적용 여부는 원격 보호 규칙에서 확인한다. |
| 작업 브랜치에서 `develop`로 통합 | `integrate`, CE `run-finish` → [대상 readiness](../.ce/readiness/check) | 대상 커밋이 선언한 게이트와 후보에 유효한 통합 증거를 사용한다. 전체 검사는 별도 실행 경로다. |
| 릴리스 브랜치로 승격 | `promote`, CE 승격 경로 | 대상이 요구한 검사·승인 증거를 후보에 연결한다. |
| 공개 릴리스 대상 확인 | `deploy`, [수동 공개 릴리스 런북](52-manual-release-runbook.md) | 승인된 커밋의 산출물과 macOS 실행 근거를 확인한다. 게시 권한은 런북의 별도 승인으로 관리한다. |

`make ci`는 `dva ci commit`으로 위임하는 호환 별칭이다. 전체 core 범위는
`dva ci core`, 전체 검증은 `dva ci full`, 같은 전체 범위의 fresh 실행은 `dva ci audit`을 사용한다.
개발 장비 에이전트는 허용된 dev·commit의 빠른 테스트를 실행할 수 있다. [공용 큐](ci-queue.md)를 참고한다. 테스트 실행 결과가 없으면
해당 검사는 미검증으로 기록한다.

## staged 입력 계약

`commit`은 Git index와 같은 작업 트리에서 실행하는 저장소 소유 검사다.
자동 snapshot·stash를 만들거나 파일을 stage하지 않는다. 다음 조건이 필요하다.

- staged 변경이 존재하고 merge conflict가 없다.
- tracked 파일의 index와 작업 트리 사이에 차이가 없다.
- ignore되지 않은 untracked 파일이 없다.
- assume-unchanged·skip-worktree index flag가 없다. 숨겨진 tracked 변경을 통과시키지 않는다.

조건이 맞지 않으면 입력 불일치를 설명하고 실패한다. 부분 staging을 지원하는 것처럼
보고하지 않는다. 관련 없는 사용자 변경도 자동으로 stage하거나 지우지 않는다.
사용자가 입력을 정리하거나 작업 중 검사인 `dev`를 선택한다. ignore된 로컬 설정·도구는
여전히 실행 환경의 일부이며 staged 검증이 완전한 재현 환경이나 비밀값 격리를 뜻하지 않는다.

각 phase는 입력 조건을 다시 확인한다. 전체 실행의 Git attestation은 DVA가 담당한다.
검사 사이 입력이 바뀐 결과를 유효한 커밋 검증으로 취급하지 않는다.

## 검사와 시간 예산

`tools/commitverify`가 저장소 소유의 검사 선택과 native 도구 호출을 담당한다.
프로필의 단계와 순서·시간 제한은 `dva.yml`이 소유한다.

- `integrity`: staged Go 파일의 읽기 전용 포맷 검사와 필요한 문서·설정 검사.
- `lint`: 선택 Go 패키지의 vet.
- `compile`: 선택 패키지의 테스트 코드까지 컴파일하며 테스트 본체는 실행하지 않음.
- `test`: 관련 단위 테스트, race·coverage·서비스 통합은 full 경계에서 유지.

`test`에서 `DVA_CI_JOBS`가 4 이상이면 선택된 `internal/cirun`은 세 묶음,
`internal/cli`는 두 묶음으로 나눈다. CLI 두 묶음을 함께 시작할 때는 첫 묶음에서
`^Test[A-J]`를 실행한다. `internal/cirun`도 선택되면 두 번째 CLI 묶음이 늦게
시작하므로 첫 묶음에 `^Test[A-L]`을 배정한다. 두 번째는 같은 패턴을 제외한다. 새 테스트와 예제,
퍼즈 시드도 한 번씩 실행한다. 나머지 패키지는 별도 묶음으로 한 번씩 검사한다.
두 패키지 중 하나라도 선택되면 최대 네 작업자가 빈 순서대로 다음 묶음을 맡는다.
각 명령의 `-p=1`, 테스트 프로세스당 75초, 단계·프로필 기한과 fresh 설정은 유지한다.
어느 묶음이든 실패하면 전체 검사가 실패한다. 미종료 항목은
[CI 메트릭](ci-metrics.md)에서 측정 ID로 확인한다.

commit 검사는 패키지 선택과 동시에 소스의 정적 테스트 이름을 한 번 읽는다.
같은 호출과 프로젝트에 속한 묶음만 이 목록을 공유한다. 100ms 안에 준비되지 않으면
해당 묶음은 이름을 가린다. 실패한 실행의 종료 이벤트가 누락되면
`ci-metrics: measurement=… unfinished=… shown=…`에 미종료 건수와 최대 5건의
식별자·마지막 동작을 표시한다. 미종료 항목에는 일시 정지한 테스트도 포함될 수 있어
실패 원인이나 재실행 대상으로 단정하지 않는다.

추가·수정된 `_test.go`만 있는 패키지는 해당 패키지의 내부·외부 테스트를 검사한다.
일반 `.go` 변경이 있는 패키지는 production·test import의 역의존 폐쇄를 유지하며,
혼합 변경은 두 집합을 합친다. 삭제·이동·공유·미확인 입력은 아래 전체 경계를 따른다.
이 구분은 저장소 소유 commit 검사에만 적용하며 `affected`의 영향 선택기는 유지한다.
해당 디렉터리의 `_test.go`가 production·내부/외부 테스트의 embed 입력이면
`go list`의 확장 파일 목록을 확인해 core/full을 요구한다.

컴파일 성공은 테스트 통과와 구분한다. 빠른 경로는 일반 Go 변경과 문서 변경을 지원한다.
삭제·rename·공유 설정·도구·embed 입력이나 미확인 Go 디렉터리처럼 전체 범위가 필요한
변경은 즉시 실패하고 `dva ci core` 또는 `dva ci full`(long run: agents do not run; idle/CI/user only)을 안내한다. 전체 검사를 빠른
범위로 축소하거나 검사 비대상으로 보고하지 않는다. Go 검사 비대상은 이유를 출력한다.

준비된 warm 실행의 목표는 30초이고, 경고 60초·전체 제한 2분을 프로필에 적용한다.
이는 모든 변경·cold build가 30초라는 보증이 아니다. 의존성 준비는 검사 전에 끝내고,
장비와 캐시 조건을 명시해 실제 전체·단계별 시간을 기록한다. 공통 런타임의 기존
commit 최대 10분 계약을 모든 프로젝트에서 바꾸는 작업은 아니다.

compile은 지원 Unix의 `/usr/bin/true`를 Go `-exec`에 지정해 init·TestMain을 포함한
테스트 바이너리 실행을 막는다. 검사 명령의 진행 출력은 즉시 전달해 단계가 제한에
도달해도 앞서 완료된 출력을 보존한다.

## 적용과 검증

fixture에서 staged/unstaged/untracked·충돌·삭제·공유 입력·경로 이름과 도구 실패를
대조한다. 범위 축소로 잘못된 성공이 생기지 않는지 독립 리뷰한다. 실제 저장소에서는
동일한 staged 입력에 대해 phase와 전체 실행 결과를 확인하며 cold와 warm을 구분한다.
측정값과 조건은 [실제 DVA 변경 사례의 제한된 실측](ci-commit-measurements.md),
[선택기 개선 후 실측](ci-commit-followup-measurements.md), 최종 full 실행 ID는
작업 완료 증거에 보존한다.

초기 전체 범위 실험은 test 단계의 90초 제한에 도달했다. 이 결과에 따라 공유 변경을
빠른 경로에서 자동 실행하는 대신 위와 같이 명시적 전체 게이트로 라우팅한다. 당시
실패는 통과 증거로 재사용하지 않으며, 30초 목표를 달성했다고 주장하지 않는다.

이 파일럿은 실행 없는 증거 조회나 checkout 간 재사용을 구현하지 않는다. 그 범위는
TASK-607과
[재사용 계약](75-ci-result-reuse.md)이 소유한다.
