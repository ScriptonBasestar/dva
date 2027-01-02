# DVA 필수 검사 ruleset 관찰

서버가 요구하는 검사와 그 판정 기준은 [CI 이벤트 경로](ci-event-routing.md)의 "CI 성공
판정"에 있다. 이 문서는 브랜치별 ruleset의 실제 설정을 읽기 전용으로 조회한
기록을 날짜순으로 둔다. 각 관찰은 그 시점의 사실이며 향후 설정을 보장하지 않는다. 새
관찰은 이전 기록을 고치지 않고 아래에 더한다. 2026-12-06까지의 기록은 CI 이벤트 경로에서
그대로 옮겼다.

## 2026-11-16

2026-11-16 기존 인증으로 master의 적용 규칙을 읽기 전용 조회했다.
API 관찰 원문을 보존한다.

- `GET /repos/ScriptonBasestar/dva/rules/branches/master`와
  `GET /repos/ScriptonBasestar/dva/rulesets/25476604`에서 active `require-ci`
  ruleset의 required contexts `lint`, `test`, `commit-subjects`를 확인했다.
  대상은 `~DEFAULT_BRANCH`, strict 정책은 false이고 bypass 설정도 있다.
  이는 모든 쓰기 경로의 강제 차단이나 최신 target 결합 검증 보장이 아니다.
- GraphQL `repository.mergeQueue(branch: "master")`는 null이다. 현재 조회상
  master queue 객체가 없으며 실제 merge_group 실행 성공은 아직 관찰하지 않았다.
- 별도 `GET /repos/ScriptonBasestar/dva/branches/master/protection`은 HTTP 403이다.
  legacy branch protection 전체 설정은 여전히 미확인이다.

이는 측정 시점의 관찰이며 향후 설정을 보장하지 않는다. 권한·보호 규칙·queue를
변경하지 않았다. job 이름을 유지하고 skip을 성공 증거로 대신하지 않는다.

## 2026-12-06

2026-12-06 `require-ci`의 대상에 develop을 더하고 bypass를 없앴다(TASK-641).
에이전트 인증은 ruleset 쓰기에서 HTTP 403이라 저장소 관리 권한이 있는 사용자가
적용했고, 적용 뒤 기존 인증으로 읽기 전용 조회했다.

- `GET /repos/ScriptonBasestar/dva/rulesets/25476604`에서 대상은
  `~DEFAULT_BRANCH`와 `refs/heads/develop`, bypass 목록은 비어 있다. required
  contexts `lint`, `test`, `commit-subjects`와 strict false는 그대로다.
  `updated_at`은 2026-12-06T16:07:35+09:00이다.
- `GET /repos/ScriptonBasestar/dva/rules/branches/develop`에 같은 ruleset의 세
  검사가 적용된다.
- 그래서 develop·master 직접 push는 push한 SHA에 세 검사가 성공해 있어야
  받아들여진다. CE 통합은 fast-forward라 push한 SHA가 작업 브랜치 head와 같고,
  `dev/**` push CI가 그 근거다. PR 병합은 PR head SHA에 붙은 검사를 본다.
  master 대상 PR은 merge ref에서 돈 결과가 head SHA에 붙고, develop 대상 PR은
  pull_request CI가 없어 push나 수동 실행으로 검사된 head만 통과한다.
- strict가 false라 PR 병합에서는 최신 target과의 결합 검증을 보장하지 않는다.
  fast-forward push는 target을 이미 포함한다. 긴급 우회는 ruleset을 바꾸는
  기록된 조작으로만 한다.
- 같은 날 사용자가 같은 ruleset에 `non_fast_forward`와 `deletion` 규칙을 더했다.
  `updated_at` 2026-12-06T17:05:38+09:00 뒤 `rules/branches/develop`과
  `rules/branches/master` 모두 이 ruleset의 `required_status_checks`,
  `non_fast_forward`, `deletion`을 돌려준다. 그래서 검사가 초록인 SHA라도
  force-push로 이력을 바꾸거나 브랜치를 지울 수 없다. CE 통합은 fast-forward라
  이 두 규칙에 걸리지 않는다.

## 2026-12-13

작업 브랜치의 [개발 검사](https://github.com/ScriptonBasestar/dva/actions/runs/48991879680)가
통과한 뒤 develop 전용 규칙을 활성화했다. 두 규칙이 동시에 적용되는 것을 확인한 뒤
기존 규칙의 대상을 기본 브랜치로 한정했다. 전환 후 두 브랜치의 적용 규칙을 API로 다시 조회했다.

| 대상 | 활성 규칙 | GitHub Actions 필수 검사 |
|---|---|---|
| develop | require-develop-ci (29368259) | develop-lint, develop-test, develop-subjects |
| master | require-ci (25476604) | lint, test, commit-subjects |

두 규칙 모두 검사 제공자는 GitHub Actions(15368), strict는 false, bypass 목록은 비어 있다.
두 브랜치 모두 non_fast_forward와 deletion 보호가 적용된다. 원복 시 기존 검사 세 개를
생성하는 작업 브랜치 경로를 먼저 복원하고 기존 규칙을 다시 두 브랜치에 적용한 뒤
적용 결과를 확인하고 develop 전용 규칙을 해제한다.

`1023905b`의 작업 브랜치 검사 생성부터 성공까지 103초, 같은 SHA의
[develop 전체 검사](https://github.com/ScriptonBasestar/dva/actions/runs/48992141326)
생성까지 156초였다. CI 정의 변경으로 모든 Go 패키지를 선택한 단일 관측값이다.

## 2026-12-31

`GET /repos/ScriptonBasestar/dva/rulesets/29368259`에서 develop 전용 규칙의
`updated_at`이 2026-12-31T11:05:25.170+09:00이고 active, bypass 없음임을 확인했다.
`rules/branches/develop`은 `develop-lint`와 `develop-subjects`만 요구한다.
`rules/branches/master`는 기존 `lint`, `test`, `commit-subjects`를 요구한다.
두 브랜치 모두 GitHub Actions(15368), strict false, non_fast_forward 및 deletion
보호를 유지한다. 전체 검사는 [develop 통합](ci-event-routing.md#develop-통합)을 따른다.

## 2027-01-02

`GET /repos/ScriptonBasestar/dva/rules/branches/develop`에서 develop 규칙이
2027-01-02T13:06:06+09:00에 바뀐 것을 확인했다. 변경한 주체는 확인하지 못했다.

| 항목 | 관찰한 값 |
|---|---|
| 필수 검사 | `ci-ok` 하나, GitHub Actions(15368) |
| strict | true |
| PR | 필요, 승인 0건 |
| 그 밖의 보호 | non_fast_forward, deletion |

PR 요구 규칙 때문에 직접 통합은 거절된다. 그 규칙만 해제해도 `dev/**` push는 `ci-ok`를
만들지 않으므로 작업 브랜치의 두 검사만으로는 통합할 수 없다.
PR 없이 직접 통합하려면 다음 설정이 필요하다. 이 문서를 쓴 시점에는 적용 전이며,
적용한 뒤 조회 결과를 새 날짜로 더한다.

- PR 요구 규칙을 해제한다.
- 필수 검사를 `develop-lint`와 `develop-subjects`로 바꾸고 strict를 false로 둔다.
- non_fast_forward와 deletion 보호는 유지한다.
