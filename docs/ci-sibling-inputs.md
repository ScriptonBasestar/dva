# 비동기 큐의 형제 저장소 입력

저장소 루트의 CI 설정 옆에 engineering-definer의 `docs/ci-standard.md`에서
정의한 `ci-inputs/1` 형식으로 `ci-inputs.json`을 커밋한다. 이름은 기본
체크아웃과 같은 상위 디렉터리의 로컬 Git 저장소를 가리킨다. 각 저장소는
실제 `.git` 디렉터리와 지정 커밋을 갖춰야 한다. 링크나 원격 다운로드로
누락된 재료를 대신하지 않는다. 중첩 프로젝트에는 이 방식을 지원하지 않는다.

`dva ci full --plan --json`의 선택 필드 `queue_inputs`는 현재 파일과 로컬 커밋을
조회한다. `ready`는 예약이나 검사 통과를 뜻하지 않는다. `reason`이
`missing_sibling`이면 저장소 위치를, `missing_sibling_commit`이면 해당 고정 커밋을 확인한다.
큐는 요청 커밋에서 선언을 다시 읽고 전용 디렉터리에 형제 파일을 준비한다.
실행 시도 기록의 `sibling_commits`는 해석한 버전이다. 성공 여부는 실행 결과로 확인한다.
직접 실행의 `external_git_inputs` 검증과 이 큐 준비 절차는 별개다.
