# 문서와 설정만 바뀐 push

문서와 설정만 바꾼 push는 `ci.yml`을 시작하지 않는다. 작업 브랜치의 두 검사가 문법을
확인하는 것으로 끝난다. 범위의 정본은 [ci.yml](../.github/workflows/ci.yml)의 `on.push.paths`다.
이벤트 전체의 계약은 [원격 CI 이벤트와 입력](ci-event-routing.md)이 정한다.

- 목록은 모든 경로에서 시작해 문서와 설정을 뺀다. 목록에 없는 새 경로나 하나라도 섞인
  코드 변경은 전체 CI를 실행한다. 워크플로 파일, `scripts/`, `.mise.toml`, `go.mod`, 바이너리에
  포함되는 `skills/`와 실행 파일이 있는 `.ce/readiness/`는 빼지 않는다.
- Go 테스트가 내용을 읽는 `USAGE.md`와 두 문서, 릴리스 준비 커밋이 바꾸는 `CHANGELOG.md`는
  다시 포함한다. 새 테스트가 문서를 읽으면 그 문서도 목록 끝에 더한다.
- `dva.yml`을 읽는 Go 테스트와 문서 URL 검사는 다음 코드 push에서 처음 실행된다.
  통합 시점에는 `dva validate`와 `make doc-check`까지만 확인한 상태다.
- 비교 범위는 GitHub의 [paths 계약](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#onpushpull_requestpull_request_targetpathspaths-ignore)을
  따른다. 기존 브랜치는 push 전후를, 새 브랜치는 push한 커밋 범위를 비교한다.
- 이미 `dev/**`에 있는 커밋으로 새 `ci/full/**` 브랜치를 만들 때의 비교 결과는 확인하지 않았다.
  실행이 생기지 않으면 CI 증거가 없는 것으로 다루고 리뷰로 통합한다.
- 필터는 `master`와 `ci/full/**` push에도 적용된다. 이런 SHA를 `master`로 승격하기 전에는
  `workflow_dispatch`로 전체 검사를 실행해 필수 검사를 만든다.

PR·merge queue에는 필터를 두지 않는다. 필터로 건너뛴 필수 검사는 대기 상태로 남기 때문이다.
