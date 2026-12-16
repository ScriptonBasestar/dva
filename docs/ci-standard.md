# DVA의 표준 CI 계약

DVA는 제품 저장소가 채택한 `standard` CI 계약을 설정 검증, 명령 조회, 계획과 실행 결과에
적용한다. 공통 의미와 권장 어휘의 정본은 engineering-definer의 `docs/ci-standard.md`와
`ci-standard.json` 리비전 `d2942c9b296a1d7850f5dab664421121a76772c3`이다. DVA는 이 JSON을
내장해 사용하므로 설정 검증 때 네트워크에서 최신 계약을 가져오지 않는다.

## 설정

`ci.contract: standard`를 선언하면 다음 네 진입점을 모두 `ci` 바로 아래에 선언한다.

| 진입점 | 역할 |
| --- | --- |
| `dev` | 편집 중 빠른 피드백 |
| `commit` | 커밋 후보 검증 |
| `integrate` | 통합 후보 검증 |
| `full` | 제품이 정의한 전체 품질 검사 |

진입점 간 자동 포함 관계는 없다. `full`은 모든 선택 프로필을 호출하지 않는다. 제품은
각 진입점의 검사 범위, 실행 예산, 선행 조건과 실행 정책을 선언한다.

검사 본문은 `ci.checks`에 이름으로 등록하고, 진입점과 선택 프로필의 단계에서 `uses`로
참조할 수 있다.

```yaml
ci:
  contract: standard
  checks:
    lint:
      run: make lint
    unit:
      run: make test-unit
  dev:
    steps: [{uses: lint}]
  commit:
    steps: [{uses: lint}, {uses: unit}]
  integrate:
    steps: [{uses: lint}, {uses: unit}]
  full:
    steps: [{uses: lint}, {uses: unit}]
  profiles:
    quick:
      kind: test
      steps: [{name: smoke, run: make smoke}]
```

기존 `steps: [{name, run}]` 형식도 쓸 수 있다. `uses`는 같은 설정의 check 하나만
참조한다. check 정의는 다른 check나 프로필에 의존하지 않으며 `name`, `depends_on`,
`uses`를 직접 포함할 수 없다. 호출 단계는 `depends_on`으로 실행 선행 관계를 선언한다.
참조 위치에서는 실행 명령이나 check 설정을 덮어쓸 수 없다.

DVA는 병합된 설정을 검증한다. 필수 진입점 누락과 빈 단계, 필수 이름을 재정의하는 선택
프로필, 존재하지 않는 check, 순환·중복 단계와 잘못된 의존성을 실행 전에 거부한다.
표준 계약 표시가 없는 `dev`, `commit`, `integrate`, `full`, `checks` 필드는 오류다.
기존 `ci.profiles` 전용 설정은 표준 계약을 채택하지 않고 계속 사용할 수 있다.

권장 검사 이름은 공통 정본에서 조회한다. `unittest`에서 `unit`, `int-test`에서
`integration`, `end-to-end`에서 `e2e`, `type-check`에서 `typecheck`을 제안한다.
DVA는 이름을 자동 변경하지 않는다. 사용하지 않는 check와 동일한 check 정의는 경고한다.

## 명령 조회와 계획

```bash
dva ci --list --json
dva ci dev --plan --json
dva manifest --json
```

`ci --list --json`은 프로젝트 환경을 활성화하거나 검사를 실행하지 않는다. 반환 값은
`dva-ci-list/1`이며, 표준 계약 채택 시 `contract`, `contract_revision`,
`required_entrypoints`, `optional_profiles`, `checks`, `standard_definition`을 포함한다.
`standard_definition`은 내장된 권장 이름과 별칭의 JSON이다. 이 목록 명령은 JSON 출력을
요구하며 프로필 이름이나 실행·계획 플래그를 받을 수 없다.

`dva manifest --json`에도 `ci_contract`, `ci_contract_revision`,
`ci_required_entrypoints`, `ci_checks`가 표시된다. `ci_profiles`는 필수 진입점과 선택
프로필 모두의 참조를 확장한 실행 단계로 채운다.

`--plan --json`은 `contract_revision`, `entrypoint`, `scope`와 확장된 `profile`을
제공한다. `profile_sha256`은 확장된 실행 단계와 정책을 기준으로 계산한다. 계획 조회는
실행 결과가 아니다.

## 실행 결과와 호환성

표준 계약으로 실행한 결과와 저장 receipt에는 `contract`, `contract_revision`,
`entrypoint`, `scope`, `satisfied`가 들어간다. 전체 진입점 실행은 `scope: full`이다.
`--step` 또는 대상 선택은 `scope: partial`, `satisfied: false`를 기록한다. 전체 실행도
실패하거나 모든 단계가 조건으로 생략되면 `satisfied`가 false다. 부분 결과나 누락된
증거를 필수 진입점 통과로 처리하지 않는다.

기존 receipt는 새 필드가 없어도 읽힌다. DVA의 필드 불허 정책은 모든 CI 상태 파일에서
동일하며, 새 필드는 기존 소비자가 모르는 JSON 필드로 남는다. 제품 소비자는 계약 리비전,
요청 진입점, 대상과 입력의 일치 여부, 성공 상태, 전체 범위와 `satisfied: true`를 함께
확인해야 한다.

기존 Pipechain 자동 재사용 응답은 서명된 체크 결과만 포함하며, 표준 계약의 진입점과
`satisfied` 증거를 입증하지 못한다. 표준 계약에서는 자동 재사용을 건너뛰고 선언된 프로필을
로컬에서 실행한다. 이 경로는 Pipechain 빌드를 자동 제출하지 않는다. `submit-pipechain`도
표준 증거를 만들지 않으므로 표준 계약 설정에서는 거부된다. 별도 `reuse` 명령의 응답 역시
표준 진입점 receipt가 아니다.
