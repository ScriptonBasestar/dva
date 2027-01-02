# DVA 자체 저장소의 commit 검사 파일럿

## 이벤트와 실행 경계

검사 이름과 GitHub 전달 순서는 [공통 절차](ci-workflow.md)를 따른다.
DVA의 [이벤트 계약](ci-lifecycle.md)과 [프로필 선언](../dva.yml)은 각 이벤트의 실행 범위를 정한다.

| 시점 | 실행 | 보장 범위 |
|---|---|---|
| 편집 중 | 개발 피드백, 좁은 native 정적 검사 또는 `dva ci dev` | `dev`는 형식과 생성물, 문서, 의존 방향, lint 환경과 커밋 제목을 검사한다. |
| 작업 브랜치 커밋 | `quick` 한 번과 [메시지 훅](../.githooks/commit-msg) | 스테이징한 입력을 검사한다. `commit`은 호환 이름이다. |
| 작업 브랜치 push | 검증한 부모와 트리 확인 | 같은 입력에 추가 CI를 실행하지 않는다. |
| 원격 push·PR·merge queue | [개발 브랜치 검사](../.github/workflows/develop.yml)와 [호스팅 CI](../.github/workflows/ci.yml) | 불변 후보의 native 검사 결과를 발급한다. 필수 상태 검사 적용 여부는 원격 보호 규칙에서 확인한다. |
| `develop` 통합 | PR 없는 fast-forward | 같은 SHA의 `develop-lint`·`develop-subjects`와 보호 규칙이 통합 조건이다. 규칙의 적용 여부는 [설정 기록](ci-required-checks.md)에서 확인한다. |
| 릴리스 브랜치로 승격 | `promote`, CE 승격 경로 | 대상이 요구한 검사·승인 증거를 후보에 연결한다. |
| 공개 릴리스 대상 확인 | `deploy`, [수동 공개 릴리스 런북](52-manual-release-runbook.md) | 승인된 커밋의 산출물과 macOS 실행 근거를 확인한다. 게시 권한은 런북의 별도 승인으로 관리한다. |

`make ci`는 `dva ci commit`으로 위임하는 호환 별칭이다. 전체 core 범위는
`dva ci core`, 전체 검증은 `dva ci full`, 같은 전체 범위의 fresh 실행은 `dva ci audit`을 사용한다.
CI 도우미 테스트는 GitHub의 전체 단위 검사에 포함한다. [공용 큐](ci-queue.md)를 참고한다. 테스트 실행 결과가 없으면
해당 검사는 미검증으로 기록한다.

## 표준 진입점과 통합 대상

저장소는 `ci.contract: standard`를 채택한다. `dev`, `commit`, `integrate`, `full`을
직접 선언하고 `core`, `audit`, `affected` 등은 선택 프로필로 유지한다.
`dva ci integrate`와 `affected`는 `ci.checks.affected-test`를 공유한다.
이 단계는 `core`의 `test`처럼 `GOMAXPROCS=2`, `-p=2`를 선언한다. 생략하면 기본값 1로 모든
패키지가 차례로 실행되어 전체 선택이 6분 한도를 넘는다. 호스트 정책의 상한이 더 작으면 그 값이 적용된다.
`affected`는 [비동기 큐 전용](ci-queue-standard-result.md)이다. 후보와 비교 기준의
전체 SHA를 사용한다. 선택 피드백은 다음과 같이 요청한다.

```sh
dva ci affected --queue --head "$candidate" --base "$target" --queue-purpose optional
```

실행기가 기록된 `--base`를 `DVA_BASE`로 전달한다. 필수 검사에서 정확히 그 후보의
결과가 필요하면 `--queue-purpose required --policy all`을 사용한다. 접수는 통과 증거가 아니다.
직접 실행하는 `integrate`에는 호출자가 `DVA_BASE`를 지정한다. 통합 진입점은 해당 기준에서
바뀐 Go 패키지와 역의존 패키지를 매번 새로 검사한다. 대상과 후보의 일치 여부,
승인 및 실제 통합은 CE가 판단한다. 이 진입점을 추가해도 CE가 자동 호출하지 않는다.

## staged 입력 계약

직접 실행한 `dva ci quick`과 `dva ci commit`은 Git index와 같은 작업 트리에서 실행하는 저장소 소유 검사다.
자동 snapshot·stash를 만들거나 파일을 stage하지 않는다. 다음 조건이 필요하다.

- staged 변경이 존재하고 merge conflict가 없다.
- tracked 파일의 index와 작업 트리 사이에 차이가 없다.
- ignore되지 않은 untracked 파일이 없다.
- assume-unchanged·skip-worktree index flag가 없다. 숨겨진 tracked 변경을 통과시키지 않는다.

조건이 맞지 않으면 입력 불일치를 설명하고 실패한다. 부분 staging을 지원하는 것처럼
보고하지 않는다. 관련 없는 사용자 변경도 자동으로 stage하거나 지우지 않는다.
사용자가 입력을 정리하거나 작업 중 검사인 `dev`를 선택한다. ignore된 로컬 설정·도구는
여전히 실행 환경의 일부이며 staged 검증이 완전한 재현 환경이나 비밀값 격리를 뜻하지 않는다.

[`--queue --staged` 예약](ci-queue-staged.md)은 고정한 트리만 검사한다.
`tools/commitverify`는 실행기가 확인한 스냅샷과 현재 HEAD·인덱스가 일치할 때
스냅샷 부모를 변경 목록과 공백 검사 양쪽의 기준으로 사용한다. Go 형식 검사와
빈 변경 거부도 그대로 적용한다. 원래 작업 트리의 미스테이징 변경은 이 결과로
검증되지 않는다. 커밋 전에 부모와 인덱스 트리가 예약 시점과 같은지 다시 확인한다.

## 검사와 시간 예산

[프로필 선언](../dva.yml)이 시간 제한과 단계의 정본이다. 목적별로 대기 시간을 정하고,
기술별 비용 차이는 검사 선택과 실행 위치로 조정한다. 자원 확보 대기 한도는 프로필 실행 시간과 별개다.

- `quick`과 `commit`은 준비된 환경에서 3~5초를 목표로 한다. 경고는 7초다.
  관리형 `quick`은 자원 대기 포함 총 10초다. 호환 이름 `commit`은 별도 자원 대기 10초와 실행 10초를 허용한다.
  실행 시간 초과는 실패다. 느린 검사부터 수정하고 같은 범위로 다시 검사한다.
  `tools/commitverify`는 staged 입력 조건, `git diff --cached --check`, 변경 Go 파일의
  `gofmt -s -l`만 검사한다. 성공은 컴파일·테스트·통합 검증 증거가 아니다.
- `dev`는 자원 대기 10초, 실행 경고 15초, 종료 20초다. 시간 초과는 실패로 남긴다.
  빌드와 vet은 GitHub의 `integration`에서 실행한다.
- `affected`는 경고 4분, 종료 6분이다. 기준 커밋과 비교해 변경 패키지와 역의존 패키지의
  테스트 코드를 컴파일하고 실행한다. 개발 브랜치 push 검사도 불변 후보에 대해 별도로 선택한다.
  공유 설정·삭제 등 영향 범위를 좁힐 수 없는 변경은 넓은 검사가 필요하다.
- `core`, `full`, `audit`의 검사 범위는 유지한다. 공통 런타임의 타 프로젝트 기본값은 바꾸지 않는다.

이전 단계별 검사 방식의 [초기 실측](ci-commit-measurements.md)과
[선택기 개선 후 실측](ci-commit-followup-measurements.md)은 현재 정적 검사의 시간 근거로 재사용하지 않는다.
