# 이벤트로 검사 선택

`ci.stages`와 `end_to_end_timeout`을 쓰는 설정은 루트에 `version: "0.6.0"` 이상을 선언한다. 이 버전은 설정을 읽을 수 있는 최소 DVA다. 0.5.2 실행기는 최소 버전을 보고 검사를 시작하기 전에 거부한다.

```yaml
version: "0.6.0"
ci:
  stages:
    - {event: merge, target: develop, stage: integrate, profile: integration-check}
  profiles:
    integration-check:
      timeout: 2m
      end_to_end_timeout: 2m
      steps:
        - {name: integration, run: "make integration-check", timeout: 2m}
```

훅에서 `dva ci --event merge --target develop --plan`으로 연결을 확인한 뒤 같은 인자에서 `--plan`을 빼면 해당 검사를 실행한다. 브랜치·환경은 정확한 이름으로 매칭한다. 매핑 누락·중복은 오류다. 로컬 커밋은 대상 없이 `--event commit`을 사용한다. 릴리스 브랜치 병합은 `promote`, 배포 전 환경 검사는 `deploy`에 연결한다. 프로필 직접 호출과 인자 없는 기존 호출도 유지된다. 이벤트를 보내는 것은 훅의 책임이며, `deploy` 검사가 배포 승인을 부여하지 않는다.

## 전체 취소 시각

프로필의 선택 필드 `end_to_end_timeout`은 CI 명령의 실행 함수 진입 시각부터 예산을
계산한다. 설정과 환경을 읽은 뒤 해당 예산이 소진됐으면 admission과 검사를 시작하지
않는다. 설정과 환경 로딩은 동기 파일 작업이므로 진행 중인 읽기를 이 제한으로 중단하지
못한다. admission 대기와 검사에는 만료 시각에 취소를 전달한다. 선언한 제한과
호출자의 `DVA_DEADLINE` 중 더 이른 시각을 자식에게 전달한다. 기존 `timeout`은
admission 이후 실행에 적용된다. 이 제한은 취소 시각이며, 프로세스 종료와 정리는
그 이후에 완료될 수 있다. CLI 실행 함수 진입 전 시간도 포함하지 않는다.
