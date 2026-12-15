# 선택 단계 실행

`dev`와 `commit`의 `selection_steps`에 선언한 단계를 `--step`으로 고른다.
선행 단계도 함께 실행한다. 선택 단계는 일반 프로필에는 포함되지 않는다.

```yaml
ci:
  profiles:
    dev:
      steps:
        - name: checks
          run: './scripts/check-all'
      selection_steps:
        - name: docs
          run: './scripts/check-doc "$DVA_CI_TARGET"'
          target_pattern: 'docs/[A-Za-z0-9_-]+\.md'
```

`dva ci dev --step docs --target docs/index.md --plan --json`은 선택과 실행 계획을
보여 준다. `--plan --json`을 빼면 실제로 실행한다. `target_pattern`이 선언된 단계는
대상이 필수이며 전체 입력이 정규식에 맞아야 한다. `target_pattern`을 생략한 단계는
대상 없이 실행하며 `--target`을 거부한다. 값은 셸 명령에 삽입하지 않고
`DVA_CI_TARGET` 환경 변수로 전달하므로 프로젝트 명령은 이 값을 인용해 사용한다.
프로필의 시간 제한과 admission을 유지한다. 선택 실행의 결과 식별자는 일반 프로필과
다르며 전체 프로필의 성공을 뜻하지 않는다. 선택 실행에서도 명시적으로 `reuse`를 선언한
단계는 기존 재사용 계약을 적용한다. 선택 대상은 선행 단계를 포함한 재사용 키에 자동으로
반영된다. 재사용 입력과 의존 도구는 선언자가 빠짐없이 지정해야 한다. `--fresh`는
재사용을 건너뛴다. 선택 실행은 대기열, `--project`, `--subproject`,
`--static-only`를 지원하지 않는다.

`dva ci dev --step docs --target docs/index.md --lookup --json`은 선택한 단계와
선행 단계의 [재사용 가능 여부](ci-reuse-lookup.md)를 조회한다. 대상 없는 단계는
`--target`을 생략한다. 조회도 실행과 같은 선택 규칙과 대상별 키를 사용한다.
