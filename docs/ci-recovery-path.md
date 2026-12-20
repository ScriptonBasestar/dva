# DVA 자체 개발의 복구 경로

DVA 저장소는 설치된 DVA CLI가 실행되지 않아도 수정·빌드·필수 검증을 할 수
있어야 한다. `make build`, `make test`, `make lint`, `make doc-check`는 native
도구를 직접 실행하는 경로로 유지한다. 일상 검증은 명시적인 `dva ci <프로필>`에서
시작한다. `make ci` 등 기존 CI 별칭은 DVA에 위임하므로 복구 진입점에서 제외한다.
문서 검사와 단위·통합·스킬 테스트는 호스팅 CI와 DVA가 같은 native Make 타깃을
사용한다. DVA가 검사 순서·시간 예산·영수증을 관리하고, GitHub의 스킬 설치 검사는
같은 job의 Build 단계에서 만든 바이너리를 사용한다.

`make lint`와 DVA의 각 lint 단계는 `scripts/ci-lint.sh`에서 mise 자동 설치를 끈다.
Go, golangci-lint, gopls는 검사 전에 `.mise.toml`의 버전에 맞춰 준비한다.
이 설정은 검사 프로세스와 자식에만 적용되며 사용자 설정 파일은 바꾸지 않는다.

```bash
make recovery-check   # long run: agents do not run; idle/CI/user only
```

전체 경계가 없고 `make test`는 race 전체 스위트(5분 제한은 테스트 바이너리별)이므로
긴 실행이다(long run: agents do not run; idle/CI/user only).

이 타깃은 위 네 검사를 순서대로 실행한다. 임시 `dva` 실행 파일을 PATH 앞에
두고 Make의 `DVA`도 같은 파일로 지정해, 호출하면 명확히 실패하도록 한다.
호출자가 오류를 무시해도 호출 흔적을 확인해 실패한다. 임시 파일은 저장소의
`tmp/`에 만들고 종료 시 제거한다. GitHub Actions의 native 빌드·테스트·문서·
형식 검사도 같은 래퍼를 사용해 설치된 CLI에 대한 의존을 감지한다.

이 보장은 설치된 CLI 없이 개발할 수 있다는 뜻이다. 소스의 컴파일 오류나
검사 도구의 결함까지 성공으로 처리하지 않는다. 특히 `doc-check`의 CI 일치
검사는 소스의 설정 패키지로 DVA 프로필의 `docs` 단계 연결을 확인하므로 설정
로더 결함이 있으면 실패할 수 있다. 이 경우 `make build` 또는 해당 패키지의 `go test`로 결함을 수정한 뒤
전체 검사를 다시 실행한다. 절대 경로로 설치된 DVA를 호출하면 PATH 차단을
우회하므로 native 검사에 그런 호출을 추가하지 않는다.

GitHub CI 실패의 수동 조사와 진행 기록 보존은
[CI 실패 분석](ci-failure-analysis.md)을 따른다. 조사 보고서는 필수 gate 결과를
대체하지 않는다.
