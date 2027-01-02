# CE 통합 CI 증거

[원격 CI 이벤트](ci-event-routing.md) 가운데 `ci.yml`의 push 실행 결과를 CE 통합 근거로 쓰는
계약이다.

검증기가 받는 두 SHA만으로는 같은 커밋을 가리키는 master와 develop을 구분할 수 없다.
따라서 경량 검사 결과는 CE 전체 CI 증거로 사용하지 않는다. 작업 브랜치에서 빠르게 통합할 때는
대상의 독립 리뷰 또는 사용자 승인 경로를 쓰며 GitHub 필수 검사도 통과해야 한다.

2026-12-07부터 `.ce/task-runtime.yaml`이 `integration-ci-verifier:
.ce/readiness/ci-evidence`를 선언한다(TASK-655). 기본 정책 `ci-or-review`에서
`ce task run-finish --verification-evidence ID`는 이 검증기가 `ready`/`matched_pass`를
돌려주면 리뷰나 사용자 승인 없이 통합한다. 둘 다 테스트나 CI job을 실행하지 않는다.

## 대상 브랜치

정책의 이벤트는 `push`이고 workflow는 `ci.yml`이다. 이 workflow의 `on.push.branches`는
`master`·`develop`·`ci/full/**`뿐이라 다른 이름의 브랜치에 push하면 전체 CI가 돌지 않는다.
`dev/**` push는 경량 검사(`develop.yml`)만 시작하며 그 결과는 증거가 아니다. 작업 브랜치를
CI 근거로 통합하려면 같은 커밋을 `ci/full/**` 브랜치에도 push하고 성공을 기다린다. run은
브랜치 이름이 아니라 SHA로 찾는다. run이 없으면 검증기는 이 원인을 적어 거절하며, 그런
단위는 리뷰로 통합할 수 있다. [문서와 설정만 바뀐 push](ci-docs-settings-push.md)는
`ci/full/**`에서도 run을 만들지 않으므로 리뷰로 통합한다.

## 생성과 검증

- 생성: 동일 SHA의 전체 push CI가 성공한 뒤 `go run ./tools/cievidence run --source-dir W
  --source-sha S --target-sha T`. S에 대한 `ci.yml` push run 중 가장 최근 것과 그 최신
  attempt의 job을 GitHub API로 읽는다. 모든 job이 성공이고 `ci-ok`·`commit-subjects`·`lint`·`test`가
  있을 때만 v3 기록을 만들어 `ce task gate-evidence`로 저장하고 `evidenceId`를 출력한다.
- 검증: CE가 T의 고정 checkout에서 런처를 실행한다. 검증기는 T의
  `.ce/readiness/ci-evidence.json`과 GitHub 재조회로 기대값을 만들고
  `ce validate gate-evidence`가 저장 증거와 대조한다. check의 invocationDigest가 run ID·
  attempt·job ID를 담아, 재실행 등으로 run이 바뀌면 증거를 다시 만들어야 한다.

## 거절 조건

- 거절: S가 T의 자손이 아닐 때(fast-forward가 아니면 CI가 본 트리와 통합 트리가 다르다),
  실패·진행 중·누락 job, 일부 job만 재실행한 run, GitHub 응답 오류,
  후보가 정책의 `protectedPaths`를 바꿀 때. 목록은 `.ce/`·`.github/`, lint·release·gz-git·mise 설정, GNU make가 읽는 세 이름(`GNUmakefile`·
  `makefile`·`Makefile`), `go.mod`·`go.sum`·`go.work`·`go.work.sum`, `ci.yml`이 실행하는
  `scripts/` 파일, `ci.yml`과 그 make target이 실행하는 `tools/` 디렉터리(`tools/internal/`,
  검증기 자신 포함)다. 경로는 Unicode 단순 대소문자 접기 뒤에 비교해 대소문자만 다른
  경로도 거절하며, 항목을 `[A-Za-z0-9._/-]`로 제한해 NFC 변형도 함께 막는다. 그런
  단위는 리뷰로 통합한다. 모든 거절은 stderr에 원인을 남긴다.
- 부분 재실행: 실패한 job만 재실행해 성공한 run은 받지 않는다. GitHub은 다시 돌지 않은
  job도 새 attempt 번호와 새 job ID로 돌려주므로 attempt 번호로는 가려낼 수 없다(2026-12-30
  run 52687849868에서 확인). 시작 시각은 원래 값이 남으므로, attempt가 2 이상인데 run의
  `run_started_at`보다 먼저 시작한 job이 있으면 거절한다. "Re-run all jobs"로 전체를 다시
  실행한 뒤 증거를 다시 만든다.
- 종료 코드: 런처는 ready에 0, not_ready와 그 밖의 오류에 1로 끝난다. 검증기는 오류에
  2를 쓰지만 `go run`이 1로 바꾼다. not_ready는 stdout에 판정 JSON을 쓰고 오류는 stdout을
  비운다. CE는 0이 아닌 종료 코드를 모두 거절한다.

## 보증 범위와 한계

- 보증 범위: 보호 목록은 검사 정의와 빌드 해석을 지키는 이중 방어일 뿐이다. 게이트
  도구는 제품 패키지(`internal/config` 등)도 가져다 쓰므로, 이 경로가 보증하는 것은
  필수 CI가 바로 그 후보에서 통과했다는 사실뿐이다. 후보가 공유 코드를 통해 검사를
  약화했는지는 독립 리뷰나 사람의 전체 실행이 판단한다(ce-agent-kit
  `docs/10-ce-cli/48-trunk-authorization.md`의 "확대된 후보").
- 한계: ce-agent-kit의 v3 계약은 로컬 runner의 실행 관측을 전제한다. 이 기록은
  GitHub API 관측이라 toolchain 플랫폼을 `github-actions`/`hosted`로 적고, 근거는 검증
  시점의 재조회다. 공개 저장소라 토큰 없이 조회하며 `GH_TOKEN`·`GITHUB_TOKEN`이 있으면
  쓴다(익명 한도 시간당 60회).
- runner 이미지: 증거에 담지 않는다. 조회하는 run·job API 응답에 이미지 버전이 없다.
  `labels`는 `runs-on` 값을 되풀이할 뿐이고 그 값은 workflow 파일의 digest로 이미 묶인다.
  `runner_name`은 이미지가 아니라 실행 장비의 이름이다. 이미지 버전이 필요하면 증거의
  run ID와 job ID로 GitHub의 job 로그를 찾는다. 로그는 보존 기간이 지나면 사라진다.
